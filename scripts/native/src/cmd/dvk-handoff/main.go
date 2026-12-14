// Command dvk-handoff supplies context at SessionStart and a nonblocking reminder on Stop.
package main

import (
	"cmp"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type event struct {
	CWD        *string `json:"cwd"`
	Hook       string  `json:"hook_event_name"`
	Active     bool    `json:"stop_hook_active"`
	Transcript string  `json:"transcript_path"`
}

type context struct {
	Hook string `json:"hookEventName"`
	Text string `json:"additionalContext"`
}

type result struct {
	Output  *context `json:"hookSpecificOutput,omitzero"`
	Message string   `json:"systemMessage,omitempty"`
}

func projectRoot(cwd string) string {
	dir, err := filepath.Abs(cwd)
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for {
		for _, marker := range []string{".git", ".claude/handoffs", "memory/chronicles.md", "memory/MEMORY.md"} {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

type note struct {
	path, name, date string
	modified         time.Time
}

func notes(root, dir string) []note {
	var out []note
	for _, folder := range []string{dir, filepath.Join(root, "outputs")} {
		list, _ := os.ReadDir(folder)
		for _, entry := range list {
			name := entry.Name()
			if ok, _ := filepath.Match("????-??-??_*.md", name); !ok || folder != dir && !strings.HasSuffix(name, "_handoff.md") {
				continue
			}
			path := filepath.Join(folder, name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				out = append(out, note{path, name, string([]rune(name)[:10]), info.ModTime()})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b note) int {
		return cmp.Or(strings.Compare(b.date, a.date), b.modified.Compare(a.modified), strings.Compare(b.name, a.name))
	})
	return out
}

var headings = regexp.MustCompile("(?m)^##[ \t]+(.+)$")
var sectionNames = []string{"сделано", "не сработало", "следующий шаг"}

func sections(text string) map[string]string {
	fields := make(map[string]string)
	indices := headings.FindAllStringSubmatchIndex(text, -1)
	for i, match := range indices {
		title := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(text[match[2]:match[3]])), "что ")
		end := len(text)
		if i+1 < len(indices) {
			end = indices[i+1][0]
		}
		for _, key := range sectionNames {
			if title == key || strings.HasPrefix(title, key+" /") {
				if _, exists := fields[key]; !exists {
					fields[key] = strings.TrimSpace(text[match[1]:end])
				}
				break
			}
		}
	}
	return fields
}

func readText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("invalid UTF-8")
	}
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n"), nil
}

func complete(n note) (map[string]string, error) {
	text, err := readText(n.path)
	if err != nil {
		return nil, err
	}
	fields := sections(text)
	for _, key := range sectionNames {
		if fields[key] == "" {
			return nil, nil
		}
	}
	return fields, nil
}

func excerpt(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	head := string([]rune(s)[:limit-1])
	trimmed := strings.TrimRightFunc(head, unicode.IsSpace)
	if i := strings.LastIndexFunc(trimmed, unicode.IsSpace); i >= 0 {
		head = strings.TrimRightFunc(trimmed[:i], unicode.IsSpace)
	} else if trimmed != head {
		head = trimmed
	}
	return head + "…"
}

var wordPattern = regexp.MustCompile(`[\p{L}\p{N}]+`)
var decimal = regexp.MustCompile(`^\p{Nd}+$`)
var datePrefix = regexp.MustCompile(`^\p{Nd}{4}-\p{Nd}{2}-\p{Nd}{2}([^\p{L}\p{N}_]|$)`)

func words(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range wordPattern.FindAllString(strings.ToLower(text), -1) {
		if utf8.RuneCountInString(w) >= 3 || decimal.MatchString(w) {
			out[w] = true
		}
	}
	return out
}

func decisions(path, filename string) (string, error) {
	// ponytail: до запроса пользователя известна лишь тема файла. Остальную историю подбирает $start.
	_, topicName, _ := strings.Cut(strings.TrimSuffix(filename, ".md"), "_")
	topic := words(topicName)
	if len(topic) == 0 {
		return "", nil
	}
	text, err := readText(path)
	if err != nil {
		return "", err
	}
	var previous, last string
	for line := range strings.SplitSeq(text, "\n") {
		if !datePrefix.MatchString(line) {
			continue
		}
		for word := range words(string([]rune(line)[10:])) {
			if topic[word] {
				previous, last = last, excerpt(strings.TrimSpace(line), 250)
				break
			}
		}
	}
	if previous != "" {
		return previous + "\n" + last, nil
	}
	return last, nil
}

func regular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func sessionStart(root, dir string) result {
	lines := []string{"Проект: " + root}
	var filename string
	for _, n := range notes(root, dir) {
		selected, err := complete(n)
		if err != nil || selected == nil {
			continue
		}
		filename = n.name
		lines = append(lines, "Последний handoff: "+n.path, "Следующий шаг\n"+excerpt(selected["следующий шаг"], 700), "НЕ сработало\n"+excerpt(selected["не сработало"], 420))
		break
	}
	if path := filepath.Join(root, "memory", "chronicles.md"); regular(path) {
		lines = append(lines, "Хроника проекта: "+path)
		matches, err := decisions(path, filename)
		if err == nil && matches != "" {
			lines = append(lines, matches)
		}
	}
	if path := filepath.Join(root, "memory", "MEMORY.md"); regular(path) {
		lines = append(lines, "Индекс памяти проекта: "+path)
	}
	if len(lines) == 1 {
		return result{}
	}
	return result{Output: &context{"SessionStart", strings.Join(lines, "\n\n")}}
}

func stop(e event, root, dir string, now time.Time) result {
	if e.Active || e.Transcript == "" {
		return result{}
	}
	if folder, err := os.Stat(dir); err != nil || !folder.IsDir() {
		return result{}
	}
	info, err := os.Stat(e.Transcript)
	if err != nil {
		return result{}
	}
	start := started(info)
	if now.Sub(start) < 15*time.Minute {
		return result{}
	}
	today := now.Format(time.DateOnly)
	for _, n := range notes(root, dir) {
		if n.date != today || n.modified.Before(start) {
			continue
		}
		if fields, err := complete(n); err == nil && fields != nil {
			return result{}
		}
	}
	return result{Message: fmt.Sprintf("Сессия длится не менее 15 минут. Запиши handoff по шаблону %s в %s/YYYY-MM-DD_тема.md. Если каталог handoffs доступен только для чтения, сохрани черновик в %s/YYYY-MM-DD_тема_handoff.md с разделами «Сделано», «НЕ сработало» и «Следующий шаг».", filepath.Join(dir, "TEMPLATE.md"), dir, filepath.Join(root, "outputs"))}
}

func run(in io.Reader, now time.Time) result {
	var e event
	if json.UnmarshalRead(in, &e) != nil || e.CWD == nil {
		return result{}
	}
	root := projectRoot(*e.CWD)
	if root == "" {
		return result{}
	}
	dir := filepath.Join(root, ".claude", "handoffs")
	switch e.Hook {
	case "SessionStart":
		return sessionStart(root, dir)
	case "Stop":
		return stop(e, root, dir, now)
	}
	return result{}
}

func main() {
	data, err := json.Marshal(run(os.Stdin, time.Now()))
	if err != nil {
		fmt.Println("{}")
		return
	}
	fmt.Println(string(data))
}
