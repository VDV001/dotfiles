package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "dvk-watch" {
		main()
		return
	}
	os.Exit(m.Run())
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func check(t *testing.T, expected int, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	code, err := run(args, strings.NewReader(""), &out, io.Discard)
	if err != nil || code != expected {
		t.Fatalf("%v: %d %v: %s", args, code, err, out.String())
	}
	return out.String()
}

func TestState(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("WATCH_DRY", "0")
	before := "legacy\nrecent\t2026-01-01\t2026-01-10\nold\t2026-01-01\t2026-01-01\ngone\n"
	put(t, "seen", before)
	plan := func(day string, dry bool) string {
		var out bytes.Buffer
		err := state("seen", day, false, dry, strings.NewReader("recent\nold\nlegacy\nnew\n"), &out)
		if err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	want := "NEW\tnew\nSTALE\tlegacy\tunknown\nSTALE\told\t14\n"
	if got := plan("2026-01-15", true); got != want {
		t.Fatal(got)
	}
	if _, err := os.Stat("seen.pending"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for range 2 {
		if got := plan("2026-01-15", false); got != want || read(t, "seen") != before {
			t.Fatal(got)
		}
	}
	check(t, 0, "state", "--state", "seen", "--commit")
	if got := read(t, "seen"); strings.Contains(got, "gone") || !strings.HasPrefix(got, "legacy\tunknown\t2026-01-15\n") {
		t.Fatal(got)
	}
	if got := plan("2026-01-16", true); got != "" {
		t.Fatal(got)
	}
	if got := plan("2026-01-29", true); !strings.Contains(got, "STALE\told\t28\n") {
		t.Fatal(got)
	}
	check(t, 1, "state", "--state", "seen", "--commit")
	if err := state("seen", "", true, false, nil, io.Discard); err == nil {
		t.Fatal("commit without pending")
	}
}

func fixtures(t *testing.T) {
	t.Helper()
	put(t, catalogPath, `{"entries":[{"url":"https://example.org/123456/"},{"file":"creations/cheatsheets/test/a.html","version":"1.2.3"}]}`)
	put(t, "digest/out/cards_2020-01-01.json", `{"cards":[{"text":"old"},{"habr_id":123456},{"habr_id":1234567}]}`)
	put(t, "digest/out/cards_2999-01-01.json", `[{"habr_id":"12345678"}]`)
	for i := range 15 {
		stats := `{}`
		if i < 4 {
			stats = `{"stats":{"errors":["hub: first","hub: twice","short: one"]}}`
		}
		if i == 3 {
			stats = `{"stats":{"errors":["hub: last"]}}`
		}
		put(t, fmt.Sprintf("digest/out/candidates_%02d.json", i), stats)
	}
	for i := range 8 {
		body := "СБОЙНЫЙ FAILURE ошибок нет"
		if i == 1 {
			body = "СБОЙ: сеть"
		}
		if i == 5 {
			body = "итог СО СБОЯМИ"
		}
		put(t, fmt.Sprintf("digest/out/logs/run_2020-01-%02d.log", i+1), body)
	}
	put(t, "knowledge-base/creations/cheatsheets/test/a.html", `<div class="card"></div><footer>шпаргалка 1.0.0 · 2 карточек (1 с отметкой) 2020-01-01</footer>`)
	put(t, "docs/test.js", `let pattern = /слово\w+/i;`)
}
func TestChecks(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtures(t)
	if got := check(t, 0, "hubs"); got != "hub|3/14\n" {
		t.Fatal(got)
	}
	if got := check(t, 0, "logs"); got != "LOGFAIL|digest-run|2/8 прогонов за окно · последний 2020-01-06\n" {
		t.Fatal(got)
	}
	if got := check(t, 0, "logs", "--window", "7"); got != "" {
		t.Fatal(got)
	}
	if got := check(t, 0, "cards", "--today", "2025-01-01"); got != "CARDS:2020-01-01|дайджест 2020-01-01: карточек 2, не заведено в каталог 1 — #1234567\n" {
		t.Fatal(got)
	}
	put(t, catalogPath, `{"items":[{"file":"files/123456/"},{"file":"files/1234567/"}]}`)
	if got := check(t, 0, "cards", "--today", "2025-01-01"); !strings.HasPrefix(got, "чисто:") {
		t.Fatal(got)
	}
	if got := check(t, 0, "cards", "--today", "2019-01-01"); !strings.HasPrefix(got, "НЕЧЕГО ПРОВЕРЯТЬ") {
		t.Fatal(got)
	}
}
func TestFooterFix(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtures(t)
	if got := check(t, 1, "footer", "--check"); !strings.Contains(got, "расхождений: 3") {
		t.Fatal(got)
	}
	if _, err := footer(catalogPath, true, "2026-12-14", io.Discard); err != nil {
		t.Fatal(err)
	}
	check(t, 0, "footer", "--check")
	if got := check(t, 0, "footer", "--fix"); got != "переписано: нечего\n" {
		t.Fatal(got)
	}
	if !strings.Contains(read(t, "knowledge-base/creations/cheatsheets/test/a.html"), "1.2.3 · 1 карточек (0 с отметкой) 2026-12-14") {
		t.Fatal("footer")
	}
}

func TestGuard(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, "docs/test.js", `const user=/user\w+/i;`)
	put(t, "docs/architecture-map/index.html", `/тест\b/`)
	put(t, "digest/out/test.html", `/тест\b/`)
	put(t, "docs/good.py", `# re.A пример
s="re.ASCII"
pattern="[а-я]"`)
	if got := check(t, 0, "regex"); !strings.Contains(got, "классов кириллицы без «ё»: 1") {
		t.Fatal(got)
	}
	put(t, "docs/bad.py", `re.search("тест", s, re.ASCII)`)
	put(t, "docs/bad.js", `let a=/тест\w+/i, b=/проба\b/;`)
	got := check(t, 1, "regex")
	if strings.Count(got, "JS-ЛОВУШКА") != 2 || strings.Count(got, "ASCII-РЕЖИМ") != 1 {
		t.Fatal(got)
	}
}

func TestAuditScript(t *testing.T) {
	script, err := filepath.Abs("../../../scripts/audit_watch.sh")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	root := filepath.Join(home, "claude-cowork")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	fixtures(t)
	for name, body := range map[string]string{
		"kbengine": `case "$1" in
 audit) echo '[categories] id=1 reasons=[test] title="test"' ;;
 runs) echo '  [test] падает 2 раза'; exit 1 ;;
 *) exit 9 ;;
esac`,
		"dvk-send": `[ "$#" = 2 ] && [ "$1" = --text ] || exit 9
echo called >> "$HOME/calls"
exit "$DELIVERY_CODE"`,
	} {
		path := filepath.Join(bin, name)
		put(t, path, "#!/bin/bash\n"+body+"\n")
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(bin, "dvk-watch")); err != nil {
		t.Fatal(err)
	}
	launch := func(dry, delivery string, want int) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/bin/bash", script)
		cmd.Env = []string{"HOME=" + home, "DVK_BIN=" + bin, "PATH=/usr/bin:/bin", "GORACE=atexit_sleep_ms=0", "DELIVERY_CODE=" + delivery, "WATCH_DRY=" + dry, "LANG=en_US.UTF-8"}
		data, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("shell: %v %s", err, data)
		}
		return string(data)
	}
	states := func(n int) {
		t.Helper()
		files, err := filepath.Glob("digest/out/.*_seen.txt*")
		if err != nil || len(files) != n {
			t.Fatalf("state %v %v", files, err)
		}
	}
	if got := launch("1", "0", 0); strings.Count(got, "сообщение НЕ отправлено") != 7 {
		t.Fatal(got)
	}
	states(0)
	if _, err := os.Stat(filepath.Join(home, "calls")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("dry sent")
	}
	launch("0", "1", 1)
	states(7)
	files, _ := filepath.Glob("digest/out/.*_seen.txt")
	if len(files) != 0 {
		t.Fatal("delivery failure committed", files)
	}
	launch("0", "0", 0)
	states(7)
	files, _ = filepath.Glob("digest/out/.*_seen.txt")
	if len(files) != 7 {
		t.Fatal(files)
	}
	launch("0", "0", 0)
	if got := read(t, filepath.Join(home, "calls")); strings.Count(got, "called") != 14 {
		t.Fatal(got)
	}
}
