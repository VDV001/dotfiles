// Command dvk-drill runs a manual explanation exercise against a local catalogue.
package main

import (
	"bytes"
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var zone = time.FixedZone("Yekaterinburg", 5*3600)

type entry struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Status      string `json:"status"`
	Lifecycle   string `json:"lifecycle"`
	Added       string `json:"date_added"`
	URL         string `json:"url"`
	File        string `json:"file"`
	Related     []int  `json:"related_ids"`
}
type pending struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	Repeat bool   `json:"repeat"`
	At     string `json:"at"`
}
type record struct {
	pending
	Mode     string   `json:"mode"`
	Unclear  bool     `json:"unclear"`
	Words    int      `json:"words"`
	Borrowed *float64 `json:"borrowed"`
	Text     string   `json:"text"`
	Audio    string   `json:"audio,omitempty"`
}
type drill struct {
	home, dir, catalog, log, pendingPath string
	in                                   io.Reader
	out                                  io.Writer
}

func newDrill(home string, in io.Reader, out io.Writer) drill {
	root := filepath.Join(home, "claude-cowork", "knowledge-base")
	dir := filepath.Join(root, "explanations")
	return drill{home, dir, filepath.Join(root, "_data", "catalog.json"), filepath.Join(dir, "log.jsonl"), filepath.Join(dir, "pending.json"), in, out}
}
func (d drill) entries() ([]entry, error) {
	data, err := os.ReadFile(d.catalog)
	if err != nil {
		return nil, err
	}
	var catalog struct {
		Entries []entry `json:"entries"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, err
	}
	return catalog.Entries, nil
}
func (d drill) history() ([]record, error) {
	data, err := os.ReadFile(d.log)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []record
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r record
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, err
		}
		rows = append(rows, r)
	}
	return rows, nil
}
func days(iso string, now time.Time) (int, bool) {
	for _, layout := range []string{time.DateOnly, time.RFC3339, "2006-01-02T15:04:05", time.DateTime} {
		if t, err := time.Parse(layout, iso); err == nil {
			local := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), zone)
			return int(math.Floor(now.Sub(local).Hours() / 24)), true
		}
	}
	return 0, false
}
func (e entry) worthy() bool {
	return e.Status != "skip" && e.Status != "skip-unavailable" && e.Lifecycle != "dead-end" && e.Lifecycle != "superseded" && utf8.RuneCountInString(e.Description) >= 180
}
func (e entry) weight(now time.Time) float64 {
	w := 1.
	if e.Status == "keep" {
		w *= 2.5
	}
	if e.Lifecycle == "canonical" {
		w *= 2
	}
	if len(e.Related) > 0 {
		w *= 1.4
	}
	if e.File != "" {
		w *= 1.3
	}
	if age, ok := days(e.Added, now); ok {
		w *= 1 + float64(min(age, 180))/180
	}
	return w
}
func choose(entries []entry, history []record, now time.Time, random func() float64) (entry, bool, error) {
	seen := map[int]string{}
	for _, r := range history {
		seen[r.ID] = max(seen[r.ID], r.At)
	}
	var due []int
	for id, last := range seen {
		date, _, _ := strings.Cut(last, "T")
		if age, ok := days(date, now); ok && age >= 21 && age <= 35 {
			due = append(due, id)
		}
	}
	if len(due) > 0 && random() < .35 {
		id := due[int(random()*float64(len(due)))]
		for _, e := range entries {
			if e.ID == id {
				return e, true, nil
			}
		}
	}
	var pool, all []entry
	for _, e := range entries {
		if !e.worthy() {
			continue
		}
		all = append(all, e)
		if _, ok := seen[e.ID]; !ok {
			pool = append(pool, e)
		}
	}
	if len(pool) == 0 {
		pool = all
	}
	var total float64
	for _, e := range pool {
		total += e.weight(now)
	}
	point := random() * total
	for _, e := range pool {
		point -= e.weight(now)
		if point < 0 {
			return e, false, nil
		}
	}
	return entry{}, false, errors.New("нет подходящих записей")
}

var chunks = regexp.MustCompile(`.{1,60}(?:\s|$)`)

func (d drill) pick(entries []entry, history []record, now time.Time) error {
	e, repeat, err := choose(entries, history, now, rand.Float64)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d.dir, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(pending{e.ID, e.Title, repeat, now.Format(time.RFC3339)})
	if err != nil {
		return err
	}
	if err := os.WriteFile(d.pendingPath, data, 0600); err != nil {
		return err
	}
	bar := strings.Repeat("=", 64)
	fmt.Fprintf(d.out, "\n%s\n  ВЫПАЛО:  #%d\n%s\n\n  %s\n\n  категория: %s · статус: %s · %s\n", bar, e.ID, bar, e.Title, cmp.Or(e.Category, "—"), cmp.Or(e.Status, "—"), cmp.Or(e.Lifecycle, "—"))
	if age, ok := days(e.Added, now); ok {
		fmt.Fprintf(d.out, "  в базе %d дней\n", age)
	}
	if e.URL != "" {
		fmt.Fprintln(d.out, "  "+e.URL)
	}
	if e.File != "" {
		fmt.Fprintln(d.out, "  файл: "+e.File)
	}
	if len(e.Related) > 0 {
		var links []string
		for _, id := range e.Related[:min(8, len(e.Related))] {
			links = append(links, "#"+strconv.Itoa(id))
		}
		fmt.Fprintln(d.out, "  связи: "+strings.Join(links, ", "))
	}
	fmt.Fprintln(d.out)
	for _, chunk := range chunks.FindAllString(e.Description, -1) {
		fmt.Fprintln(d.out, "  "+strings.TrimSpace(chunk))
	}
	line := strings.Repeat("-", 64)
	fmt.Fprintf(d.out, `
%s
  15:00 — разберись. Потом 1:00 — объясни вслух, как коллеге.

  запись голоса:
    ffmpeg -f avfoundation -i ":0" -t 60 -y /tmp/expl.wav
  сохранить:
    dvk-drill save /tmp/expl.wav
  если не понял — так и скажи вслух, это отдельная метрика:
    dvk-drill save - --unclear
%s
`, line, line)
	return nil
}

func (d drill) run(args []string) error {
	if len(args) == 0 {
		args = []string{"pick"}
	}
	switch args[0] {
	case "save":
		if len(args) < 2 {
			return errors.New("save <файл|->  [--unclear]")
		}
		return d.save(args[1], slices.Contains(args, "--unclear"))
	case "pick", "stats":
		history, err := d.history()
		if err != nil {
			return err
		}
		if args[0] == "stats" && len(history) == 0 {
			fmt.Fprintln(d.out, "прогонов ещё не было")
			return nil
		}
		entries, err := d.entries()
		if err != nil {
			return err
		}
		if args[0] == "pick" {
			return d.pick(entries, history, time.Now().In(zone))
		}
		stats(d.out, entries, history)
		return nil
	default:
		return errors.New("dvk-drill pick | save <файл|-> [--unclear] | stats")
	}
}
func main() {
	home, err := os.UserHomeDir()
	if err == nil {
		err = newDrill(home, os.Stdin, os.Stdout).run(os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
