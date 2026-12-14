package main

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func setup(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path, log := filepath.Join(dir, "policy"), filepath.Join(dir, "audit")
	policy := fmt.Sprintf(`{"log":%q,"rules":[{"match":"tool|other","purpose":"test"}],"parameters":{"draft":"true|false","number":"[0-9]+","head":"[a-z]+"}}`, log)
	if err := os.WriteFile(path, []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	return path, log
}

func TestAudit(t *testing.T) {
	path, log := setup(t)
	if err := os.WriteFile(log, nil, 0644); err != nil {
		t.Fatal(err)
	}
	const input = `{"tool_name":"tool","tool_input":{"number":999999999999999999999,"draft":true,"head":"abc SECRET","text":"SECRET","bad!":"SECRET"}}`
	for _, event := range []string{input, `{"tool_name":"toolX","tool_input":{"draft":"trueSECRET","number":1.0}}`, `{}`} {
		if err := audit(path, strings.NewReader(event), time.Unix(0, 0)); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(log)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("mode %v %v", info, err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "SECRET") {
		t.Fatal("private value leaked")
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatal(len(lines))
	}
	var r record
	if err := json.Unmarshal([]byte(lines[0]), &r); err != nil {
		t.Fatal(err)
	}
	if !r.Known || r.Purpose != "test" || r.Time != "1970-01-01T00:00:00+00:00" || strings.Join(r.Other, ",") != "head,text" || string(r.Parameters["draft"]) != "true" || string(r.Parameters["number"]) != "999999999999999999999" {
		t.Fatal(lines[0])
	}
	if !strings.Contains(lines[1], `"known_tool":false`) || !strings.Contains(lines[1], `"parameters":{}`) || !strings.Contains(lines[2], `"other_parameter_names":[]`) {
		t.Fatal(lines)
	}
}

func TestRejectDestinations(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "fifo", "directory"} {
		t.Run(kind, func(t *testing.T) {
			path, log := setup(t)
			original := log + "-original"
			if err := os.WriteFile(original, []byte("unchanged"), 0644); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(original, log)
			case "hardlink":
				err = os.Link(original, log)
			case "fifo":
				err = syscall.Mkfifo(log, 0600)
			case "directory":
				err = os.Mkdir(log, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := audit(path, strings.NewReader("{}"), time.Time{}); err == nil {
				t.Fatal("accepted unsafe destination")
			}
			if data, err := os.ReadFile(original); err != nil || string(data) != "unchanged" {
				t.Fatal(err, string(data))
			}
		})
	}
}
