package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	pass    = "ПРОШЛА"
	fail    = "НЕ ПРОШЛА"
	nothing = "НЕЧЕГО ПРОВЕРЯТЬ"
)

type result struct{ verdict, detail string }

func verdict(v, format string, args ...any) result { return result{v, fmt.Sprintf(format, args...)} }

type checks struct {
	f   fs.FS
	day string
}

func reason(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "нет файла"
	}
	if _, ok := errors.AsType[*fs.PathError](err); ok {
		return "не читается: " + err.Error()
	}
	return "не разбирается: " + err.Error()
}

var configs = []string{"digest/gap-topics.json", "digest/tracks.json", "knowledge-base/_data/search-synonyms.json"}

func (c checks) config() result {
	var bad []string
	for _, p := range configs {
		var data any
		if err := read(c.f, p, &data); err != nil {
			bad = append(bad, filepath.Base(p)+" — "+reason(err))
		} else if data == nil {
			bad = append(bad, filepath.Base(p)+" — null")
		}
	}
	if len(bad) > 0 {
		return result{fail, strings.Join(bad, "; ")}
	}
	return verdict(pass, "%d файла читаются", len(configs))
}

func (c checks) collector() result {
	var doc struct {
		Stats stats `json:"stats"`
	}
	if err := read(c.f, candidateFile(c.day), &doc); err != nil {
		return verdict(nothing, "сбора за %s нет (%s) — работать не с чем, но и ломаться нечему", c.day, reason(err))
	}
	raw, n := doc.Stats.Raw, len(doc.Stats.Errors)
	if n == 0 {
		return verdict(pass, "%d сырых, ошибок нет", raw)
	}
	if raw == 0 {
		return verdict(fail, "спросить не смогли: 0 сырых при %d ошибках", n)
	}
	return verdict(fail, "частичный сбор: %d сырых, упало источников %d", raw, n)
}

var versionPattern = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)`)

func version(s string) []int {
	parts := versionPattern.FindStringSubmatch(s)
	if parts == nil {
		return nil
	}
	var v []int
	for _, p := range parts[1:] {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		v = append(v, n)
	}
	return v
}

func compareVersions(built, tag string) result {
	b, t := version(built), version(tag)
	if b == nil || t == nil {
		return verdict(nothing, "собран %s, тег %s — номер версии не разобрать", built, tag)
	}
	switch slices.Compare(b, t) {
	case 0:
		return verdict(pass, "собран %s, последний тег %s", built, tag)
	case 1:
		return verdict(pass, "собран %s — НОВЕЕ тега %s: main впереди выпуска, это норма", built, tag)
	default:
		return verdict(fail, "собран %s, а тег уже %s — работаю СТАРЬЁМ, нужен kbup", built, tag)
	}
}

func output(bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, bin, args...).Output()
	return strings.TrimSpace(string(b)), err
}

func checkVersion() result {
	home, err := os.UserHomeDir()
	if err != nil {
		return result{nothing, err.Error()}
	}
	bin := filepath.Join(home, "Applications/kb.app/Contents/MacOS/kbengine")
	if info, err := os.Stat(bin); err != nil || info.Mode()&0111 == 0 {
		bin = "kbengine"
	}
	text, err := output(bin, "version")
	if err != nil {
		return verdict(nothing, "kbengine не запускается (%v) — сверять не с чем", err)
	}
	built, _, _ := strings.Cut(text, "\n")
	if built == "" {
		return result{nothing, "kbengine молчит о версии"}
	}
	repo := filepath.Join(home, "git/kb-engine")
	if info, err := os.Stat(filepath.Join(repo, ".git")); err != nil || !info.IsDir() {
		return verdict(nothing, "собран %s; репозитория рядом нет, сравнить не с чем", built)
	}
	tag, err := output("git", "-C", repo, "describe", "--tags", "--match", "v[0-9]*", "--exclude", "*-*", "--abbrev=0", "origin/main")
	if err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			return verdict(nothing, "собран %s; тег не спросить", built)
		}
	}
	if tag == "" {
		return verdict(nothing, "собран %s; тегов в репозитории нет", built)
	}
	return compareVersions(built, tag)
}

func (c checks) regression() result {
	paths, err := fs.Glob(c.f, out+"candidates_*.json")
	if err != nil {
		return result{fail, err.Error()}
	}
	const window = 5
	var runs []set
	for _, p := range slices.Backward(paths) {
		if clip(strings.TrimPrefix(p, out+"candidates_"), 10) > c.day {
			continue
		}
		var doc struct {
			Stats stats `json:"stats"`
		}
		if read(c.f, p, &doc) != nil {
			continue
		}
		runs = append(runs, hubsWithErrors(doc.Stats.Errors))
		if len(runs) == window+1 {
			break
		}
	}
	if len(runs) < 2 {
		return verdict(nothing, "прогонов %d — регрессию видно только со второго", len(runs))
	}
	fresh := runs[0]
	for _, prior := range runs[1:] {
		for h := range prior {
			delete(fresh, h)
		}
	}
	if len(fresh) > 0 {
		return verdict(fail, "отвалились впервые за %d прогонов: %s", len(runs)-1, strings.Join(slices.Sorted(maps.Keys(fresh)), ", "))
	}
	return verdict(pass, "новых падений нет (окно %d прогонов)", len(runs)-1)
}

func parseTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (c checks) freshness() result {
	var doc report
	if err := read(c.f, candidateFile(c.day), &doc); err != nil {
		return verdict(nothing, "сбора нет (%s)", reason(err))
	}
	n := len(doc.Candidates)
	if n == 0 {
		return result{nothing, "кандидатов ноль — у чего проверять отметку времени"}
	}
	at, ok := parseTime(doc.Generated)
	if !ok || doc.Hours == 0 {
		return result{nothing, "сбор не называет окно или момент — проверять свежесть нечем, кроме догадки"}
	}
	missing, stale := 0, 0
	for _, a := range doc.Candidates {
		t, ok := parseTime(value(a.Published))
		if !ok {
			missing++
		} else if at.Sub(t) > time.Duration(doc.Hours)*time.Hour {
			stale++
		}
	}
	if missing > 0 {
		return verdict(fail, "без отметки времени %d из %d", missing, n)
	}
	if stale > 0 {
		return verdict(fail, "старше %d ч на момент сбора: %d из %d", doc.Hours, stale, n)
	}
	return verdict(pass, "%d кандидатов, все в пределах %d ч от момента сбора", n, doc.Hours)
}

func (c checks) state() result {
	var missing []string
	for _, name := range []string{".hubs_seen.txt", ".audit_seen.txt"} {
		if !exists(c.f, out+name) {
			missing = append(missing, name)
		}
	}
	switch len(missing) {
	case 2:
		return result{nothing, "следов прошлых прогонов нет вовсе — первый запуск"}
	case 1:
		return result{fail, "пропал след: " + missing[0]}
	default:
		return result{pass, "2 файла состояния на месте"}
	}
}

func (c checks) base() result {
	var doc struct {
		Entries []any `json:"entries"`
	}
	if err := read(c.f, catalog, &doc); err != nil {
		return result{fail, "каталог " + reason(err)}
	}
	if len(doc.Entries) == 0 {
		return result{fail, "каталог читается, но записей ноль"}
	}
	return result{pass, "каталог отвечает, записи есть"}
}

var angle = regexp.MustCompile(`<[^>]{1,40}>`)
var knownTag = regexp.MustCompile(`^</?(?:b|i|u|s|a|em|strong|code|pre|br)(?:[^\pL\pN_]|$)`)

func problem(text string) string {
	if strings.TrimSpace(text) == "" {
		return "без текста"
	}
	for _, stub := range []string{"TODO", "TBD", "…суть", "XXX"} {
		if strings.Contains(text, stub) {
			return "содержит заглушку '" + stub + "'"
		}
	}
	for _, s := range angle.FindAllString(text, -1) {
		if !knownTag.MatchString(s) {
			return "содержит незаполненный шаблон '" + s + "'"
		}
	}
	return ""
}

func (c checks) cards() result {
	var doc cards
	if err := read(c.f, cardsFile(c.day), &doc); err != nil {
		return verdict(nothing, "карточек за %s ещё нет (%s) — проверять нечего", c.day, reason(err))
	}
	if len(doc.Cards) == 0 {
		return result{fail, "файл карточек есть, а карточек в нём ноль"}
	}
	var bad []string
	for i, a := range doc.Cards {
		if what := problem(a.Text); what != "" {
			bad = append(bad, fmt.Sprintf("#%d %s", i+1, what))
		}
	}
	if len(bad) > 0 {
		return result{fail, strings.Join(bad, "; ")}
	}
	return verdict(pass, "%d карточек, заглушек нет", len(doc.Cards))
}

func checked(check func() result) (r result) {
	defer func() {
		if v := recover(); v != nil {
			r = verdict(fail, "проверка упала: %v", v)
		}
	}()
	return check()
}

func preflight(day string) error {
	c := checks{local, day}
	locks := []struct {
		name  string
		check func() result
	}{
		{"конфигурация валидна", c.config}, {"сборщик отработал", c.collector}, {"версия совпала", checkVersion}, {"регрессий источников нет", c.regression}, {"данные свежие", c.freshness}, {"файл состояния на месте", c.state}, {"база наполнена", c.base}, {"выход чист", c.cards},
	}
	var failed, skipped []string
	width := 0
	for _, l := range locks {
		width = max(width, utf8.RuneCountInString(l.name))
	}
	for i, l := range locks {
		r := checked(l.check)
		fmt.Printf("%d. %-*s  %-16s %s\n", i+1, width, l.name, r.verdict, r.detail)
		switch r.verdict {
		case fail:
			failed = append(failed, l.name)
		case nothing:
			skipped = append(skipped, l.name)
		}
	}
	fmt.Printf("\nзамков: %d · прошли %d · не прошли %d · нечего проверять %d\n", len(locks), len(locks)-len(failed)-len(skipped), len(failed), len(skipped))
	if len(skipped) > 0 {
		fmt.Println("не проверялось: " + strings.Join(skipped, ", "))
	}
	if len(failed) > 0 {
		return errors.New("НЕ ПРОШЛИ: " + strings.Join(failed, ", "))
	}
	return nil
}
