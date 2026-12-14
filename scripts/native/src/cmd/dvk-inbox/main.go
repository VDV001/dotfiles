// Command dvk-inbox validates and imports local links, optionally fetching the remote queue first.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const source = "data/kb-inbox/inbox.json"

type failure string

func (f failure) Error() string { return string(f) }

const (
	badData failure = "ValueError"
	badJSON failure = "JSONDecodeError"
)

func reason(err error) string {
	if f, ok := errors.AsType[failure](err); ok {
		return string(f)
	}
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return "CalledProcessError"
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "TimeoutExpired"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, exec.ErrNotFound):
		return "FileNotFoundError"
	case errors.Is(err, os.ErrPermission):
		return "PermissionError"
	case errors.Is(err, os.ErrExist):
		return "FileExistsError"
	case errors.Is(err, syscall.EWOULDBLOCK):
		return "BlockingIOError"
	case errors.Is(err, syscall.EISDIR):
		return "IsADirectoryError"
	case errors.Is(err, syscall.ENOTDIR):
		return "NotADirectoryError"
	}
	return "OSError"
}

type runner func(time.Duration, bool, string, ...string) ([]byte, []byte, error)

func execute(timeout time.Duration, remote bool, program string, args ...string) ([]byte, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	if remote {
		cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GIT_TERMINAL_PROMPT=0")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	stdout, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	return stdout, stderr.Bytes(), err
}

type importer struct {
	home, inbox, processed, catalog, engine string
	run                                     runner
	out, diagnostics                        io.Writer
}

func newImporter(home string, out, diagnostics io.Writer) importer {
	root := filepath.Join(home, "claude-cowork", "knowledge-base")
	return importer{home: home, inbox: filepath.Join(root, "_inbox"), processed: filepath.Join(root, "_processed"), catalog: filepath.Join(root, "_data", "catalog.json"), engine: filepath.Join(home, "Applications/kb.app/Contents/MacOS/kbengine"), run: execute, out: out, diagnostics: diagnostics}
}

func (im importer) fetch() ([]byte, error) {
	raw, _, err := im.run(time.Minute, true, "gh", "api", "--hostname", "github.com", "-H", "Accept: application/vnd.github.raw+json", "repos/VDV001/freelance-hub/contents/"+source+"?ref=main")
	if err == nil {
		return raw, nil
	}
	fmt.Fprintln(im.diagnostics, "GitHub API недоступен, проверяю источник через Git.")
	repo := filepath.Join(im.home, "git", "freelance-hub")
	if _, _, err = im.run(time.Minute, true, "git", "-C", repo, "fetch", "--no-tags", "origin", "refs/heads/main"); err != nil {
		return nil, err
	}
	raw, _, err = im.run(time.Minute, true, "git", "-C", repo, "show", "FETCH_HEAD:"+source)
	return raw, err
}

type article struct {
	URL string `json:"url"`
}

func articles(raw []byte) ([]article, error) {
	if !jsontext.Value(raw).IsValid() {
		return nil, badJSON
	}
	var rows []article
	switch jsontext.Value(raw).Kind() {
	case '[':
		if json.Unmarshal(raw, &rows) != nil {
			return nil, badData
		}
	case '{':
		var row article
		if json.Unmarshal(raw, &row) != nil {
			return nil, badData
		}
		rows = []article{row}
	default:
		return nil, badData
	}
	for _, row := range rows {
		u, err := url.Parse(strings.TrimSpace(row.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return nil, badData
		}
	}
	return rows, nil
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func (im importer) stage(raw []byte) error {
	rows, err := articles(raw)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		fmt.Fprintln(im.out, "Очередь GitHub получена, новых ссылок в файле нет.")
		return nil
	}
	name := fmt.Sprintf("habr_%x.json", sha256.Sum256(raw))
	dest := filepath.Join(im.inbox, name)
	if exists(dest) || exists(filepath.Join(im.processed, name)) {
		fmt.Fprintln(im.out, "Эта версия входящих уже получена.")
		return nil
	}
	tmp, err := os.CreateTemp(im.inbox, "*.part")
	if err != nil {
		return err
	}
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), dest)
}

type batch struct {
	name   string
	digest [sha256.Size]byte
	rows   []article
}

func (im importer) catalogURLs() (map[string]bool, error) {
	data, err := os.ReadFile(im.catalog)
	if err != nil {
		return nil, err
	}
	if !jsontext.Value(data).IsValid() {
		return nil, badJSON
	}
	var catalog struct {
		Entries *[]article `json:"entries"`
	}
	if json.Unmarshal(data, &catalog) != nil {
		return nil, badData
	}
	if catalog.Entries == nil {
		return nil, failure("KeyError")
	}
	urls := make(map[string]bool)
	for _, entry := range *catalog.Entries {
		urls[strings.TrimSpace(entry.URL)] = true
	}
	return urls, nil
}

func (im importer) archive(b batch, urls map[string]bool) error {
	for _, row := range b.rows {
		if !urls[strings.TrimSpace(row.URL)] {
			return badData
		}
	}
	path := filepath.Join(im.inbox, b.name)
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if sha256.Sum256(current) != b.digest {
		return badData
	}
	dest := filepath.Join(im.processed, b.name)
	if exists(dest) {
		dest = filepath.Join(im.processed, fmt.Sprintf("%x_%s", b.digest, b.name))
	}
	if exists(dest) {
		return badData
	}
	return os.Rename(path, dest)
}

func (im importer) process() error {
	paths, err := os.ReadDir(im.inbox)
	if err != nil {
		return err
	}
	var failures []error
	found := false
	for _, entry := range paths {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		found = true
		if err := im.processFile(entry.Name()); err != nil {
			failures = append(failures, err)
		}
	}
	if !found {
		fmt.Fprintln(im.out, "Локальная очередь пуста.")
	}
	return errors.Join(failures...)
}

// Isolate each immutable snapshot: kbengine may skip a file or a row with exit 0.
func (im importer) processFile(name string) error {
	raw, err := os.ReadFile(filepath.Join(im.inbox, name))
	if err != nil {
		return err
	}
	rows, err := articles(raw)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "dvk-inbox-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
		return err
	}
	stdout, stderr, err := im.run(3*time.Minute, false, im.engine, "inbox", "--catalog", im.catalog, "--inbox", dir)
	if err != nil {
		return err
	}
	if bytes.Contains(stderr, []byte("inbox: skipping")) {
		return badData
	}
	urls, err := im.catalogURLs()
	if err != nil {
		return err
	}
	if err := im.archive(batch{name, sha256.Sum256(raw), rows}, urls); err != nil {
		return err
	}
	fmt.Fprintln(im.out, strings.TrimSpace(string(stdout)))
	return nil
}

func (im importer) importQueue(remote bool) (int, error) {
	for _, dir := range []string{im.inbox, im.processed} {
		if err := os.Mkdir(dir, 0777); err != nil {
			info, statErr := os.Stat(dir)
			if !errors.Is(err, os.ErrExist) || statErr != nil || !info.IsDir() {
				return 1, err
			}
		}
	}
	lock, err := os.OpenFile(filepath.Join(im.inbox, ".process.lock"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0666)
	if err != nil {
		return 1, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return 1, err
	}
	status := 0
	if remote {
		raw, err := im.fetch()
		if err == nil {
			err = im.stage(raw)
		}
		if err != nil {
			fmt.Fprintf(im.diagnostics, "СБОЙ: входящие с GitHub не подтверждены (%s).\n", reason(err))
			status = 1
		}
	}
	if err := im.process(); err != nil {
		return 1, err
	}
	return status, nil
}

func main() {
	remote := flag.Bool("fetch", false, "сначала запросить очередь из GitHub")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	home, err := os.UserHomeDir()
	status := 1
	if err == nil {
		status, err = newImporter(home, os.Stdout, os.Stderr).importQueue(*remote)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "СБОЙ: импорт не завершён, проверьте оставшиеся файлы в _inbox.", reason(err))
	}
	os.Exit(status)
}
