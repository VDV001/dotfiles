package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const testOwner = 12345
const testLink = "https://example.invalid/repository"
const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jF2cAAAAASUVORK5CYII="

func photoMessage() message {
	return message{ID: 23, Chat: chat{testOwner, "private"}, From: sender{ID: testOwner},
		Caption: "🎮 Пример", CaptionEntities: []entity{{Type: "text_link", Offset: new(3), Length: new(6), URL: testLink}},
		ForwardOrigin: params{"type": "channel"}, Photo: []attachment{
			{ID: "small", Width: 80, Height: 80}, {ID: "large", Width: 2048, Height: 2048, Size: 19_000_000},
		},
	}
}

func pngData(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(pngBase64)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type fakeBot struct {
	handle func(context.Context, time.Duration, string, params, any) error
	fetch  func(context.Context, attachment, int64) ([]byte, error)
}

func (b fakeBot) call(ctx context.Context, timeout time.Duration, method string, values params, result any) error {
	return b.handle(ctx, timeout, method, values, result)
}
func (b fakeBot) download(ctx context.Context, file attachment, limit int64) ([]byte, error) {
	if file.Size > limit {
		return nil, errFileTooLarge
	}
	return b.fetch(ctx, file, limit)
}

type fakeConversation struct {
	turns        [][]input
	historyReads int
}

func (c *fakeConversation) turn(_ context.Context, thread string, in []input) (string, error) {
	if thread != "target-thread" {
		return "", errors.New("wrong thread")
	}
	c.turns = append(c.turns, in)
	return "готово", nil
}

func (c *fakeConversation) history(_ context.Context, thread string) (string, error) {
	if thread != "target-thread" {
		return "", errors.New("wrong thread")
	}
	c.historyReads++
	return "история", nil
}

func deliver(t *testing.T, item message, tools mediaTools, fetch func(context.Context, attachment, int64) ([]byte, error),
	shared bool) (*fakeConversation, []params) {
	t.Helper()
	c := &fakeConversation{}
	var replies []params
	bot := fakeBot{fetch: fetch, handle: func(_ context.Context, _ time.Duration, method string, values params, _ any) error {
		if method != "sendMessage" {
			t.Fatalf("unexpected Telegram action %q", method)
		}
		replies = append(replies, values)
		return nil
	}}
	tools.report = func(string) {}
	if err := processMessage(t.Context(), c, bot, tools, "target-thread", item, func() error { return nil }, shared); err != nil {
		t.Fatal(err)
	}
	return c, replies
}

func TestPhotoDelivery(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		change                       func(*message)
		fetchResult                  []byte
		oversize, transient, warning bool
		ids                          []string
		text                         string
	}{
		{name: "forwarded caption and UTF16 link", ids: []string{"small"}, text: "Пример: " + testLink},
		{name: "photo only", change: func(m *message) { m.Caption = ""; m.CaptionEntities = nil; m.ForwardOrigin = nil }, ids: []string{"small"}},
		{name: "image document", change: func(m *message) {
			m.Photo = nil
			m.Document = &attachment{ID: "image", MIME: "image/png"}
			m.Caption = ""
			m.CaptionEntities = nil
			m.ForwardOrigin = nil
		}, ids: []string{"image"}},
		{name: "actual oversize fallback", change: func(m *message) { m.Photo[1].Size = 0 }, oversize: true, ids: []string{"large", "small"}, text: testLink},
		{name: "retry one complete turn", transient: true, ids: []string{"small", "small"}, text: testLink},
		{name: "invalid image keeps caption", fetchResult: []byte("invalid"), warning: true, ids: []string{"small"}, text: testLink},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := photoMessage()
			if tc.change != nil {
				tc.change(&m)
			}
			var ids []string
			c, replies := deliver(t, m, mediaTools{}, func(_ context.Context, file attachment, limit int64) ([]byte, error) {
				ids = append(ids, file.ID)
				if limit != maxImage {
					t.Errorf("limit = %d", limit)
				}
				if tc.oversize && file.ID == "large" {
					return nil, errFileTooLarge
				}
				if tc.transient && len(ids) == 1 {
					return nil, &telegramError{Detail: networkUnavailable}
				}
				if tc.fetchResult != nil {
					return tc.fetchResult, nil
				}
				return pngData(t), nil
			}, true)
			if !slices.Equal(ids, tc.ids) || len(c.turns) != 1 || len(replies) != 1 {
				t.Fatalf("IDs %v, turns %d, replies %d", ids, len(c.turns), len(replies))
			}
			inputs := c.turns[0]
			if tc.text != "" {
				if inputs[0].Type != "text" || !strings.Contains(inputs[0].Text, tc.text) {
					t.Fatalf("text %v", inputs[0])
				}
			}
			if tc.warning {
				if len(inputs) != 1 || !strings.Contains(replies[0]["text"].(string), "Фото не удалось передать") {
					t.Fatalf("warning absent: %v", replies)
				}
			} else if last := inputs[len(inputs)-1]; last.Type != "image" || last.URL != "data:image/png;base64,"+pngBase64 {
				t.Fatal("image not included in Telegram turn")
			}
		})
	}
}

func TestTextLinksAndHistoryCommand(t *testing.T) {
	item := photoMessage()
	item.Text = new("🎮 Пример")
	item.Entities = []entity{
		{Type: "text_link", Offset: new(3), Length: new(6), URL: testLink},
		{Type: "text_link", Offset: new(3), Length: new(6), URL: testLink},
		{Type: "text_link", Offset: new(3), Length: new(6), URL: "file:///private"},
		{Type: "text_link", Offset: new(1), Length: new(1), URL: "https://example.invalid/surrogate"},
	}
	if text := item.body(); text != "🎮 Пример\n\nСсылки из Telegram:\nПример: "+testLink {
		t.Fatalf("links: %s", text)
	}
	item.Photo = nil
	item.Entities = nil
	item.Text = new(" /history ")
	for _, tc := range []struct {
		name                     string
		shared, forward, history bool
	}{
		{"owner shared", true, false, true}, {"private", false, false, false}, {"forwarded", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item.ForwardOrigin = nil
			if tc.forward {
				item.ForwardOrigin = params{"type": "channel"}
			}
			c, replies := deliver(t, item, mediaTools{}, nil, tc.shared)
			if (c.historyReads == 1) != tc.history || (replies[0]["protect_content"] == true) != tc.history || (len(c.turns) == 0) != tc.history {
				t.Fatalf("history %d, turns %d, replies %v", c.historyReads, len(c.turns), replies)
			}
		})
	}
}

func TestReplyFormattingAndRecheckOwner(t *testing.T) {
	item := photoMessage()
	emoji := strings.Repeat("🧪", 4001)
	var sent []params
	bot := fakeBot{handle: func(_ context.Context, _ time.Duration, method string, p params, _ any) error {
		if method != "sendMessage" {
			t.Fatal(method)
		}
		sent = append(sent, p)
		return nil
	}}
	if err := reply(t.Context(), bot, item, emoji, true, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 3 {
		t.Fatalf("sent %d chunks", len(sent))
	}
	for i, chunk := range sent {
		if chunk["text"] != strings.Repeat("🧪", []int{2000, 2000, 1}[i]) || chunk["protect_content"] != true ||
			chunk["chat_id"] != int64(testOwner) || !reflect.DeepEqual(chunk["reply_parameters"], params{"message_id": int64(23), "allow_sending_without_reply": true}) {
			t.Fatalf("chunk %d has incorrect text or reply parameters", i)
		}
	}
	sent = nil
	checks := 0
	lost := errors.New("owner changed")
	err := reply(t.Context(), bot, item, emoji, true, func() error {
		checks++
		if checks > 1 {
			return lost
		}
		return nil
	})
	if !errors.Is(err, lost) || len(sent) != 1 {
		t.Fatalf("owner loss: err %v, %d sends", err, len(sent))
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func response(status int, body io.Reader, length int64) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(body), ContentLength: length, Header: make(http.Header)}
}

type interruptedBody struct{}

func (interruptedBody) Read(p []byte) (int, error) { return copy(p, "short"), io.ErrUnexpectedEOF }

func TestTelegramDownloadAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name, meta string
		body       io.Reader
		length     int64
	}{
		{"read interrupted", "", interruptedBody{}, -1},
		{"metadata size", `,"file_size":8`, strings.NewReader("short"), -1},
		{"content length", "", strings.NewReader("short"), 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bot := newTelegram("0:fake-fixture")
			files, attempts := 0, 0
			bot.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "api.telegram.org" || req.URL.Scheme != "https" {
					t.Fatal("Telegram origin mismatch")
				}
				switch req.URL.EscapedPath() {
				case "/bot0:fake-fixture/getFile":
					files++
					var body params
					if err := json.UnmarshalRead(req.Body, &body); err != nil || body["file_id"] != "video" || req.Method != "POST" {
						t.Fatalf("getFile: %v %v", body, err)
					}
					payload := `{"ok":true,"result":{"file_path":"videos/a #.mp4"` + tc.meta + `}}`
					return response(200, strings.NewReader(payload), -1), nil
				case "/file/bot0:fake-fixture/videos/a%20%23.mp4":
					attempts++
					if attempts == 1 {
						return response(200, tc.body, tc.length), nil
					}
					return response(200, strings.NewReader("complete"), 8), nil
				default:
					t.Fatal("unexpected API path")
					return nil, nil
				}
			})
			data, err := (mediaTools{report: func(string) {}}).retryDownload(t.Context(), "Видео", func() ([]byte, error) {
				return bot.download(t.Context(), attachment{ID: "video"}, 100)
			})
			if err != nil || string(data) != "complete" || files != 2 || attempts != 2 {
				t.Fatalf("result %q, %v, gets %d/%d", data, err, files, attempts)
			}
		})
	}
}

func TestTelegramDownloadLimitsAndRedaction(t *testing.T) {
	bot := newTelegram("0:fake-fixture")
	calls := 0
	bot.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method == "POST" {
			return response(200, strings.NewReader(`{"ok":true,"result":{"file_path":"p"}}`), -1), nil
		}
		return response(200, bytes.NewReader(make([]byte, 101)), -1), nil
	})
	if _, err := bot.download(t.Context(), attachment{ID: "p", Size: 101}, 100); !errors.Is(err, errFileTooLarge) || calls != 0 {
		t.Fatalf("declared oversize: %v, calls %d", err, calls)
	}
	if _, err := bot.download(t.Context(), attachment{ID: "p"}, 100); !errors.Is(err, errFileTooLarge) || calls != 2 {
		t.Fatalf("actual oversize: %v, calls %d", err, calls)
	}
	bot.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) { return nil, fmt.Errorf("offline %s", req.URL) })
	_, err := bot.download(t.Context(), attachment{ID: "p"}, 100)
	if err == nil || err.Error() != "Telegram API: "+networkUnavailable {
		t.Fatal("transport error was not sanitized")
	}
	bot.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(429, strings.NewReader(`{"ok":false,"error_code":429,"parameters":{"retry_after":2}}`), -1), nil
	})
	err = bot.call(t.Context(), time.Second, "getUpdates", params{}, nil)
	if e, ok := errors.AsType[*telegramError](err); !ok || e.Code != 429 || e.RetryAfter != 2 {
		t.Fatal("missing rate limit metadata")
	}
}

func TestPollOwnerMediaAndCallbacks(t *testing.T) {
	for _, tc := range []struct {
		name     string
		edit     func(*message)
		expected bool
	}{
		{"owner photo", func(*message) {}, true},
		{"owner video", func(m *message) { m.Photo = nil; m.Video = &attachment{ID: "v"} }, true},
		{"another chat", func(m *message) { m.Chat.ID++ }, false},
		{"another sender", func(m *message) { m.From.ID++ }, false},
		{"bot", func(m *message) { m.From.Bot = true }, false},
		{"group", func(m *message) { m.Chat.Type = "group" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := photoMessage()
			item.Caption = ""
			item.CaptionEntities = nil
			tc.edit(&item)
			entries, callbacks := make(chan message, 4), make(chan callback, 4)
			cursor := filepath.Join(t.TempDir(), "last-update.id")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			bot := fakeBot{handle: func(_ context.Context, timeout time.Duration, method string, p params, result any) error {
				calls++
				if method != "getUpdates" || !reflect.DeepEqual(p["allowed_updates"], []string{"message", "callback_query"}) {
					t.Fatalf("bad poll: %v", p)
				}
				if calls == 1 {
					if _, ok := p["offset"]; ok || timeout != 8*time.Second || p["timeout"] != 0 {
						t.Fatalf("bad initial poll: %v", p)
					}
					*result.(*[]update) = []update{{ID: new(int64(7)), Message: &item}, {ID: new(int64(8)), Callback: &callback{
						ID: "callback", From: sender{ID: testOwner}, Message: message{Chat: chat{testOwner, "private"}},
					}}}
				} else {
					if p["offset"] != int64(9) || p["timeout"] != 25 || timeout != 40*time.Second {
						t.Fatalf("bad long poll: %v", p)
					}
					cancel()
				}
				return nil
			}}
			err := poll(ctx, bot, testOwner, func() error { return nil }, cursor, entries, callbacks, func(string) {})
			if !errors.Is(err, context.Canceled) || len(callbacks) != 1 || (len(entries) == 1) != tc.expected {
				t.Fatalf("poll: %v, messages %d, callbacks %d", err, len(entries), len(callbacks))
			}
			data, err := os.ReadFile(cursor)
			if tc.expected && (err != nil || string(data) != "7\n") || !tc.expected && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected cursor: %s, %v", data, err)
			}
		})
	}
}

func TestCursorExactIDRetentionAndListenerLock(t *testing.T) {
	dir := t.TempDir()
	cursor, lockPath := filepath.Join(dir, "last.id"), filepath.Join(dir, "listener.lock")
	claim := func(id int64, want bool) {
		t.Helper()
		got, err := cursorClaim(cursor, id)
		if err != nil || got != want {
			t.Fatalf("claim %d: %t, %v", id, got, err)
		}
	}
	claim(700, true)
	claim(700, false)
	claim(3, true)
	claim(3, false)
	old := time.Now().Add(-49 * time.Hour)
	if err := os.Chtimes(cursor, old, old); err != nil {
		t.Fatal(err)
	}
	claim(3, true)
	first, err := listenerLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer first()
	if release, err := listenerLock(lockPath); err == nil {
		release()
		t.Fatal("second listener acquired active lock")
	}
	first()
	second, err := listenerLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer second()
	first()
	if release, err := listenerLock(lockPath); err == nil {
		release()
		t.Fatal("old release unlocked a new listener")
	}
}
