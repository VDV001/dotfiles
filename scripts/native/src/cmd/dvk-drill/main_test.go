package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0700); err != nil {
		t.Fatal(err)
	}
}
func TestCommands(t *testing.T) {
	for _, mode := range []string{"text", "voice", "metal", "failed", "unclear"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "metal" {
				t.Setenv("METAL_FAIL", "yes")
				mode = "voice"
			}
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("PATH", home)
			var out bytes.Buffer
			d := newDrill(home, strings.NewReader("Один два три четыре"), &out)
			put(t, d.catalog, `{"entries":[{"id":7,"title":"test","description":"`+strings.Repeat("Один два три четыре ", 12)+`"}]}`)
			if err := d.run(nil); err != nil || !strings.Contains(out.String(), "#7") {
				t.Fatal(err, out.String())
			}
			args := []string{"save", "-"}
			if mode == "voice" || mode == "failed" {
				src := filepath.Join(home, "sample.ogg")
				put(t, src, "audio-original")
				put(t, filepath.Join(home, "ffmpeg"), `#!/bin/sh
for dest in "$@";do :;done
printf 'converted' > "$dest"
`)
				put(t, filepath.Join(home, "whisper-cli"), `#!/bin/sh
if [ "$METAL_FAIL" = yes ]; then
 [ "$1" = -ng ] || { echo "failed to allocate Metal buffer" >&2; exit 1; }
 shift
fi
[ "$2" = "$HOME/models/whisper/ggml-small.bin" ] && [ "$4" = ru ] && [ "$5" = -nt ] && [ "$6" = -f ] && [ -s "$7" ] || exit 3
[ "$FAIL" = yes ] && exit 1
echo Один два три четыре
`)
				if mode == "failed" {
					t.Setenv("FAIL", "yes")
				}
				args[1] = src
			}
			if mode == "unclear" {
				d.in = strings.NewReader("")
				args = append(args, "--unclear")
			}
			err := d.run(args)
			if mode == "failed" || mode == "voice" {
				paths, _ := filepath.Glob(filepath.Join(d.dir, "audio", "*.ogg"))
				if len(paths) != 1 {
					t.Fatal(paths)
				}
				data, readErr := os.ReadFile(paths[0])
				if readErr != nil || string(data) != "audio-original" {
					t.Fatal(readErr, string(data))
				}
			}
			if mode == "failed" {
				if err == nil {
					t.Fatal("failure ignored")
				}
				if _, err := os.Stat(d.pendingPath); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(d.log); !os.IsNotExist(err) {
					t.Fatal("unexpected log")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			rows, err := d.history()
			if err != nil || len(rows) != 1 || rows[0].ID != 7 {
				t.Fatal(rows, err)
			}
			r := rows[0]
			if r.Unclear != (mode == "unclear") || r.Audio != "" != (mode == "voice") {
				t.Fatal(r)
			}
			if !r.Unclear && (r.Words != 4 || r.Borrowed == nil || *r.Borrowed != 1) {
				t.Fatal(r)
			}
			if err := d.run([]string{"stats"}); err != nil || !strings.Contains(out.String(), "прогонов: 1") {
				t.Fatal(err, out.String())
			}
			if err := d.run(args); err == nil {
				t.Fatal("duplicate save")
			}
		})
	}
}
func TestRepeat(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, zone)
	list := []entry{{ID: 1, Description: strings.Repeat("я", 180)}, {ID: 2, Description: strings.Repeat("а", 180)}}
	for _, n := range []int{20, 21, 35, 36} {
		e, repeat, err := choose(list, []record{{pending: pending{ID: 1, At: now.AddDate(0, 0, -n).Format(time.RFC3339)}}}, now, func() float64 { return 0 })
		if err != nil || repeat != (n == 21 || n == 35) || (e.ID == 1) != repeat {
			t.Fatal(e, repeat, err)
		}
	}
}
