package main

import (
	"cmp"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"uuid"
)

const (
	green  = "#8FC79A"
	red    = "#D98A8A"
	yellow = "#C9A86A"
	gray   = "#9A9A9C"
	silver = "#C4C4C6"
)

var stages = [...]string{"#E8B84A", "#E8925A", "#E07070", "#5E8FD0", "#5FB0D8", green}

type totals struct {
	Input   int64  `json:"total_input_tokens"`
	Output  int64  `json:"output_tokens"`
	Cached  int64  `json:"cache_read_input_tokens"`
	Written int64  `json:"cache_write_input_tokens"`
	Other   *int64 `json:"other_input_tokens"`
	present bool
}

// A missing or empty total hides the counter. An explicit count of zero is data.
func (t *totals) UnmarshalJSON(data []byte) error {
	type counters totals
	if err := json.Unmarshal(data, (*counters)(t)); err != nil {
		return err
	}
	t.present = string(data) != "null" && len(strings.TrimSpace(string(data[1:len(data)-1]))) > 0
	return nil
}

type session struct {
	Thread struct {
		ID    string `json:"id"`
		Model struct {
			ID      string `json:"id"`
			Display string `json:"display_name"`
		} `json:"model"`
		Permissions struct {
			Profile string `json:"profile_id"`
		} `json:"permissions"`
		Workspace struct {
			CWD string `json:"cwd"`
		} `json:"workspace"`
		Usage struct {
			Total totals `json:"total"`
			Cost  struct {
				USD     *float64 `json:"total_cost_usd"`
				Credits *float64 `json:"total_credits"`
			} `json:"cost"`
			Context struct {
				Used *float64 `json:"used_percentage"`
			} `json:"context"`
		} `json:"usage"`
		Approval struct {
			Reviewer string `json:"reviewer"`
		} `json:"approval"`
	} `json:"thread"`
	Config struct {
		Profile string `json:"profile"`
	} `json:"config"`
	Account *struct {
		Limits []snapshot `json:"rate_limits"`
	} `json:"account"`
}

type snapshot struct {
	ID        string `json:"limit_id"`
	Primary   window `json:"primary_limit"`
	Secondary window `json:"secondary_limit"`
}

type window struct {
	Minutes int            `json:"window_minutes"`
	Used    float64        `json:"used_percent"`
	Reset   jsontext.Value `json:"resets_at"`
}

func text(value, color string, bold bool) object {
	var clean strings.Builder
	count := 0
	for _, r := range value {
		if unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z) {
			clean.WriteRune(r)
			count++
			if count >= 120 {
				break
			}
		}
	}
	weight := "normal"
	if bold {
		weight = "bold"
	}
	return object{"type": "text", "props": object{"color": color, "weight": weight}, "children": []string{clean.String()}}
}

func row(children []any, gap int) object {
	return object{"type": "row", "props": object{"gap": gap, "wrap": "wrap"}, "children": children}
}

func compact(count int64) string {
	switch {
	case count >= 1_000_000:
		return fmt.Sprintf("%.1fm", float64(count)/1e6)
	case count >= 1_000:
		return fmt.Sprintf("%.1fk", float64(count)/1e3)
	default:
		return strconv.FormatInt(count, 10)
	}
}

func duration(thread string, now time.Time) string {
	id, err := uuid.Parse(thread)
	if err != nil || id[6]>>4 != 7 || id[8]>>6 != 2 {
		return ""
	}
	start := int64(binary.BigEndian.Uint64(id[:8]) >> 16)
	seconds := (now.UnixMilli() - start) / 1000
	if seconds < 0 {
		return ""
	}
	minutes := seconds / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dч%02dм", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%dм", minutes)
}

// ponytail: оценка Standard по текущей модели. Для смены модели, тарифа или длинного контекста нужны данные каждого запроса.
var rates = map[string][4]float64{
	"gpt-6.2-sol":   {2, .1, 2.5, 10},
	"gpt-6.2-astra": {8, .4, 10, 40},
	"gpt-6.1-sol":   {2, .1, 2.5, 10},
}

func cost(state session) string {
	t := state.Thread
	usage := t.Usage
	if v := usage.Cost.USD; v != nil {
		return fmt.Sprintf("$%.2f", *v)
	}
	model := strings.Join(strings.Fields(strings.ToLower(cmp.Or(t.Model.ID, t.Model.Display))), "-")
	total := usage.Total
	if rate, ok := rates[model]; ok && total.present {
		cached, written := total.Cached, total.Written
		uncached := max(0, total.Input-cached-written)
		if total.Other != nil {
			uncached = *total.Other
		}
		var sum float64
		for i, n := range [...]int64{uncached, cached, written, total.Output} {
			sum += float64(n) * rate[i]
		}
		return fmt.Sprintf("API ≈$%.2f", sum/1e6)
	}
	if v := usage.Cost.Credits; v != nil {
		return fmt.Sprintf("%.6g кр.", *v)
	}
	return ""
}

func countdown(value jsontext.Value, now time.Time) string {
	var reset int64
	if json.Unmarshal(value, &reset) != nil || reset <= 0 {
		return ""
	}
	seconds := reset - now.Unix()
	if seconds <= 0 {
		return " · ждём данные"
	}
	if seconds < 60 || seconds == 60 && now.Nanosecond() > 0 {
		return " · сброс через <1м"
	}
	if now.Nanosecond() > 0 {
		seconds--
	}
	minutes := seconds / 60
	hours := minutes / 60
	switch {
	case hours >= 24:
		return fmt.Sprintf(" · сброс через %dд %dч", hours/24, hours%24)
	case hours > 0:
		return fmt.Sprintf(" · сброс через %dч %02dм", hours, minutes%60)
	default:
		return fmt.Sprintf(" · сброс через %dм", minutes)
	}
}

func badges(limits []snapshot, now time.Time) []any {
	var selected snapshot
	for _, item := range limits {
		if item.ID == "codex" || len(limits) == 1 {
			selected = item
			break
		}
	}
	windows := map[int]window{}
	for _, w := range []window{selected.Primary, selected.Secondary} {
		windows[w.Minutes] = w
	}
	var parts []any
	for _, minutes := range []int{300, 10080} {
		label, prefix := "5ч", "5ч ост. "
		if minutes == 10080 {
			label, prefix = "7д", ""
		}
		w, ok := windows[minutes]
		if !ok {
			parts = append(parts, text(label+" —", gray, false))
			continue
		}
		left := max(0, min(100, 100-w.Used))
		color := green
		if left <= 20 {
			color = red
		} else if left <= 50 {
			color = yellow
		}
		parts = append(parts, text(fmt.Sprintf("%s%.0f%%%s", prefix, left, countdown(w.Reset, now)), color, true))
	}
	return parts
}

func (s *server) render(state session, now time.Time) object {
	t := state.Thread
	parts := []any{text(cmp.Or(t.Model.Display, "Codex"), "#E6E6E6", true)}
	if profile := cmp.Or(state.Config.Profile, t.Permissions.Profile); profile != "" {
		parts = append(parts, text(profile, silver, true))
	}
	if cwd := t.Workspace.CWD; cwd != "" {
		info := s.status(cwd, now)
		color := gray
		if info.branch != "" {
			color = "#8FB2E3"
		}
		parts = append(parts, text("ветка: "+cmp.Or(info.branch, "—"), color, false))
		if info.added != 0 || info.removed != 0 {
			parts = append(parts, row([]any{text(fmt.Sprintf("+%d", info.added), green, true), "/", text(fmt.Sprintf("-%d", info.removed), red, true), " стр"}, 0))
		}
	}
	if total := t.Usage.Total; total.present {
		parts = append(parts, text(compact(total.Input)+"→"+compact(total.Output), silver, true))
	}
	if v := cost(state); v != "" {
		parts = append(parts, text(v, yellow, true))
	}
	if state.Account != nil {
		parts = append(parts, badges(state.Account.Limits, now)...)
	}
	if elapsed := duration(t.ID, now); elapsed != "" {
		parts = append(parts, text(elapsed, gray, true))
	}
	if used := t.Usage.Context.Used; used != nil {
		color := green
		if *used >= 70 {
			color = red
		} else if *used >= 50 {
			color = yellow
		}
		parts = append(parts, text(fmt.Sprintf("%.0f%% контекст", *used), color, true))
	}
	if t.Approval.Reviewer == "auto-review" {
		parts = append(parts, text("▸ авто-ревью", yellow, false))
	}
	separated := []any{parts[0]}
	for i, part := range parts[1:] {
		index := int(math.RoundToEven(float64(i*(len(stages)-1)) / float64(max(1, len(parts)-2))))
		separated = append(separated, text("│", stages[index], false), part)
	}
	return row(separated, 1)
}
