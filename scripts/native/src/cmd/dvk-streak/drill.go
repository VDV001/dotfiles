package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type practice struct {
	runs      int
	last      string
	pending   bool
	at, title string
}

func days(now, then time.Time) int { return int((now.Unix() - then.Unix()) / 86400) }

func parsePractice(log, pending string) practice {
	var p practice
	for line := range strings.SplitSeq(log, "\n") {
		var r struct {
			At string `json:"at"`
		}
		if json.Unmarshal([]byte(line), &r) == nil {
			p.runs++
			p.last = max(p.last, fmt.Sprintf("%.10s", r.At))
		}
	}
	var row map[string]any
	if json.Unmarshal([]byte(pending), &row) == nil && len(row) > 0 {
		p.pending = true
		at, _ := row["at"].(string)
		p.at = fmt.Sprintf("%.10s", at)
		title, _ := row["title"].(string)
		p.title = strings.TrimSpace(title)
	}
	return p
}

func drill(dir string, today time.Time) (string, error) {
	read := func(file string) (string, error) {
		b, err := os.ReadFile(filepath.Join(dir, file))
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return string(b), err
	}
	log, err := read("log.jsonl")
	if err != nil {
		return "", err
	}
	pending, err := read("pending.json")
	if err != nil {
		return "", err
	}
	return parsePractice(log, pending).line(today, 3), nil
}

func (p practice) line(today time.Time, threshold int) string {
	if p.last == iso(today) || p.pending && p.at == iso(today) {
		return ""
	}
	if p.pending {
		when := p.at
		if a := []rune(p.at); len(a) == 10 {
			when = string(a[8:]) + "." + string(a[5:7])
		}
		short := p.title
		if t := []rune(short); len(t) > 48 {
			short = string(t[:47]) + "…"
		}
		if at, err := time.Parse(time.DateOnly, p.at); err == nil && days(today, at) > threshold {
			return fmt.Sprintf("🎤 Прогон с %s истёк: %d дн. без ответа, считаем выпавшим\n   → `kbdrill` — новая запись; «%s» больше не ждём", when, days(today, at), short)
		}
		return fmt.Sprintf("🎤 Незакрытый прогон с %s: «%s»\n   → ответить `kbdrill save -` или начать заново `kbdrill`", when, short)
	}
	if p.runs == 0 {
		return "🎤 Тренажёр объяснения: прогонов ещё не было\n   → `kbdrill` — запись базы, 15 минут разбора, минута вслух"
	}
	when := "неизвестно когда"
	if last, err := time.Parse(time.DateOnly, p.last); err == nil {
		gap := days(today, last)
		if gap < 3 {
			return ""
		}
		when = fmt.Sprintf("%d дн. назад", gap)
	}
	return fmt.Sprintf("🎤 Объяснение вслух: прогонов %d, последний %s → `kbdrill`", p.runs, when)
}

func selfTest(today time.Time, out io.Writer) error {
	record := func(age int) string {
		return fmt.Sprintf(`{"title":"t","at":"%sT22:10:00+05:00"}`, iso(today.AddDate(0, 0, -age)))
	}
	cases := []struct{ pending, log, want string }{
		{record(0), "", ""}, {record(1), "", "Незакрытый прогон"}, {record(3), "", "Незакрытый прогон"},
		{record(4), "", "истёк"}, {strings.Replace(record(19), `"t"`, `"QA нейросетью"`, 1), "", "19 дн."}, {`{"at":"не-дата"}`, "", "Незакрытый прогон"},
		{"", "", "прогонов ещё не было"}, {"", record(0), ""}, {"", record(1), ""},
		{"", record(9) + "\n" + record(5), "прогонов 2, последний 5 дн."}, {"", record(5) + "\n{", "прогонов 1"}, {record(1), record(9), "Незакрытый прогон"},
	}
	for _, threshold := range []int{3, 1000000} {
		label := "самопроверка"
		if threshold != 3 {
			label = "подсадка «протухания нет»"
		}
		passed := 0
		var details strings.Builder
		for i, c := range cases {
			got := parsePractice(c.log, c.pending).line(today, threshold)
			ok := strings.Contains(got, c.want) && (c.want != "" || got == "")
			planted := threshold != 3 && (i == 3 || i == 4)
			if ok == planted {
				return fmt.Errorf("%s %d: %s", label, i+1, got)
			}
			if ok {
				passed++
			} else {
				name := "pending на день дальше порога — истёк"
				if i == 4 {
					name = "pending 19 дней — истёк, старую не ждём"
				}
				fmt.Fprintf(&details, "   ✗ %s → '%s'\n", name, strings.ReplaceAll(got, "\n", `\n`))
			}
		}
		fmt.Fprintf(out, "%s: %d из %d\n", label, passed, len(cases))
		fmt.Fprint(out, details.String())
	}
	fmt.Fprintln(out, "не проверено: доставка сообщения и сам прогон kbdrill")
	return nil
}
