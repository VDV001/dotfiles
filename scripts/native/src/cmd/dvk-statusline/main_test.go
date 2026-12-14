package main

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServe(t *testing.T) {
	const messages = `{"method":"notifications/initialized"}
{"id":9007199254740993,"method":"ping"}
!
{"id":null,"method":"absent"}
{"id":"s","method":"resources/read","params":{"uri":"ui://daniil-statusline/footer","_meta":{"com.openai/codex-statusline-state":{"thread":{"model":{"display_name":"GPT 6\u0000"},"usage":{"total":{"total_input_tokens":2000000,"output_tokens":3000},"cost":{"total_cost_usd":0},"context":{"used_percentage":72}}},"account":{}}}}}`
	var s server
	var out bytes.Buffer
	if err := s.serve(strings.NewReader(messages), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatal(out.String())
	}
	for i, expected := range []string{"9007199254740993", "-32700", "-32601", "2.0m→3.0k"} {
		if !strings.Contains(lines[i], expected) {
			t.Fatal(lines[i])
		}
	}
	for _, expected := range []string{"GPT 6", "$0.00", "72% контекст", "5ч —", "7д —"} {
		if !strings.Contains(lines[3], expected) {
			t.Fatal(lines[3])
		}
	}
	if strings.Contains(lines[3], "u0000") {
		t.Fatal("control character")
	}
}

func TestGit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "git")
	script := `#!/bin/sh
case "$*" in
 "--no-optional-locks -C $3 rev-parse --abbrev-ref HEAD") echo HEAD ;;
 "--no-optional-locks -C $3 rev-parse --short HEAD") echo 123abc ;;
 "--no-optional-locks -C $3 diff --no-ext-diff --no-textconv --numstat HEAD --") printf '3\t4\tx\n-\t-\tb\n2\t1\ty\n' ;;
 *) exit 2 ;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	// Warm the generated script before exercising the production deadline.
	if err := exec.CommandContext(t.Context(), path, "--no-optional-locks", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Run(); err != nil {
		t.Fatal(err)
	}
	s := server{git: path, cache: make(map[string]gitStatus)}
	now := time.Now()
	info := s.status(dir, now)
	if info.branch != "123abc" || info.added != 5 || info.removed != 5 {
		t.Fatal(info)
	}
	s.git = filepath.Join(dir, "missing")
	if s.status(dir, now.Add(time.Second)) != info || s.status(dir, now.Add(3*time.Second)).branch != "" {
		t.Fatal("cache")
	}
}

func TestNumbers(t *testing.T) {
	var state session
	if err := json.Unmarshal([]byte(`{"thread":{"model":{"display_name":"GPT 6.2 Sol"},"usage":{"total":{"total_input_tokens":1000000,"cache_read_input_tokens":500000,"cache_write_input_tokens":200000,"output_tokens":100000}}}}`), &state); err != nil {
		t.Fatal(err)
	}
	if got := cost(state); got != "API ≈$2.15" {
		t.Fatal(got)
	}
	now := time.Unix(3720, 0)
	if got := duration("00000000-0000-7000-8000-000000000000", now); got != "1ч02м" {
		t.Fatal(got)
	}
	for reset, want := range map[string]string{"0": "", "null": "", "10": " · ждём данные", "3750": " · сброс через <1м", "3780": " · сброс через 1м", "7320": " · сброс через 1ч 00м", "90120": " · сброс через 1д 0ч"} {
		if got := countdown(jsontext.Value(reset), now); got != want {
			t.Fatal(reset, got)
		}
	}
}

func TestOptionalTotals(t *testing.T) {
	for _, total := range []string{"null", "{}", "{  }", `{"total_input_tokens":1000000,"other_input_tokens":null,"additional_metadata":{}}`, `{"total_input_tokens":1000000,"other_input_tokens":0}`} {
		var state session
		if err := json.Unmarshal([]byte(`{"thread":{"model":{"id":"gpt-6.2-sol"},"usage":{"total":`+total+`}}}`), &state); err != nil {
			t.Fatal(err)
		}
		want := ""
		if strings.Contains(total, "total_input_tokens") {
			want = "API ≈$2.00"
		}
		if strings.Contains(total, `"other_input_tokens":0`) {
			want = "API ≈$0.00"
		}
		if got := cost(state); got != want {
			t.Fatalf("%s: got %q want %q", total, got, want)
		}
	}
}
