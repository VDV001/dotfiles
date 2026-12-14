// dvk-streak records daily practice. --ping only formats a message.
package main

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type topic struct{ name, emoji, how string }

var rotation = []topic{
	{"Go", "🐹", "1 фича/паттерн Go, объясни вслух почему так"},
	{"SQL", "🗃", "1 SQL-задача: запрос / индекс / план, разбери"},
	{"Алгоритмы", "🧩", "1 алго-задача, объясни сложность O() вслух"},
	{"Системный дизайн", "🏗", "спроектируй 1 систему с Claude, разбери trade-offs"},
	{"Блиц", "⚡", "блиц-вопросы по всем темам, быстрые ответы на скорость"},
	{"Английский", "🗣", "голосовое боту на английском + разбор"},
}

type entry struct {
	Date   string  `json:"date"`
	Theme  string  `json:"theme,omitempty"`
	Note   *string `json:"note,omitzero"`
	Logged string  `json:"logged_at,omitempty"`
}

type history struct {
	Entries []entry `json:"entries"`
	Longest int     `json:"longest"`
}

var ekb = time.FixedZone("EKB", 5*3600)

func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
func iso(t time.Time) string { return t.Format(time.DateOnly) }
func theme(today time.Time) topic {
	// The ordinal of 1970-01-01 is 719163. Calendar days are independent of DST.
	n := day(today).Unix()/86400 + 719163
	return rotation[n%int64(len(rotation))]
}

type summary struct {
	done         bool
	streak       int
	ribbon, last string
}

func (h history) stats(today time.Time) summary {
	dates := map[string]bool{}
	var s summary
	for _, e := range h.Entries {
		dates[e.Date] = true
		s.last = max(s.last, e.Date)
	}
	s.done = dates[iso(today)]
	anchor := today
	if !s.done {
		anchor = anchor.AddDate(0, 0, -1)
	}
	for dates[iso(anchor)] {
		s.streak++
		anchor = anchor.AddDate(0, 0, -1)
	}
	for i := range 14 {
		if dates[iso(today.AddDate(0, 0, i-13))] {
			s.ribbon += "▮"
		} else {
			s.ribbon += "▯"
		}
	}
	return s
}

func (h *history) mark(now time.Time, args []string) {
	var name, note string
	if len(args) > 0 {
		name = args[0]
		note = strings.Join(args[1:], " ")
	}
	for i := range h.Entries {
		e := &h.Entries[i]
		if e.Date == iso(now) {
			if name != "" {
				e.Theme = name
			}
			if note != "" {
				e.Note = &note
			}
			return
		}
	}
	h.Entries = append(h.Entries, entry{Date: iso(now), Theme: cmp.Or(name, theme(now).name), Note: &note, Logged: now.Format("2006-01-02T15:04:05.000000-07:00")})
}

func (h history) save(path string, prior []byte) error {
	var doc map[string]jsontext.Value
	var rows []map[string]jsontext.Value
	if len(prior) > 0 {
		if err := json.Unmarshal(prior, &doc); err != nil {
			return err
		}
		if err := json.Unmarshal(doc["entries"], &rows); err != nil {
			return err
		}
	} else {
		doc = map[string]jsontext.Value{}
	}
	for i, e := range h.Entries {
		if i == len(rows) {
			rows = append(rows, map[string]jsontext.Value{})
		}
		if rows[i] == nil {
			return errors.New("invalid entry")
		}
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		var fields map[string]jsontext.Value
		if err := json.Unmarshal(b, &fields); err != nil {
			return err
		}
		maps.Copy(rows[i], fields)
	}
	var err error
	doc["entries"], err = json.Marshal(rows)
	if err != nil {
		return err
	}
	doc["longest"], err = json.Marshal(h.Longest)
	if err != nil {
		return err
	}
	data, err := json.Marshal(doc, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".streak-*")
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s summary) ping(t topic, local time.Time) (string, error) {
	if s.done {
		return fmt.Sprintf("🌙 Вечерний чек-ин\n✅ Сегодня сделано! 🔥 Серия: %d дн. Так держать.", s.streak), nil
	}
	flame := "✨ Отметок ещё не было - сегодня старт."
	if s.streak > 0 {
		flame = fmt.Sprintf("🔥 Серия: %d дн.", s.streak)
	} else if s.last != "" {
		last, err := time.Parse(time.DateOnly, s.last)
		if err != nil {
			return "", err
		}
		gap := days(day(local), last)
		if gap <= 1 {
			flame = "✨ Вчера было, сегодня продолжим."
		} else {
			flame = fmt.Sprintf("⚠️ Последняя отметка %d дн. назад. Серии нет.", gap)
		}
	}
	return fmt.Sprintf("🌙 20:00 - вечерний заход\n%s\n%s Сегодня: %s\n   → %s\nСделаешь - отметь в терминале: streak done", flame, t.emoji, t.name, t.how), nil
}

func run(args []string, now time.Time, out io.Writer) error {
	if len(args) == 1 && args[0] == "--nudge" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root := filepath.Join(home, "claude-cowork")
	path := filepath.Join(root, "streak/streak.json")
	var h history
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &h); err != nil {
			return err
		}
		if h.Entries == nil {
			return errors.New("не найден список entries")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	instant := now.In(ekb)
	today := day(instant)
	t := theme(today)
	s := h.stats(today)
	var cmd string
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "":
		symbol, status := "✨", "  - ещё нет"
		if s.streak > 0 {
			symbol = "🔥"
		}
		if s.done {
			status = "  ✅ сделано"
		}
		fmt.Fprintf(out, "\n  %s  Серия: %d дн.   (рекорд: %d)\n  %s  Сегодня: %s%s\n      → %s\n  📅  %s   (14 дней)\n", symbol, s.streak, max(h.Longest, s.streak), t.emoji, t.name, status, t.how, s.ribbon)
		if !s.done {
			fmt.Fprintln(out, "  ▶  отметить: streak done")
		}
		fmt.Fprintln(out)
	case "done":
		h.mark(instant, args[1:])
		s = h.stats(today)
		h.Longest = max(h.Longest, s.streak)
		if err := h.save(path, data); err != nil {
			return err
		}
		fmt.Fprintf(out, "\n  ✅ Записано! 🔥 Серия: %d дн. Не рви цепь.\n\n", s.streak)
	case "--oneline":
		flame := "✨ начни серию"
		if s.streak > 0 {
			flame = fmt.Sprintf("🔥 серия %d", s.streak)
		}
		status := t.emoji + " сегодня: " + t.name + " - ещё не сделано"
		if s.done {
			status = "✅ сделано"
		}
		fmt.Fprintln(out, flame+" · "+status)
	case "--ping":
		msg, err := s.ping(t, now)
		if err != nil {
			return err
		}
		line, err := drill(cmp.Or(os.Getenv("KBDRILL_DIR"), filepath.Join(root, "knowledge-base/explanations")), today)
		if err != nil {
			return err
		}
		if line != "" {
			msg += "\n\n" + line
		}
		fmt.Fprintln(out, msg)
	case "--self-test":
		return selfTest(today, out)
	default:
		fmt.Fprint(out, "\n"+help+"\n")
	}
	return nil
}

func main() {
	if err := run(os.Args[1:], time.Now(), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

const help = `Streak-трекер ежедневной практики (English / LeetCode-Go / менеджмент / ...).
Всегда на виду: приветствие терминала + вечерний пинг бота. Лог одной командой.

Использование:
  streak              # показать статус (серия, тема дня, сделано ли, лента 14 дней)
  streak done [тема] [заметка]   # отметить сегодня сделанным (тема по умолчанию = тема дня)
  streak --oneline    # короткая строка (для приветствия терминала / телеграма)
  streak --nudge      # совместимость со старым профилем zsh, без вывода

Данные: streak/streak.json  (стандартная библиотека, без зависимостей)
`
