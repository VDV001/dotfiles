package main

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func decode(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func hubs(dir string, out, diag io.Writer) error {
	const window = 14
	paths, err := filepath.Glob(filepath.Join(dir, "candidates_*.json"))
	if err != nil {
		return err
	}
	var history [window]map[string]bool
	runs := 0
	for _, path := range paths {
		var doc struct {
			Stats struct {
				Errors []string `json:"errors"`
			} `json:"stats"`
		}
		if err := decode(path, &doc); err != nil {
			fmt.Fprintln(diag, "не прочитан файл сбора:", filepath.Base(path))
			continue
		}
		seen := map[string]bool{}
		for _, s := range doc.Stats.Errors {
			hub, _, _ := strings.Cut(s, ":")
			seen[strings.TrimSpace(hub)] = true
		}
		history[runs%window] = seen
		runs++
	}
	if runs < window {
		fmt.Fprintf(diag, "прогонов всего %d, окна в %d нет — проверять не на чем\n", runs, window)
		return nil
	}
	counts := map[string]int{}
	for _, seen := range history {
		for hub := range seen {
			counts[hub]++
		}
	}
	names := slices.SortedFunc(maps.Keys(counts), func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), strings.Compare(a, b))
	})
	for _, hub := range names {
		if counts[hub] >= 3 {
			fmt.Fprintf(out, "%s|%d/%d\n", hub, counts[hub], window)
		}
	}
	return nil
}

var jobPatterns = map[string]string{
	"digest-run":     "digest/out/logs/run_*.log",
	"digest-remind":  "digest/out/logs/remind_*.log",
	"audit-watch":    "digest/out/logs/audit_*.log",
	"digest-catchup": "digest/out/logs/catchup_*.log",
	"habr-inbox":     "knowledge-base/_tools/logs/habr_inbox_*.log",
}

// Go's word boundary is ASCII-only. СБОЙ and СО СБОЯМИ need Unicode boundaries.
var failed = regexp.MustCompile(`(^|[\s\pZ\v\x{85}])(FAIL|СБОЙ|СО СБОЯМИ)($|[^\pL\pN_])|Traceback \(most recent call last\)|send error:|command not found|No such file or directory|Permission denied`)
var stamp = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

func logs(window int, out io.Writer) error {
	if window < 1 {
		return errors.New("--window должен быть положительным")
	}
	for _, name := range slices.Sorted(maps.Keys(jobPatterns)) {
		paths, err := filepath.Glob(jobPatterns[name])
		if err != nil {
			return err
		}
		slices.Reverse(paths)
		var count, bad int
		var last string
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			count++
			if failed.Match(data) {
				bad++
				if last == "" {
					base := filepath.Base(path)
					last = cmp.Or(stamp.FindString(base), base)
				}
			}
			if count == window {
				break
			}
		}
		if count >= 8 && 4*bad >= count {
			fmt.Fprintf(out, "LOGFAIL|%s|%d/%d прогонов за окно · последний %s\n", name, bad, count, last)
		}
	}
	return nil
}

type entry struct {
	URL     string `json:"url"`
	File    string `json:"file"`
	Version string `json:"version"`
}
type card struct {
	ID any `json:"habr_id"`
}

// Historical exports store either an array or a named array in an object.
func rows[T any](path string, names ...string) ([]T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		var doc map[string]jsontext.Value
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		data = nil
		for _, name := range names {
			if val, ok := doc[name]; ok {
				data = val
				break
			}
		}
		if data == nil {
			return nil, nil
		}
	}
	var list []T
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return list, nil
}

var article = regexp.MustCompile(`/(\d{6,8})/?`)

func cards(dir, catalog, today string, out io.Writer) error {
	entries, err := rows[entry](catalog, "entries", "items")
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, e := range entries {
		for _, s := range []string{e.URL, e.File} {
			for _, m := range article.FindAllStringSubmatch(s, -1) {
				known[m[1]] = true
			}
		}
	}
	paths, err := filepath.Glob(filepath.Join(dir, "cards_*.json"))
	if err != nil {
		return err
	}
	var seen, skipped, noid, gaps int
	for _, path := range paths {
		date := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "cards_"), ".json")
		if today != "" && date >= today {
			skipped++
			continue
		}
		list, err := rows[card](path, "cards")
		if err != nil {
			return err
		}
		var missing []string
		n := 0
		for _, c := range list {
			id := fmt.Sprint(c.ID)
			if num, ok := c.ID.(float64); ok {
				id = strconv.FormatFloat(num, 'f', -1, 64)
			}
			if c.ID == nil || id == "" || id == "None" {
				noid++
				continue
			}
			n++
			if !known[id] {
				missing = append(missing, "#"+id)
			}
		}
		if n == 0 {
			continue
		}
		seen++
		if len(missing) > 0 {
			gaps++
			fmt.Fprintf(out, "CARDS:%s|дайджест %s: карточек %d, не заведено в каталог %d — %s\n", date, date, n, len(missing), strings.Join(missing, ", "))
		}
	}
	if seen == 0 {
		fmt.Fprintf(out, "НЕЧЕГО ПРОВЕРЯТЬ: файлов карточек с номерами статей нет (пропущено сегодняшних: %d, карточек без номера: %d)\n", skipped, noid)
	} else if gaps == 0 {
		fmt.Fprintf(out, "чисто: осмотрено дней %d, каталог знает %d записей; сегодняшних файлов пропущено %d. НЕ проверено: карточек без номера статьи %d — в файлах до августа 2026 его нет вовсе.\n", seen, len(entries), skipped, noid)
	}
	return nil
}
