package main

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
}
func get(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
func missing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected file: %s (%v)", path, err)
	}
}
func link(t *testing.T, dest, path string) {
	t.Helper()
	if err := os.Symlink(dest, path); err != nil {
		t.Fatal(err)
	}
}

func TestCodexSnapshot(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(home)
	for _, path := range []string{".claude/skills/a/run.SH", ".claude/plugins/cache/b/run.ts", ".claude/hooks/check", ".codex/hooks.json", ".codex/AGENTS.md", ".codex/hooks/test.sh", ".codex/plugins/cache/a/plugin.json", ".agents/skills/a/start.rb", "dotfiles/modules/codex-telegram/start.py", "dotfiles/modules/codex-hooks/notify.js", ".codex/skills/a/SKILL.md", ".codex/skills/a/__pycache__/ignore.py", "store/demo/SKILL.md", "store/demo/check.mjs", "elsewhere/check.sh"} {
		put(t, path, "abc")
	}
	link(t, filepath.Join(home, "store/demo"), ".codex/skills/managed")
	link(t, filepath.Join(home, "elsewhere"), ".codex/skills/unmanaged")
	link(t, "not-found", ".codex/skills/broken")
	link(t, "a", ".codex/skills/alias")
	got, err := snapshot(home, filepath.Join(home, "store"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".claude/skills/a/run.SH", ".claude/plugins/cache/b/run.ts", ".claude/hooks/check", ".codex/hooks.json", ".codex/AGENTS.md", ".codex/hooks/test.sh", ".codex/plugins/cache/a/plugin.json", ".agents/skills/a/start.rb", "dotfiles/modules/codex-telegram/start.py", "dotfiles/modules/codex-hooks/notify.js", ".codex/skills/managed/SKILL.md", ".codex/skills/managed/check.mjs"} {
		if got["~/"+path] != "ba7816bf8f01cfea" {
			t.Errorf("%s: %v", path, got)
		}
	}
	if got["~/.codex/skills/broken"] != "БИТЫЙ-СИМЛИНК" || got["ЕДИНИЦА ~/.codex/skills/a"] != "установлена" {
		t.Fatal(got)
	}
	for _, p := range []string{"~/.codex/skills/a/SKILL.md", "~/.codex/skills/alias/SKILL.md", "~/.codex/skills/unmanaged/check.sh", "~/.codex/skills/a/__pycache__/ignore.py"} {
		if _, ok := got[p]; ok {
			t.Errorf("extra %s", p)
		}
	}
}

func TestWatch(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	put(t, "bin/dvk-send", `#!/bin/sh
[ "$#" -eq 2 ] && [ "$1" = --text ] || exit 3
printf '%s' "$2" > "$HOME/sent"
exit "$DELIVERY"
`)
	t.Setenv("DELIVERY", "1")
	put(t, ".codex/skills/demo/hello.sh", "abc")
	statePath := "claude-cowork/digest/out/.skill_guard_state.json"
	invoke := func(expected int, extra ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		code, err := run(append([]string{"--watch", "--notify"}, extra...), &out, &diag)
		if code != expected || (expected == 2) != (err != nil) {
			t.Fatalf("%d %v %s %s", code, err, out.String(), diag.String())
		}
		return out.String() + diag.String()
	}
	invoke(0, "--dry-run")
	missing(t, statePath)
	invoke(0)
	baseline := get(t, statePath)
	var s state
	if json.Unmarshal([]byte(baseline), &s) != nil || len(s.Files) != 2 || !strings.HasSuffix(s.Taken, "+00:00") {
		t.Fatal(baseline)
	}
	put(t, ".codex/skills/demo/hello.sh", "def")
	put(t, ".codex/skills/textonly/SKILL.md", "new")
	put(t, ".codex/hooks.json", "{}")
	got := invoke(1, "--dry-run")
	if !strings.Contains(got, "ХУК ~/.codex/hooks.json") || !strings.Contains(got, "ЕДИНИЦА ~/.codex/skills/textonly") || !strings.Contains(got, "ИЗМЕНИЛОСЬ: 1") {
		t.Fatal(got)
	}
	missing(t, "sent")
	if got := invoke(1); !strings.Contains(got, "доставка НЕ подтверждена") || get(t, statePath) != baseline {
		t.Fatal(got)
	}
	if get(t, "sent") != "🧩 Скиллы и плагины изменились\n\n"+strings.TrimSuffix(got, "\n") {
		t.Fatal(get(t, "sent"))
	}
	t.Setenv("DELIVERY", "0")
	invoke(1)
	if get(t, statePath) == baseline {
		t.Fatal("delivery not committed")
	}
	put(t, ".codex/skills/textonly/SKILL.md", "changed")
	if got := invoke(0); !strings.Contains(got, "изменений нет") {
		t.Fatal(got)
	}
	put(t, statePath, "{")
	invoke(2)
	if get(t, statePath) != "{" {
		t.Fatal("corrupt state overwritten")
	}
}

func TestCompatAndLimits(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	put(t, "previous", `{"taken_at":"2026-12-01T12:00:00.000001+00:00","files":{"was.sh":"abc"}}`)
	for _, p := range []string{"first/demo/SKILL.md", "second/abc.py", "second/vendor/hooks/example.js", "third/hooks/test.sh", ".codex/AGENTS.md"} {
		put(t, p, "x")
	}
	var out bytes.Buffer
	code, err := run([]string{"--watch", "--root", "first", "--root", "second", "--hooks", "third", "--state", "previous", "--limit", "0", "--dry-run"}, &out, &out)
	if code != 1 || err != nil {
		t.Fatal(code, err)
	}
	want := "ПОЯВИЛОСЬ: 5\n  + ЕДИНИЦА first/demo\n  + ЕДИНИЦА second/vendor\n  + ХУК third/hooks/test.sh\n  … ещё 2 не показано\nисчезло: 1\n  … ещё 1 не показано\n"
	if got := out.String(); got != want {
		t.Fatalf("%q", got)
	}
}
