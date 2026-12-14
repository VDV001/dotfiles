package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	footerBlock  = regexp.MustCompile(`(?s)<footer>(.*?)</footer>`)
	cardCount    = regexp.MustCompile(`(\d+) карточек`)
	markedCount  = regexp.MustCompile(`\((\d+) с отметкой`)
	sheetVersion = regexp.MustCompile(`шпаргалка (\d+\.\d+\.\d+)`)
	sheetDate    = regexp.MustCompile(`(?:^|[^\pL\pN_])(20\d\d-\d\d-\d\d)(?:$|[^\pL\pN_])`)
)

// Replace the first captured value, retaining all surrounding text.
func replaceField(text string, field *regexp.Regexp, value string) string {
	m := field.FindStringSubmatchIndex(text)
	if m == nil {
		return text
	}
	return text[:m[2]] + value + text[m[3]:]
}

func inspectFooter(html, want, today string) ([]string, string) {
	pos := footerBlock.FindStringSubmatchIndex(html)
	if pos == nil {
		return nil, html
	}
	text := html[pos[2]:pos[3]]
	count := cardCount.FindStringSubmatch(text)
	if count == nil {
		return nil, html
	}
	var issues []string
	cards := strings.Count(html, `class="card"`)
	marked := strings.Count(html, `class="chk"`)
	if n, _ := strconv.Atoi(count[1]); n != cards {
		issues = append(issues, fmt.Sprintf("карточек в подвале %d, в разметке %d", n, cards))
	}
	if m := markedCount.FindStringSubmatch(text); m != nil {
		if n, _ := strconv.Atoi(m[1]); n != marked {
			issues = append(issues, fmt.Sprintf("с отметкой в подвале %s, в разметке %d", m[1], marked))
		}
	}
	if m := sheetVersion.FindStringSubmatch(text); m != nil && want != "" && m[1] != want {
		issues = append(issues, fmt.Sprintf("версия в подвале %s, в каталоге %s", m[1], want))
	}
	fixed := replaceField(text, cardCount, strconv.Itoa(cards))
	fixed = replaceField(fixed, markedCount, strconv.Itoa(marked))
	if want != "" {
		fixed = replaceField(fixed, sheetVersion, want)
	}
	if fixed == text {
		return issues, html
	}
	return issues, html[:pos[2]] + replaceField(fixed, sheetDate, today) + html[pos[3]:]
}

func footer(catalog string, fix bool, today string, out io.Writer) (int, error) {
	entries, err := rows[entry](catalog, "entries", "items")
	if err != nil {
		return 2, err
	}
	versions := map[string]string{}
	for _, e := range entries {
		versions[e.File] = e.Version
	}
	pages, err := filepath.Glob("knowledge-base/creations/cheatsheets/*/*.html")
	if err != nil {
		return 2, err
	}
	bad := 0
	var changed []string
	for _, p := range pages {
		data, err := os.ReadFile(p)
		if err != nil {
			return 2, err
		}
		name := filepath.Base(p)
		html := string(data)
		findings, fixed := inspectFooter(html, versions[strings.TrimPrefix(p, "knowledge-base/")], today)
		if fix {
			if fixed != html {
				if err := os.WriteFile(p, []byte(fixed), 0644); err != nil {
					return 2, err
				}
				changed = append(changed, name)
			}
			continue
		}
		for _, s := range findings {
			fmt.Fprintf(out, "  [%s] %s\n", name, s)
			bad++
		}
	}
	if fix {
		if len(changed) == 0 {
			changed = []string{"нечего"}
		}
		fmt.Fprintln(out, "переписано:", strings.Join(changed, ", "))
		return 0, nil
	}
	fmt.Fprintln(out, "расхождений:", bad)
	fmt.Fprintln(out, "не проверяется: версия самого движка в подвале, дата правки и смысл текста вокруг чисел")
	return min(1, bad), nil
}
