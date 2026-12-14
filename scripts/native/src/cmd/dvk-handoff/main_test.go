package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sample = "## Что сделано / done\nГотово\n## НЕ сработало\nОшибка\n## Следующий шаг\nТест\n## Дальше\nДругой текст"

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestStart(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".git"), "")
	put(t, filepath.Join(root, ".claude/handoffs/2026-01-03_incomplete.md"), "## Сделано\nПусто")
	put(t, filepath.Join(root, "outputs/2026-01-01_тема_7_handoff.md"), sample)
	put(t, filepath.Join(root, "outputs/2026-01-02_другое.md"), sample)
	put(t, filepath.Join(root, "memory/chronicles.md"), "2026-01-01 тема\n2026-01-02 ТЕМА\n2026-01-03 тема2\n2026-01-04 7\n")
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil || projectRoot(filepath.Join(root, "memory")) != resolved {
		t.Fatal("root")
	}
	got := sessionStart(root, filepath.Join(root, ".claude/handoffs"))
	if got.Output == nil || !strings.Contains(got.Output.Text, "Следующий шаг\nТест\n\nНЕ сработало\nОшибка\n\n") || !strings.HasSuffix(got.Output.Text, "2026-01-02 ТЕМА\n2026-01-04 7") {
		t.Fatal(got.Output)
	}
	if excerpt("Раз два три", 7) != "Раз…" {
		t.Fatal("excerpt")
	}
}

func TestStop(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".claude/handoffs")
	put(t, filepath.Join(dir, "TEMPLATE.md"), "")
	e := event{Transcript: filepath.Join(root, "transcript")}
	put(t, e.Transcript, "")
	info, err := os.Stat(e.Transcript)
	if err != nil {
		t.Fatal(err)
	}
	now := started(info).Add(15 * time.Minute)
	if stop(e, root, dir, now.Add(-time.Second)).Message != "" || stop(e, root, dir, now).Message == "" {
		t.Fatal("threshold")
	}
	e.Active = true
	if stop(e, root, dir, now).Message != "" {
		t.Fatal("recursive stop")
	}
	e.Active = false
	put(t, filepath.Join(root, "outputs", now.Format(time.DateOnly)+"_test_handoff.md"), sample)
	if stop(e, root, dir, now).Message != "" {
		t.Fatal("handoff ignored")
	}
}

func TestStartKeepsReadableContext(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".claude/handoffs")
	put(t, filepath.Join(dir, "2026-01-01_valid.md"), sample)
	put(t, filepath.Join(dir, "2026-01-02_broken.md"), "\xff")
	put(t, filepath.Join(root, "memory/chronicles.md"), "\xff")
	put(t, filepath.Join(root, "memory/MEMORY.md"), "index")
	got := sessionStart(root, dir)
	if got.Output == nil || !strings.Contains(got.Output.Text, "Следующий шаг\nТест") || !strings.Contains(got.Output.Text, "MEMORY.md") {
		t.Fatal(got.Output)
	}
}
