package main

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStreak(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KBDRILL_DIR", filepath.Join(home, "drill"))
	now := time.Date(2026, 12, 13, 18, 59, 0, 0, time.UTC)
	call := func(args ...string) string {
		t.Helper()
		var b bytes.Buffer
		if err := run(args, now, &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	if got := call(); !strings.Contains(got, strings.Repeat("▯", 14)) {
		t.Fatal(got)
	}
	if got := call("--ping"); !strings.Contains(got, "Отметок ещё не было") {
		t.Fatal(got)
	}
	call("done")
	path := filepath.Join(home, "claude-cowork/streak/streak.json")
	load := func() history {
		t.Helper()
		var h history
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	first := load().Entries[0]
	call("done", "SQL", "новая", "заметка")
	h := load()
	if len(h.Entries) != 1 || h.Entries[0].Logged != first.Logged || *h.Entries[0].Note != "новая заметка" || h.Entries[0].Theme != "SQL" {
		t.Fatal(h)
	}
	now = now.Add(time.Minute)
	if got := call("--oneline"); !strings.Contains(got, "серия 1") || !strings.Contains(got, "ещё не сделано") {
		t.Fatal(got)
	}
	call("done")
	if h := load(); h.Longest != 2 || h.Entries[1].Date != "2026-12-14" {
		t.Fatal(h)
	}
	if got := call("--ping"); !strings.Contains(got, "Сегодня сделано!") {
		t.Fatal(got)
	}
	now = now.AddDate(0, 0, 4)
	if got := call("--ping"); !strings.Contains(got, "Серии нет.") {
		t.Fatal(got)
	}
	if got := call("--self-test"); !strings.Contains(got, "12 из 12") {
		t.Fatal(got)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := call("--nudge"); got != "" {
		t.Fatal(got)
	}
	if run([]string{"done"}, now, &bytes.Buffer{}) == nil {
		t.Fatal("corrupt history overwritten")
	}
}
func TestPractice(t *testing.T) {
	d := t.TempDir()
	today := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct{ at, want string }{{"2026-12-11", "Незакрытый"}, {"2026-12-10", "истёк"}, {"2026-12-14", ""}} {
		if err := os.WriteFile(filepath.Join(d, "pending.json"), []byte(`{"at":"`+c.at+`","title":"`+strings.Repeat("ю", 49)+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := drill(d, today)
		if err != nil || !strings.Contains(got, c.want) || (c.want == "" && got != "") || (got != "" && !strings.Contains(got, "…")) {
			t.Fatal(got, err)
		}
	}
}

func TestPreserveExtendedHistory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "claude-cowork/streak")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "streak.json")
	if err := os.WriteFile(path, []byte(`{"entries":[{"date":"2026-01-02","custom":42}],"longest":7,"metadata":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"done", "Go"}, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatal(err)
	}
	row := obj["entries"].([]any)[0].(map[string]any)
	if len(obj) != 3 || obj["longest"] != float64(7) || obj["metadata"] != true || row["custom"] != float64(42) || row["theme"] != "Go" || len(row) != 3 {
		t.Fatal(string(data))
	}
}
