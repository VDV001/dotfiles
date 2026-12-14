package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfflineCheck(t *testing.T) {
	dir := t.TempDir()
	state, home := filepath.Join(dir, "state"), filepath.Join(dir, "unused-home")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TELEGRAM_STATE_DIR", state)
	t.Setenv("CODEX_HOME", home)
	for name, data := range map[string]string{
		"access.json":   `{"dmPolicy":"allowlist","allowFrom":[12345,"12345"]}`,
		".env":          "OTHER=x\nTELEGRAM_BOT_TOKEN = '0:synthetic-check-fixture'\n",
		"transcribe.sh": "#!/bin/sh\nexit 99\n",
	} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	codex := filepath.Join(dir, "not-for-execution")
	if err := os.WriteFile(codex, []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if code := mainStatus([]string{"--shared-daemon", "--check", "--cwd", filepath.Join(dir, "missing-cwd"), "--resume", "synthetic-thread", "--codex", codex}); code != 0 {
		t.Fatalf("--check exit %d", code)
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("--check touched Codex home: %v", err)
	}
	if owner, err := readOwner(state); owner != testOwner || err != nil {
		t.Fatalf("owner: %d %v", owner, err)
	}
	if err := os.WriteFile(filepath.Join(state, "access.json"), []byte(`{"dmPolicy":"allowlist","allowFrom":[12345,"456"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ensureOwner(state, testOwner); err == nil {
		t.Fatal("changed allowlist was accepted")
	}
}

func TestArgsAndTerminal(t *testing.T) {
	var out bytes.Buffer
	got, err := parseArgs([]string{"--shared-daemon", "--resume=foo", "--cwd", "/tmp/work", "--codex", "fixture"}, &out)
	if err != nil || !got.shared || got.resume != "foo" || got.directory != "/tmp/work" || got.codex != "fixture" {
		t.Fatalf("parsed arguments: %+v %v", got, err)
	}
	if _, err := parseArgs([]string{"--help"}, &out); !errors.Is(err, flag.ErrHelp) || !strings.Contains(out.String(), "--check") {
		t.Fatal("missing help")
	}
	if cleanText("x\x1b[31m\tстрока\n\u0085") != "x[31m\tстрока\n" {
		t.Fatal("terminal control filtering failed")
	}
}
