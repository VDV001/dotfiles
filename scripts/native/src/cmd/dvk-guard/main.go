// dvk-guard --watch compares installed skills, plugin scripts and hooks with
// the last delivered snapshot. Exit 0 means baseline/quiet, 1 changes, 2 error.
package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type state struct {
	Taken string `json:"taken_at"`
	Files files  `json:"files"`
}

func save(path string, now files) error {
	data, err := json.Marshal(state{time.Now().UTC().Format("2006-01-02T15:04:05.000000-07:00"), now}, json.Deterministic(true), jsontext.WithIndent(" "))
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".guard-*")
	if err != nil {
		return err
	}
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func agentHook(path string) bool {
	if strings.Contains(path, "node_modules") || strings.Contains(path, "/dist/") || strings.Contains(path, "/vendor/") {
		return false
	}
	return hookConfig(filepath.Base(path)) || strings.Contains(path, "/hooks/")
}

func report(prev, now files, limit int) string {
	var added, changed, removed []string
	for path, value := range now {
		if old, ok := prev[path]; !ok {
			added = append(added, path)
		} else if old != value {
			changed = append(changed, path)
		}
	}
	for path := range prev {
		if _, ok := now[path]; !ok {
			removed = append(removed, path)
		}
	}
	var lines []string
	for _, group := range []struct {
		title, mark string
		items       []string
	}{
		{"ПОЯВИЛОСЬ", "+", added}, {"ИЗМЕНИЛОСЬ", "~", changed}, {"исчезло", "-", removed},
	} {
		if len(group.items) == 0 {
			continue
		}
		slices.Sort(group.items)
		lines = append(lines, fmt.Sprintf("%s: %d", group.title, len(group.items)))
		var units, hooks, rest []string
		prefix := "  " + group.mark + " "
		for _, p := range group.items {
			switch {
			case strings.HasPrefix(p, "ЕДИНИЦА "):
				units = append(units, prefix+p)
			case agentHook(p):
				hooks = append(hooks, prefix+"ХУК "+p)
			default:
				rest = append(rest, prefix+p)
			}
		}
		lines = append(lines, units...)
		lines = append(lines, hooks...)
		lines = append(lines, rest[:min(limit, len(rest))]...)
		if len(rest) > limit {
			lines = append(lines, fmt.Sprintf("  … ещё %d не показано", len(rest)-limit))
		}
	}
	return strings.Join(lines, "\n")
}

func run(args []string, out, diag io.Writer) (int, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return 2, err
	}
	flags := flag.NewFlagSet("dvk-guard", flag.ContinueOnError)
	flags.SetOutput(diag)
	watch := flags.Bool("watch", false, "сравнить с прошлым снимком")
	notify := flags.Bool("notify", false, "сообщать о находках")
	dry := flags.Bool("dry-run", false, "не отправлять и не записывать состояние")
	path := flags.String("state", filepath.Join(home, "claude-cowork/digest/out/.skill_guard_state.json"), "снимок")
	limit := flags.Int("limit", 15, "число обычных файлов на раздел")
	var roots, hooks []string
	flags.Func("root", "корень навыков (можно повторять)", func(v string) error { roots = append(roots, v); return nil })
	flags.Func("hooks", "каталог хуков (можно повторять)", func(v string) error { hooks = append(hooks, v); return nil })
	if err := flags.Parse(args); err != nil {
		return 2, err
	}
	if !*watch || *limit < 0 || flags.NArg() != 0 || *path == "" {
		return 2, errors.New("нужен --watch, непустой --state и неотрицательный --limit")
	}
	now, err := snapshot(home, "/nix/store", roots, hooks)
	if err != nil {
		return 2, err
	}
	data, err := os.ReadFile(*path)
	if errors.Is(err, os.ErrNotExist) {
		if *dry {
			fmt.Fprintf(out, "Первый снимок, %d файлов. Пробный запуск без записи.\n", len(now))
			return 0, nil
		}
		if err := save(*path, now); err != nil {
			return 2, err
		}
		fmt.Fprintf(out, "первый запуск — запомнено %d исполняемых файлов, ничего не сообщаю\n", len(now))
		return 0, nil
	}
	var prev state
	if err != nil || json.Unmarshal(data, &prev) != nil || prev.Files == nil {
		return 2, errors.New("Не удалось прочитать прошлый снимок. Оставляю его без изменений.")
	}
	diff := report(prev.Files, now, *limit)
	code := 0
	if diff == "" {
		fmt.Fprintf(out, "изменений нет (%d исполняемых файлов под наблюдением) — молчу\n", len(now))
	} else {
		code = 1
		fmt.Fprintln(out, diff)
		if *notify && !*dry {
			cmd := exec.Command("dvk-send", "--text", fmt.Sprintf("%.3500s", "🧩 Скиллы и плагины изменились\n\n"+diff))
			cmd.Stderr = diag
			if err := cmd.Run(); err != nil {
				fmt.Fprintln(diag, "доставка НЕ подтверждена — состояние не фиксирую, находка придёт снова в следующий прогон")
				return 1, nil
			}
		}
	}
	if !*dry {
		if err := save(*path, now); err != nil {
			return 2, err
		}
	}
	return code, nil
}

func main() {
	code, err := run(os.Args[1:], os.Stdout, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(code)
}
