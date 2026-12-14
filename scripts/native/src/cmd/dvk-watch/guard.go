package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	cyr = regexp.MustCompile(`[а-яёА-ЯЁ]`)
	// The first unescaped character may not be '*' or '/' (comment).
	jsLiteral = regexp.MustCompile(`/(?:[^*/\\\n"']|\\.)(?:[^/\\\n"']|\\.)*/[gimsuyd]*`)
	jsTrap    = regexp.MustCompile(`\\[wbB]`)
	asciiMode = regexp.MustCompile(`(?:^|[^\pL\pN_])(re\.(?:ASCII|A))(?:$|[^\pL\pN_])`)
	noYo      = regexp.MustCompile(`\[\^?[^\]]*[аА]-[яЯ][^\]]*\]`)
)

func quoted(prefix string) bool {
	return strings.ContainsAny(prefix, "#\x60") || strings.Count(prefix, `"`)%2 != 0 || strings.Count(prefix, "'")%2 != 0
}

type findings struct{ blind, look []string }

func (f *findings) scan(path, text string) {
	if !cyr.MatchString(text) {
		return
	}
	python := strings.HasSuffix(path, ".py")
	n := 0
	for line := range strings.SplitSeq(text, "\n") {
		n++
		if python {
			if m := asciiMode.FindStringSubmatchIndex(line); m != nil && !quoted(line[:m[2]]) {
				f.blind = append(f.blind, fmt.Sprintf("ASCII-РЕЖИМ|%s:%d — %.70s", path, n, strings.TrimSpace(line)))
			}
		} else {
			for _, frag := range jsLiteral.FindAllString(line, -1) {
				if jsTrap.MatchString(frag) {
					f.blind = append(f.blind, fmt.Sprintf("JS-ЛОВУШКА|%s:%d — %.70s", path, n, frag))
				}
			}
		}
		if s := noYo.FindString(line); s != "" && !strings.ContainsAny(s, "ёЁ") {
			f.look = append(f.look, fmt.Sprintf("  · %s:%d — %.70s", path, n, s))
		}
	}
}

func guard(out io.Writer) (int, error) {
	checked := 0
	var f findings
	for _, root := range []string{"_tools", "digest", "docs", "knowledge-base", "outputs"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			name := d.Name()
			if d.IsDir() {
				switch name {
				case ".superseded", "node_modules", ".git", "out":
					return filepath.SkipDir
				}
				return nil
			}
			if !slices.Contains([]string{".py", ".js", ".html", ".htm"}, filepath.Ext(name)) ||
				name == "cyrillic_regex_guard.py" || path == "docs/architecture-map/index.html" || strings.Contains(name, ".bak") || strings.Contains(name, ".local.") {
				return nil
			}
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
			checked++
			b, err := os.ReadFile(path)
			if err == nil && utf8.Valid(b) {
				f.scan(path, strings.ReplaceAll(string(b), "\r\n", "\n"))
			}
			return nil
		})
		if err != nil {
			return 2, err
		}
	}
	for _, s := range f.blind {
		fmt.Fprintln(out, s)
	}
	if len(f.blind) == 0 {
		fmt.Fprintln(out, "слепых регулярок нет · проверено файлов:", checked)
	}
	if len(f.look) > 0 {
		fmt.Fprintf(out, "\nк глазам — классов кириллицы без «ё»: %d (бывает ли «ё» в этом слове? тогда слепота, иначе шум)\n", len(f.look))
		for _, s := range f.look {
			fmt.Fprintln(out, s)
		}
	}
	fmt.Fprintln(out, "\n⚠ сторож НЕ проверяет: смысл регулярки, сборку шаблона в рантайме, shell-утилиты (правило 25) и отсутствие совпадения как таковое.")
	return min(1, len(f.blind)), nil
}
