package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const link = `{"url":" HTTPS://Example.org/A/ "}`
const catalog = `{"entries":[{"url":"HTTPS://Example.org/A/"}]}`

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T) (importer, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var out, diag bytes.Buffer
	im := newImporter(t.TempDir(), &out, &diag)
	for _, path := range []string{im.inbox, im.processed, filepath.Dir(im.catalog)} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, im.catalog, catalog)
	im.run = func(d time.Duration, remote bool, program string, args ...string) ([]byte, []byte, error) {
		if remote || d != 180*time.Second || program != im.engine || len(args) != 5 || !slices.Equal(args[:4], []string{"inbox", "--catalog", im.catalog, "--inbox"}) || args[4] == im.inbox {
			t.Fatalf("unexpected command %q %v", program, args)
		}
		return []byte("  OK\n"), nil, nil
	}
	return im, &out, &diag
}

func TestFetch(t *testing.T) {
	for _, mode := range []string{"api", "git", "timeout", "invalid", "empty"} {
		t.Run(mode, func(t *testing.T) {
			im, out, diag := fixture(t)
			write(t, filepath.Join(im.inbox, "local.json"), link)
			engine := im.run
			var commands []string
			im.run = func(d time.Duration, remote bool, program string, args ...string) ([]byte, []byte, error) {
				if !remote {
					return engine(d, remote, program, args...)
				}
				if d != time.Minute {
					t.Fatal(d)
				}
				commands = append(commands, program)
				switch program {
				case "gh":
					if !slices.Equal(args, []string{"api", "--hostname", "github.com", "-H", "Accept: application/vnd.github.raw+json", "repos/VDV001/freelance-hub/contents/" + source + "?ref=main"}) {
						t.Fatal(args)
					}
					switch mode {
					case "invalid":
						return []byte(`{"url":"ftp://example.org"}`), nil, nil
					case "empty":
						return []byte("[]"), nil, nil
					case "api":
						return []byte(link), nil, nil
					default:
						return nil, nil, os.ErrNotExist
					}
				case "git":
					if mode == "timeout" {
						return nil, nil, context.DeadlineExceeded
					}
					if args[0] != "-C" || args[1] != filepath.Join(im.home, "git/freelance-hub") {
						t.Fatal(args)
					}
					if slices.Equal(args[2:], []string{"fetch", "--no-tags", "origin", "refs/heads/main"}) {
						return nil, nil, nil
					}
					if slices.Equal(args[2:], []string{"show", "FETCH_HEAD:" + source}) {
						return []byte(link), nil, nil
					}
				}
				t.Fatalf("unexpected command %q %v", program, args)
				return nil, nil, nil
			}
			status, err := im.importQueue(true)
			failed := mode == "timeout" || mode == "invalid"
			if err != nil || (status == 1) != failed || !strings.HasSuffix(out.String(), "OK\n") || !exists(filepath.Join(im.processed, "local.json")) {
				t.Fatal(status, err, out.String(), diag.String())
			}
			if failed != strings.Contains(diag.String(), "СБОЙ:") {
				t.Fatal(diag.String())
			}
			if mode == "git" && strings.Join(commands, " ") != "gh git git" {
				t.Fatal(commands)
			}
			if mode == "git" || mode == "api" {
				name := fmt.Sprintf("habr_%x.json", sha256.Sum256([]byte(link)))
				data, err := os.ReadFile(filepath.Join(im.processed, name))
				if err != nil || string(data) != link {
					t.Fatal(err)
				}
				if status, err = im.importQueue(true); status != 0 || err != nil || !strings.Contains(out.String(), "Эта версия входящих уже получена.\nЛокальная очередь пуста.") {
					t.Fatal(status, err, out.String())
				}
			}
		})
	}
}
func TestLeaveQueueOnFailure(t *testing.T) {
	for _, mode := range []string{"invalid", "missing", "skip", "changed", "collision", "engine", "locked"} {
		t.Run(mode, func(t *testing.T) {
			im, _, _ := fixture(t)
			path := filepath.Join(im.inbox, "x.json")
			write(t, path, link)
			if mode == "invalid" {
				write(t, path, `[{"url":"https://example.org"},{"url":"file:///tmp"}]`)
			}
			if mode == "missing" {
				write(t, im.catalog, `{"entries":[]}`)
			}
			if mode == "collision" {
				write(t, filepath.Join(im.processed, "x.json"), "old")
				write(t, filepath.Join(im.processed, fmt.Sprintf("%x_x.json", sha256.Sum256([]byte(link)))), "old")
			}
			im.run = func(_ time.Duration, _ bool, _ string, _ ...string) ([]byte, []byte, error) {
				switch mode {
				case "invalid":
					t.Fatal("invalid input passed to engine")
				case "changed":
					write(t, path, "[]")
				case "skip":
					return nil, []byte("inbox: skipping file"), nil
				case "engine":
					return nil, nil, context.DeadlineExceeded
				case "locked":
					if status, err := im.importQueue(false); status != 1 || reason(err) != "BlockingIOError" {
						t.Fatal(status, err)
					}
					return nil, nil, errors.New("test")
				}
				return nil, nil, nil
			}
			if status, err := im.importQueue(false); status != 1 || err == nil || !exists(path) {
				t.Fatal(status, err)
			}
		})
	}
}
func TestArchiveCollision(t *testing.T) {
	im, _, _ := fixture(t)
	old := filepath.Join(im.processed, "a.json")
	write(t, old, "old")
	write(t, filepath.Join(im.inbox, "a.json"), link)
	status, err := im.importQueue(false)
	data, readErr := os.ReadFile(old)
	if status != 0 || err != nil || readErr != nil || string(data) != "old" || !exists(filepath.Join(im.processed, fmt.Sprintf("%x_a.json", sha256.Sum256([]byte(link))))) {
		t.Fatal(status, err, readErr)
	}
}

func TestArchiveRequiresExactCatalogURL(t *testing.T) {
	for _, suffix := range []string{"A?ref=ABC", "a?ref=abc", "A?ref=abc/"} {
		t.Run(suffix, func(t *testing.T) {
			im, _, _ := fixture(t)
			write(t, im.catalog, `{"entries":[{"url":"https://example.org/A?ref=abc"}]}`)
			path := filepath.Join(im.inbox, "pending.json")
			write(t, path, `{"url":"https://example.org/`+suffix+`"}`)
			status, err := im.importQueue(false)
			if status == 0 || err == nil || !exists(path) {
				t.Fatal("archived a different URL")
			}
		})
	}
}

func TestBadFileDoesNotBlockOtherImports(t *testing.T) {
	im, _, _ := fixture(t)
	write(t, filepath.Join(im.inbox, "bad.json"), `{"url":"https://user@example.org/"}`)
	write(t, filepath.Join(im.inbox, "valid.json"), link)
	im.run = func(_ time.Duration, _ bool, _ string, args ...string) ([]byte, []byte, error) {
		entries, err := os.ReadDir(args[len(args)-1])
		if err != nil || len(entries) != 1 || entries[0].Name() != "valid.json" {
			t.Fatal("expected only the validated file", entries, err)
		}
		return nil, nil, nil
	}
	status, err := im.importQueue(false)
	if status != 1 || err == nil || !exists(filepath.Join(im.inbox, "bad.json")) || !exists(filepath.Join(im.processed, "valid.json")) {
		t.Fatal("incorrect partial import", status, err)
	}
}
