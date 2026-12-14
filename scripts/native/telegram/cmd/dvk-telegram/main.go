// dvk-telegram shares a local Codex conversation between a foreground TUI
// and an allowlisted private Telegram chat.
package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

type config struct {
	shared, check                   bool
	directory, resume, codex        string
	state, helper, codexHome, token string
	owner                           int64
}

func terminal(text string) { fmt.Fprintln(os.Stdout, cleanText(text)) }

func cleanText(text string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 && r != '\t' && r != '\n' || r >= 127 && r <= 159 {
			return -1
		}
		return r
	}, text)
}

func childEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(value string) bool {
		return strings.HasPrefix(value, "TELEGRAM_BOT_TOKEN=")
	})
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
		}
	}
	return path
}

var tokenPattern = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
var ownerPattern = regexp.MustCompile(`^[1-9][0-9]*$`)

func readToken(state string) (string, error) {
	data, err := os.ReadFile(filepath.Join(state, ".env"))
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		key, value, _ := strings.Cut(line, "=")
		if strings.TrimSpace(key) == "TELEGRAM_BOT_TOKEN" {
			token := strings.Trim(strings.TrimSpace(value), "\"'")
			if tokenPattern.MatchString(token) {
				return token, nil
			}
		}
	}
	return "", errors.New("В существующем .env нет корректного TELEGRAM_BOT_TOKEN.")
}

func readOwner(state string) (int64, error) {
	data, err := os.ReadFile(filepath.Join(state, "access.json"))
	if err != nil {
		return 0, err
	}
	var access struct {
		Policy string          `json:"dmPolicy"`
		Allow  []jsontextValue `json:"allowFrom"`
	}
	if json.Unmarshal(data, &access) != nil {
		return 0, errors.New("Некорректный access.json Telegram.")
	}
	owners := make(map[string]struct{})
	for _, value := range access.Allow {
		owner := string(value)
		if len(value) > 0 && value[0] == '"' && json.Unmarshal(value, &owner) != nil {
			return 0, errors.New("Некорректный ID владельца Telegram.")
		}
		owners[owner] = struct{}{}
	}
	if access.Policy != "allowlist" || len(owners) != 1 {
		return 0, errors.New("Для общего диалога нужен один владелец в существующем Telegram allowlist.")
	}
	for owner := range owners {
		if id, err := strconv.ParseInt(owner, 10, 64); err == nil && ownerPattern.MatchString(owner) {
			return id, nil
		}
	}
	return 0, errors.New("В Telegram allowlist ожидается числовой ID владельца.")
}

func ensureOwner(state string, owner int64) error {
	if current, err := readOwner(state); err != nil || current != owner {
		return errors.New("Telegram allowlist изменился или недоступен. Перезапусти мост.")
	}
	return nil
}

func listenerLock(path string) (func(), error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("Другой экземпляр моста Codex Telegram уже работает.")
		}
		return nil, err
	}
	return sync.OnceFunc(func() {
		syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
	}), nil
}

func parseArgs(args []string, out io.Writer) (config, error) {
	var cfg config
	flags := flag.NewFlagSet("dvk-telegram", flag.ContinueOnError)
	// flag's default diagnostics echo unexpected arguments. Only report the
	// syntax here so an accidental secret in argv stays out of terminal logs.
	flags.SetOutput(io.Discard)
	flags.Usage = func() {
		fmt.Fprintln(out, `Использование: dvk-telegram [--shared-daemon] [--cwd ПУТЬ] [--resume ID] [--check]

  --shared-daemon   общий сервер Codex с Remote Control
  --cwd ПУТЬ        рабочий каталог Codex
  --resume ID       продолжить диалог Codex
  --check           проверить существующие настройки без запроса к Telegram`)
	}
	flags.BoolVar(&cfg.shared, "shared-daemon", false, "")
	flags.BoolVar(&cfg.check, "check", false, "")
	flags.StringVar(&cfg.directory, "cwd", ".", "")
	flags.StringVar(&cfg.resume, "resume", "", "")
	flags.StringVar(&cfg.codex, "codex", "codex", "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return cfg, err
		}
		flags.Usage()
		return cfg, errors.New("не удалось разобрать аргументы")
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return cfg, errors.New("неожиданные позиционные аргументы")
	}
	return cfg, nil
}

func (cfg *config) configure() error {
	home, homeErr := os.UserHomeDir()
	cfg.state = os.Getenv("TELEGRAM_STATE_DIR")
	if cfg.state == "" {
		if homeErr != nil {
			return homeErr
		}
		cfg.state = filepath.Join(home, ".claude", "channels", "telegram")
	}
	cfg.state = expandHome(cfg.state)
	cfg.codexHome = os.Getenv("CODEX_HOME")
	if cfg.codexHome == "" {
		if homeErr != nil && !cfg.check {
			return homeErr
		}
		cfg.codexHome = filepath.Join(home, ".codex")
	}
	cfg.helper = os.Getenv("DVK_TRANSCRIBE")
	if cfg.helper == "" {
		cfg.helper = filepath.Join(cfg.state, "transcribe.sh")
	}
	owner, err := readOwner(cfg.state)
	if err != nil {
		return err
	}
	token, err := readToken(cfg.state)
	if err != nil {
		return err
	}
	if path, err := exec.LookPath(cfg.helper); err != nil {
		return fmt.Errorf("Не найден исполняемый скрипт Whisper: %s", cfg.helper)
	} else {
		cfg.helper = path
	}
	executable, err := exec.LookPath(cfg.codex)
	if err != nil {
		return errors.New("Команда codex недоступна.")
	}
	// Resolve before assigning cmd.Dir, including relative --codex paths.
	executable, err = filepath.Abs(executable)
	if err != nil {
		return err
	}
	cfg.codex, cfg.owner, cfg.token = executable, owner, token
	return nil
}

func launch(ctx context.Context, cfg config) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	directory, err := filepath.Abs(cfg.directory)
	if err != nil {
		return 1, err
	}
	cfg.directory, err = filepath.EvalSymlinks(directory)
	if err != nil {
		return 1, err
	}
	if info, err := os.Stat(cfg.directory); err != nil || !info.IsDir() {
		return 1, errors.New("--cwd должен указывать на существующий каталог.")
	}
	local := filepath.Join(cfg.codexHome, "channels", "telegram")
	if err := os.MkdirAll(local, 0700); err != nil {
		return 1, err
	}
	release, err := listenerLock(filepath.Join(local, "listener.lock"))
	if err != nil {
		return 1, err
	}
	defer release()
	log, err := os.OpenFile(filepath.Join(local, "terminal.log"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return 1, err
	}
	defer log.Close()
	botID, _, _ := strings.Cut(cfg.token, ":")
	cursor := filepath.Join(local, "last-update-"+botID+".id")
	return runSession(ctx, cfg, newTelegram(cfg.token), log, cursor, release)
}

func main() { os.Exit(mainStatus(os.Args[1:])) }

func mainStatus(args []string) int {
	cfg, err := parseArgs(args, os.Stdout)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		terminal("dvk-telegram: " + err.Error())
		return 2
	}
	if err := cfg.configure(); err != nil {
		terminal("dvk-telegram: " + err.Error())
		return 1
	}
	if cfg.check {
		terminal("Существующий бот, один владелец в allowlist, скрипт Whisper и Codex доступны.")
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer stop()
	status, err := launch(ctx, cfg)
	if ctx.Err() != nil {
		terminal("\nCodex Telegram остановлен.")
		return 0
	}
	if err != nil {
		terminal("dvk-telegram: " + strings.ReplaceAll(err.Error(), cfg.token, "[скрыто]"))
		return 1
	}
	return status
}
