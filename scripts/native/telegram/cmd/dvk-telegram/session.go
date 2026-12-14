package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const updateRetention = 48 * time.Hour

func cursorClaim(cursor string, id int64) (bool, error) {
	if info, err := os.Stat(cursor); err == nil {
		if time.Since(info.ModTime()) < updateRetention {
			data, err := os.ReadFile(cursor)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return false, err
			}
			if strings.TrimSpace(string(data)) == strconv.FormatInt(id, 10) {
				return false, nil
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	pending := strings.TrimSuffix(cursor, filepath.Ext(cursor)) + ".pending"
	if err := os.WriteFile(pending, fmt.Appendf(nil, "%d\n", id), 0600); err != nil {
		return false, err
	}
	if err := os.Rename(pending, cursor); err != nil {
		return false, err
	}
	return true, nil
}

// The pump keeps message and approval queues independent. Long turns can
// leave an approval waiting behind a burst of messages at the poll endpoint.
func queue[T any](ctx context.Context, workers *sync.WaitGroup) (chan<- T, <-chan T) {
	in, out := make(chan T), make(chan T)
	workers.Go(func() {
		var pending []T
		defer close(out)
		for ctx.Err() == nil {
			var ready chan T
			var first T
			if len(pending) > 0 {
				ready, first = out, pending[0]
			}
			select {
			case <-ctx.Done():
				return
			case value := <-in:
				pending = append(pending, value)
			case ready <- first:
				var zero T
				pending[0] = zero
				pending = pending[1:]
				if len(pending) == 0 {
					pending = nil
				}
			}
		}
	})
	return in, out
}

type stoppedPoll struct{ error }

// A permanent polling error follows accepted messages through the same FIFO.
// Ownership changes and cancellation must still terminate immediately.
func pollOrdered(ctx context.Context, bot telegramAPI, owner int64, verify func() error, cursor string,
	entries chan<- message, callbacks chan<- callback, report reportFunc) error {
	err := poll(ctx, bot, owner, verify, cursor, entries, callbacks, report)
	if stop, ok := errors.AsType[stoppedPoll](err); ok {
		select {
		case entries <- message{pollErr: stop.error}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}
func poll(ctx context.Context, bot telegramAPI, owner int64, verify func() error, cursor string,
	entries chan<- message, callbacks chan<- callback, report reportFunc) error {
	allowed := []string{"message"}
	if callbacks != nil {
		allowed = append(allowed, "callback_query")
	}
	connected := false
	var offset *int64
	for ctx.Err() == nil {
		dialTimeout, longPoll := 8*time.Second, 0
		if connected {
			dialTimeout, longPoll = 40*time.Second, 25
		}
		values := params{"timeout": longPoll, "limit": 1, "allowed_updates": allowed}
		if offset != nil {
			values["offset"] = *offset
		}
		var updates []update
		err := bot.call(ctx, dialTimeout, "getUpdates", values, &updates)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			delay := 3
			if apiErr, ok := errors.AsType[*telegramError](err); ok {
				switch apiErr.Code {
				case 401:
					return stoppedPoll{errors.New("Проверь токен существующего бота.")}
				case 409:
					return stoppedPoll{errors.New("Другой процесс уже слушает этого бота или включён webhook. Заверши предыдущую сессию с Telegram.")}
				}
				if apiErr.RetryAfter > 0 {
					delay = min(apiErr.RetryAfter, 60)
				}
			}
			report(err.Error())
			wait(ctx, time.Duration(delay)*time.Second)
			continue
		}
		if !connected {
			report("Telegram подключён.")
			connected = true
		}
		for _, entry := range updates {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if entry.ID == nil {
				return &telegramError{Detail: "некорректный ID обновления"}
			}
			offset = new(*entry.ID + 1)
			if err := verify(); err != nil {
				return err
			}
			if cb := entry.Callback; cb != nil && ownerDM(cb.Message.Chat, cb.From, owner) {
				if callbacks != nil {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case callbacks <- *cb:
					}
				}
				continue
			}
			item := entry.Message
			if item == nil || !ownerDM(item.Chat, item.From, owner) || !item.hasContent() {
				continue
			}
			ok, err := cursorClaim(cursor, *entry.ID)
			if err != nil {
				return fmt.Errorf("Не удалось записать ID сообщения Telegram. %w", err)
			}
			if ok {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case entries <- *item:
				}
			}
		}
	}
	return ctx.Err()
}

type conversation interface {
	turn(context.Context, string, []input) (string, error)
	history(context.Context, string) (string, error)
}

func processMessage(ctx context.Context, c conversation, bot telegramAPI, media mediaTools, thread string,
	item message, verify func() error, shared bool) error {
	if err := verify(); err != nil {
		return err
	}
	var text string
	var err error
	protected := shared && len(item.ForwardOrigin) == 0 && item.Text != nil && strings.TrimSpace(*item.Text) == "/history"
	if protected {
		text, err = c.history(ctx, thread)
	} else {
		inputs, notice, mediaErr := media.codexMessage(ctx, bot, item)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if mediaErr != nil {
			media.report(mediaErr.Error())
			return reply(ctx, bot, item, mediaErr.Error(), false, verify)
		}
		if len(inputs) == 0 {
			return nil
		}
		if err := verify(); err != nil {
			return err
		}
		text, err = c.turn(ctx, thread, inputs)
		if err == nil && notice != "" {
			text = joinParagraphs(notice, text)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		if _, ok := errors.AsType[*codexRequestError](err); !ok {
			return err
		}
		media.report(err.Error())
		text = err.Error()
		protected = false
	}
	return reply(ctx, bot, item, text, protected, verify)
}

func telegramSession(ctx context.Context, c *codex, bot telegramAPI, media mediaTools, thread string, entries <-chan message,
	verify func() error, shared bool) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-c.inbox:
			if _, err := c.received(ctx, msg, ok); err != nil {
				return err
			}
		case item, ok := <-entries:
			if !ok || ctx.Err() != nil {
				return ctx.Err()
			}
			if item.pollErr != nil {
				return item.pollErr
			}
			if err := processMessage(ctx, c, bot, media, thread, item, verify, shared); err != nil {
				if _, ok := errors.AsType[*telegramError](err); !ok {
					return err
				}
				media.report(err.Error())
			}
		}
	}
}

type process struct {
	cmd   *exec.Cmd
	done  chan struct{}
	err   error // Published by closing done.
	group bool
}

func startProcess(cmd *exec.Cmd, group bool) (*process, error) {
	if group {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, done: make(chan struct{}), group: group}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

func (p *process) terminate() {
	select {
	case <-p.done:
		return
	default:
	}
	signal := func(sig syscall.Signal) {
		if p.group {
			syscall.Kill(-p.cmd.Process.Pid, sig)
		} else {
			p.cmd.Process.Signal(sig)
		}
	}
	signal(syscall.SIGTERM)
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-p.done:
	case <-timer.C:
		signal(syscall.SIGKILL)
		<-p.done
	}
}

func isSocket(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func openSessionSocket(ctx context.Context, cfg config, log *os.File) (string, func(), error) {
	if cfg.shared {
		address := filepath.Join(expandHome(cfg.codexHome), "app-server-control", "app-server-control.sock")
		if !isSocket(address) {
			cmd := exec.CommandContext(ctx, cfg.codex, "remote-control", "start")
			cmd.Dir, cmd.Env = cfg.directory, childEnv()
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return "", nil, fmt.Errorf("не удалось запустить общий Codex daemon: %w", err)
			}
		}
		if !isSocket(address) {
			return "", nil, errors.New("Общий Codex daemon не открыл локальный сокет.")
		}
		return address, func() {}, nil
	}
	// macOS limits Unix socket path lengths. MkdirTemp grants only owner access.
	dir, err := os.MkdirTemp("/tmp", "codex-terminal-")
	if err != nil {
		return "", nil, err
	}
	address := filepath.Join(dir, "app.sock")
	cmd := exec.Command(cfg.codex, "-c", `approvals_reviewer="user"`, "app-server", "--listen", "unix://"+address)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = cfg.directory, childEnv(), log, log
	server, err := startProcess(cmd, true)
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	cleanup := func() {
		server.terminate()
		os.RemoveAll(dir)
	}
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	serverError := errors.New("Codex app-server не открыл локальный сокет. Подробности в журнале.")
	for !isSocket(address) {
		select {
		case <-ctx.Done():
			cleanup()
			return "", nil, ctx.Err()
		case <-server.done:
			cleanup()
			return "", nil, serverError
		case <-deadline.C:
			cleanup()
			return "", nil, serverError
		case <-ticker.C:
		}
	}
	return address, cleanup, nil
}

func waitForTUI(ctx context.Context, tui *process, bridge context.Context, workersDone <-chan struct{}, release func(),
	announce reportFunc) (int, error) {
	stopped := bridge.Done()
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-tui.done:
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			if err, ok := errors.AsType[*exec.ExitError](tui.err); ok {
				status := err.ExitCode()
				if state, ok := err.Sys().(syscall.WaitStatus); ok && state.Signaled() {
					status = 128 + int(state.Signal())
				}
				return status, nil
			}
			return 0, tui.err
		case <-stopped:
			stopped = nil
			if err := context.Cause(bridge); ctx.Err() == nil && err != nil {
				announce("Опрос Telegram остановлен. " + err.Error())
			}
		case <-workersDone:
			workersDone = nil
			release()
		}
	}
}

func runSession(ctx context.Context, cfg config, bot telegramAPI, log *os.File, cursor string, release func()) (int, error) {
	var lock sync.Mutex
	report := func(text string) {
		lock.Lock()
		defer lock.Unlock()
		fmt.Fprintln(log, cleanText(strings.ReplaceAll(text, cfg.token, "[скрыто]")))
	}
	announce := func(text string) { terminal(strings.ReplaceAll(text, cfg.token, "[скрыто]")) }
	announce("Подключаю Codex и Telegram. Журнал: " + log.Name())
	address, cleanup, err := openSessionSocket(ctx, cfg, log)
	if err != nil {
		return 1, err
	}
	defer cleanup()
	c, err := dialCodex(ctx, address)
	if err != nil {
		return 1, err
	}
	defer c.close()
	return runClients(ctx, cfg, c, address, log.Name(), bot, cursor, release, report, announce)
}

func runClients(ctx context.Context, cfg config, c *codex, address, logPath string, bot telegramAPI, cursor string, release func(),
	report, announce reportFunc) (int, error) {
	bridge, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stopConnection := context.AfterFunc(bridge, c.close)
	defer stopConnection()
	thread, err := c.start(bridge, cfg.directory, cfg.resume, false, cfg.shared)
	if err != nil {
		return 1, err
	}
	announce(fmt.Sprintf("Telegram · сессия %s · сокет %s · журнал %s", thread, address, logPath))

	cmd := exec.Command(cfg.codex, "resume", "--remote", "unix://"+address, thread)
	cmd.Dir, cmd.Env = cfg.directory, childEnv()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	tui, err := startProcess(cmd, false)
	if err != nil {
		return 1, err
	}
	defer tui.terminate()

	verify := func() error { return ensureOwner(cfg.state, cfg.owner) }
	media := mediaTools{helper: cfg.helper, run: runMediaTool, report: report}
	var workers sync.WaitGroup
	in, entries := queue[message](bridge, &workers)
	var callbacks chan<- callback
	if !cfg.shared {
		input, output := queue[callback](bridge, &workers)
		callbacks = input
		workers.Go(func() {
			if err := approvalSession(bridge, address, cfg.directory, thread, bot, cfg.owner, verify, output, report); err != nil && bridge.Err() == nil {
				report("Подтверждения в Telegram недоступны. " + err.Error())
			}
		})
	}
	run := func(fn func() error) {
		workers.Go(func() {
			if err := fn(); err != nil && bridge.Err() == nil {
				report("Опрос Telegram остановлен. " + err.Error())
				cancel(err)
			}
		})
	}
	run(func() error { return pollOrdered(bridge, bot, cfg.owner, verify, cursor, in, callbacks, report) })
	run(func() error { return telegramSession(bridge, c, bot, media, thread, entries, verify, cfg.shared) })
	workersDone := make(chan struct{})
	go func() { workers.Wait(); close(workersDone) }()
	announced := false
	status, err := waitForTUI(ctx, tui, bridge, workersDone, release, func(message string) {
		announced = true
		announce(message)
	})
	cancel(nil)
	<-workersDone
	release()
	if cause := context.Cause(bridge); cause != nil && !errors.Is(cause, context.Canceled) && ctx.Err() == nil {
		if !announced {
			announce("Опрос Telegram остановлен. " + cause.Error())
		}
		if status == 0 {
			status = 1
		}
	}
	return status, err
}
