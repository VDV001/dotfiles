package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&#x27;")

func hubsWithErrors(errs []string) set {
	hs := set{}
	for _, e := range errs {
		h, _, _ := strings.Cut(e, ":")
		hs[strings.TrimSpace(h)] = true
	}
	return hs
}

func remind(f fs.FS, day string) (string, error) {
	for _, p := range []string{cardsFile(day), briefFile(day), out + ".reminded_" + day} {
		if exists(f, p) {
			return "", nil
		}
	}
	var doc report
	err := read(f, candidateFile(day), &doc)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("⚠️ Дайджест %s: не собрались даже кандидаты.\nЭто не «забыл разобрать», а сломанный сбор — модель тут ни при чём.\nЛог: digest/out/logs/run_%s.log", day, day), nil
	}
	if err != nil {
		return "", err
	}
	st := doc.Stats
	if st.Raw == 0 && len(st.Errors) > 0 {
		names := slices.Sorted(maps.Keys(hubsWithErrors(st.Errors)))
		return fmt.Sprintf("⚠️ Дайджест %s: сбор не состоялся.\nНи одной статьи не получено, хабов с ошибкой: %d.\n  %s\n\nПервая ошибка: %s\n\nЭто НЕ «сегодня статей не было» — спросить не смогли.\nЛог: digest/out/logs/run_%s.log", doc.Date, len(st.Errors), strings.Join(names, ", "), clip(st.Errors[0], 160), doc.Date), nil
	}
	if st.New == 0 {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "📰 Дайджест за %s ещё не разобран.\nЖдут %d новых статей. Сверху:\n", doc.Date, st.New)
	for _, a := range doc.Candidates[:min(3, len(doc.Candidates))] {
		title := strings.TrimSpace(a.Title)
		if utf8.RuneCountInString(title) > 70 {
			title = clip(title, 69) + "…"
		}
		fmt.Fprintf(&b, "  · %s\n", escape.Replace(title))
	}
	fmt.Fprintf(&b, "\nВ Codex напиши «Разбери дайджест за %s»", doc.Date)
	return b.String(), nil
}

var wordPart = regexp.MustCompile(`[\pL\pN_]+`)
var shownID = regexp.MustCompile(`^[0-9]{6,8}$`)

func weekly(f fs.FS, day time.Time) (string, error) {
	m, err := loadModel(f)
	if err != nil {
		return "", err
	}
	seen := set{}
	for _, pattern := range []string{out + "cards_*.json", out + "digest_*.md"} {
		paths, err := fs.Glob(f, pattern)
		if err != nil {
			return "", err
		}
		for _, p := range paths {
			data, err := fs.ReadFile(f, p)
			if err != nil {
				continue
			}
			for _, w := range wordPart.FindAllString(string(data), -1) {
				if shownID.MatchString(w) {
					seen[w] = true
				}
			}
		}
	}
	var pool []article
	for i := range 7 {
		var doc report
		err := read(f, candidateFile(day.AddDate(0, 0, -1-i).Format(time.DateOnly)), &doc)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		for _, a := range doc.Candidates {
			if seen[a.id()] {
				continue
			}
			seen[a.id()] = true
			score, hits := m.score(a)
			a.Score = new(score)
			a.Hits = hits
			pool = append(pool, a)
		}
	}
	rank(pool)
	n := 0
	for n < min(3, len(pool)) && *pool[n].Score >= 0.5 {
		n++
	}
	if n == 0 {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "🗓 Недельный добор: %d статьи, которые не попали ни в один дневной разбор.\n\n", n)
	for _, a := range pool[:n] {
		fmt.Fprintf(&b, "%+.2f  %s\n", *a.Score, escape.Replace(a.Title))
		if len(a.Hits) > 0 {
			fmt.Fprintf(&b, "      сработали: %s\n", strings.Join(a.Hits[:min(5, len(a.Hits))], ", "))
		}
		fmt.Fprintf(&b, "      %s\n\n", escape.Replace(a.URL))
	}
	fmt.Fprintf(&b, "Всего за неделю мимо разбора прошло %d; показаны верхние по полезности.", len(pool))
	return b.String(), nil
}
