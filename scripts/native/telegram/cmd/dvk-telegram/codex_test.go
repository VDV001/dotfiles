package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func shortTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "dvkt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

type pipeListener struct {
	conn  chan net.Conn
	done  chan struct{}
	close func()
}

func (l pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conn:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l pipeListener) Close() error   { l.close(); return nil }
func (l pipeListener) Addr() net.Addr { return &net.UnixAddr{Name: "in-memory", Net: "unix"} }

func localAppServer(t *testing.T, handle func(*websocket.Conn)) net.Conn {
	t.Helper()
	client, peer := net.Pipe()
	listener := pipeListener{conn: make(chan net.Conn, 1), done: make(chan struct{})}
	listener.close = sync.OnceFunc(func() { close(listener.done) })
	listener.conn <- peer
	server := &http.Server{Handler: websocket.Server{
		Handshake: func(_ *websocket.Config, r *http.Request) error {
			if r.URL.Path != "/" || r.Host != "localhost" || r.Header.Get("Origin") != "" {
				return errors.New("unexpected native Unix handshake")
			}
			return nil
		},
		Handler: handle,
	}, ReadHeaderTimeout: time.Second}
	done := make(chan struct{})
	go func() { defer close(done); server.Serve(listener) }()
	t.Cleanup(func() { client.Close(); peer.Close(); server.Close(); <-done })
	return client
}

func receiveTestRPC(t *testing.T, ws *websocket.Conn) (rpcMessage, bool) {
	t.Helper()
	var raw []byte
	if err := websocket.Message.Receive(ws, &raw); err != nil {
		t.Error(err)
		return rpcMessage{}, false
	}
	var msg rpcMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Error(err)
		return msg, false
	}
	return msg, true
}

func sendTestRPC(t *testing.T, ws *websocket.Conn, msg any) bool {
	t.Helper()
	wire, err := json.Marshal(msg)
	if err == nil {
		err = websocket.Message.Send(ws, string(wire))
	}
	if err != nil {
		t.Error(err)
		return false
	}
	return true
}

func TestCodexStartAndResumeRPC(t *testing.T) {
	for _, tc := range []struct {
		name             string
		shared, approval bool
		resume, status   string
		wantError        bool
	}{
		{"new shared", true, false, "", "connected", false},
		{"resume shared preserves workspace", true, false, "thread-1", "connected", false},
		{"refuse disconnected shared", true, false, "", "disconnected", true},
		{"new private", false, false, "", "", false},
		{"resume approval client", false, true, "thread-1", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := localAppServer(t, func(ws *websocket.Conn) {
				defer ws.Close()
				for {
					msg, ok := receiveTestRPC(t, ws)
					if !ok {
						return
					}
					var p params
					if len(msg.Params) > 0 && json.Unmarshal(msg.Params, &p) != nil {
						t.Error("invalid params")
						return
					}
					var result any = params{}
					switch msg.Method {
					case "initialize":
						want := params{"experimentalApi": true, "requiredHumanApproval": tc.approval}
						got, _ := json.Marshal(p["capabilities"], json.Deterministic(true))
						wantJSON, _ := json.Marshal(want, json.Deterministic(true))
						if string(got) != string(wantJSON) {
							t.Errorf("initialization capabilities: %s", got)
						}
					case "initialized":
						if len(msg.ID) != 0 {
							t.Error("initialized must be a notification")
						}
						continue
					case "remoteControl/status/read":
						if !tc.shared || string(msg.Params) != "null" {
							t.Error("remote status must be called only on shared daemon")
						}
						result = params{"status": tc.status}
					case "thread/start", "thread/resume":
						if tc.resume != "" {
							if msg.Method != "thread/resume" || p["threadId"] != tc.resume || p["excludeTurns"] != true {
								t.Error("resume args")
							}
						} else if msg.Method != "thread/start" {
							t.Error("expected thread/start")
						}
						if tc.shared && tc.resume != "" {
							if len(p) != 2 {
								t.Error("resume must preserve saved cwd and reviewer")
							}
						} else if p["cwd"] != "/fixture/project" {
							t.Error("missing cwd")
						}
						if !tc.shared && p["approvalsReviewer"] != "user" {
							t.Error("private reviewer must be manual")
						}
						result = params{"thread": params{"id": "thread-1"}, "approvalsReviewer": "user"}
					case "thread/name/set":
						wantName := "Codex Telegram"
						if tc.shared {
							wantName = "Codex All · project"
						}
						if p["name"] != wantName || tc.resume != "" || p["threadId"] != "thread-1" {
							t.Errorf("unexpected thread naming %v", p)
						}
					default:
						t.Errorf("unexpected RPC method %s", msg.Method)
						return
					}
					// Supply the JSON in two chunks to exercise the streaming decoder.
					wire, err := json.Marshal(params{"id": msg.ID, "result": result})
					if err != nil {
						t.Error(err)
						return
					}
					cut := len(wire) / 2
					if err := websocket.Message.Send(ws, string(wire[:cut])); err != nil {
						t.Error(err)
						return
					}
					if err := websocket.Message.Send(ws, string(wire[cut:])); err != nil {
						t.Error(err)
						return
					}
					if msg.Method == "thread/name/set" || msg.Method == "thread/resume" || msg.Method == "remoteControl/status/read" && tc.wantError {
						return
					}
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			c, err := connectCodex(ctx, raw)
			if err != nil {
				t.Fatal(err)
			}
			defer c.close()
			thread, err := c.start(ctx, "/fixture/project", tc.resume, tc.approval, tc.shared)
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "Remote Control") {
					t.Fatalf("expected disconnected refusal: %v", err)
				}
			} else if err != nil || thread != "thread-1" {
				t.Fatalf("startup: %q %v", thread, err)
			}
		})
	}
}

func TestCodexQueueCorrelationAndHistory(t *testing.T) {
	wantInput := []input{{Type: "text", Text: "Разбери фото"}, {Type: "image", URL: "data:image/png;base64,oA=="}}
	raw := localAppServer(t, func(ws *websocket.Conn) {
		defer ws.Close()
		msg, ok := receiveTestRPC(t, ws)
		if !ok {
			return
		}
		var body struct {
			Thread   string  `json:"threadId"`
			ClientID string  `json:"clientUserMessageId"`
			Input    []input `json:"input"`
		}
		if json.Unmarshal(msg.Params, &body) != nil || msg.Method != "thread/queue/add" || body.Thread != "target-thread" || body.ClientID == "" || !slices.Equal(body.Input, wantInput) {
			t.Error("malformed queue request")
			return
		}
		event := func(method, thread, turn string, item params) params {
			return params{"method": method, "params": params{"threadId": thread, "turnId": turn, "item": item}}
		}
		for _, e := range []params{
			event("item/started", "target-thread", "terminal", params{"type": "userMessage", "clientId": "terminal-client"}),
			event("item/started", "different", "elsewhere", params{"type": "userMessage", "clientId": body.ClientID}),
			event("item/completed", "target-thread", "terminal", params{"type": "agentMessage", "text": "another turn"}),
			event("item/started", "target-thread", "telegram", params{"type": "userMessage", "clientId": body.ClientID}),
			event("item/completed", "target-thread", "telegram", params{"type": "agentMessage", "phase": "commentary", "text": "commentary"}),
			event("item/completed", "target-thread", "telegram", params{"type": "agentMessage", "phase": "partial_answer", "text": "первая часть"}),
			{"id": msg.ID, "result": params{}},
			event("item/completed", "target-thread", "telegram", params{"type": "agentMessage", "text": "fallback"}),
			event("item/completed", "target-thread", "telegram", params{"type": "agentMessage", "phase": "final_answer", "text": "ответ"}),
			{"method": "turn/completed", "params": params{"threadId": "target-thread", "turn": params{"id": "telegram", "status": "completed"}}},
		} {
			if !sendTestRPC(t, ws, e) {
				return
			}
		}
		msg, ok = receiveTestRPC(t, ws)
		if !ok {
			return
		}
		var query params
		if json.Unmarshal(msg.Params, &query) != nil || msg.Method != "thread/items/list" || query["limit"] != float64(30) || query["sortDirection"] != "desc" {
			t.Error("malformed history request")
			return
		}
		sendTestRPC(t, ws, params{"id": msg.ID, "result": params{"data": []params{
			{"item": params{"type": "agentMessage", "phase": "final_answer", "text": "ответ"}},
			{"item": params{"type": "agentMessage", "phase": "commentary", "text": "скрытый промежуточный текст"}},
			{"item": params{"type": "userMessage", "content": []input{{Type: "image", URL: "data:image/png;base64,private"}, {Type: "localImage"}}}},
		}}})
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, err := connectCodex(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	got, err := c.turn(ctx, "target-thread", wantInput)
	if err != nil || got != "первая часть\n\nответ" {
		t.Fatalf("turn result %q: %v", got, err)
	}
	history, err := c.history(ctx, "target-thread")
	if err != nil || history != "Ты · [фото]\n[фото]\n\nCodex · ответ" {
		t.Fatalf("history result %q: %v", history, err)
	}
}

func TestLaunchLifecycleLock(t *testing.T) {
	for _, fatalPoll := range []bool{false, true} {
		t.Run(map[bool]string{false: "TUI exit cancels poll before unlock", true: "poll failure unlocks while TUI stays"}[fatalPoll], func(t *testing.T) {
			dir := shortTemp(t)
			address := filepath.Join(dir, "app-server-control", "app-server-control.sock")
			raw := localAppServer(t, func(ws *websocket.Conn) {
				defer ws.Close()
				for {
					var wire string
					if websocket.Message.Receive(ws, &wire) != nil {
						return
					}
					var msg rpcMessage
					if json.Unmarshal([]byte(wire), &msg) != nil {
						t.Error("invalid RPC")
						return
					}
					if len(msg.ID) == 0 {
						continue
					}
					if !sendTestRPC(t, ws, params{"id": msg.ID, "result": params{"thread": params{"id": "fixture-thread"}, "status": "connected"}}) {
						return
					}
				}
			})
			write := func(name, data string, mode os.FileMode) string {
				t.Helper()
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(data), mode); err != nil {
					t.Fatal(err)
				}
				return path
			}
			write("access.json", `{"dmPolicy":"allowlist","allowFrom":[12345]}`, 0600)
			t.Setenv("TELEGRAM_BOT_TOKEN", "0:synthetic-process-env")
			tui := write("synthetic-codex", `#!/bin/sh
[ -z "${TELEGRAM_BOT_TOKEN+x}" ] || exit 19
[ "$1" = resume ] && [ "$2" = --remote ] && [ "$4" = fixture-thread ] || exit 18
: > tui-running
while [ ! -e tui-exit ]; do /bin/sleep 0.02; done
exit 0
`, 0700)
			lockPath := filepath.Join(dir, "listener.lock")
			osRelease, err := listenerLock(lockPath)
			if err != nil {
				t.Fatal(err)
			}
			defer osRelease()
			unlocked := make(chan struct{})
			release := func() {
				select {
				case <-unlocked:
					return
				default:
					osRelease()
					close(unlocked)
				}
			}
			started, stopped, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			bot := fakeBot{handle: func(ctx context.Context, _ time.Duration, method string, p params, _ any) error {
				if method != "getUpdates" || !slices.Equal(p["allowed_updates"].([]string), []string{"message"}) {
					t.Error("unexpected Telegram call")
				}
				close(started)
				if !fatalPoll {
					<-ctx.Done()
				}
				<-finish
				close(stopped)
				if fatalPoll {
					return &telegramError{Code: 409}
				}
				return ctx.Err()
			}}
			type result struct {
				status int
				err    error
			}
			done := make(chan result, 1)
			c, err := connectCodex(ctx, raw)
			if err != nil {
				t.Fatal(err)
			}
			defer c.close()
			go func() {
				status, err := runClients(ctx, config{shared: true, codexHome: dir, codex: tui, directory: dir, state: dir, owner: testOwner, token: "0:synthetic"}, c, address, "synthetic.log", bot, filepath.Join(dir, "cursor.id"), release, func(string) {}, func(string) {})
				done <- result{status, err}
			}()
			defer func() {
				cancel()
				select {
				case <-finish:
				default:
					close(finish)
				}
			}()
			waitFor := func(ch <-chan struct{}, label string) {
				t.Helper()
				select {
				case <-ch:
				case <-ctx.Done():
					t.Fatalf("timeout waiting for %s", label)
				}
			}
			waitFor(started, "poll")
			for {
				if _, err := os.Stat(filepath.Join(dir, "tui-running")); err == nil {
					break
				}
				if !wait(ctx, 10*time.Millisecond) {
					t.Fatal("TUI did not start")
				}
			}
			if !fatalPoll {
				write("tui-exit", "", 0600)
				select {
				case <-unlocked:
					t.Fatal("lock released while poll handler was active")
				case <-time.After(60 * time.Millisecond):
				}
			}
			if extra, err := listenerLock(lockPath); err == nil {
				extra()
				t.Fatal("second listener acquired lock during active poll")
			}
			close(finish)
			waitFor(stopped, "poll exit")
			waitFor(unlocked, "lock release")
			if fatalPoll {
				select {
				case <-done:
					t.Fatal("poll failure closed the TUI")
				default:
				}
				write("tui-exit", "", 0600)
			}
			select {
			case result := <-done:
				want := 0
				if fatalPoll {
					want = 1
				}
				if result.status != want || result.err != nil {
					t.Fatalf("session ended %d/%v", result.status, result.err)
				}
			case <-ctx.Done():
				t.Fatal("session did not finish")
			}
		})
	}
}
