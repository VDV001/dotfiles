package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func approvalRPC(t *testing.T, method string, id any, p params) rpcMessage {
	t.Helper()
	p["threadId"] = "fixture-thread"
	payload, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	msg := rpcMessage{Method: method, Params: payload}
	if id != nil {
		msg.ID, err = json.Marshal(id)
		if err != nil {
			t.Fatal(err)
		}
	}
	return msg
}

func TestApprovalDetailsAndDecisions(t *testing.T) {
	for _, tc := range []struct {
		name, method string
		p            params
		changes      []params
		accept       bool
		choices      []string
	}{
		{"command", "item/commandExecution/requestApproval",
			params{"command": "echo fixture", "cwd": "/fixture", "availableDecisions": []any{"accept", params{"acceptWithExecpolicyAmendment": params{}}, "decline"}}, nil, true, []string{"accept", "decline"}},
		{"network", "item/commandExecution/requestApproval", params{"networkApprovalContext": params{"host": "example.invalid"}}, nil, true, []string{"accept", "decline", "cancel"}},
		{"stdin", "item/commandExecution/requestApproval", params{"command": "echo fixture", "kind": "writeStdin"}, nil, false, []string{"decline", "cancel"}},
		{"oversize", "item/commandExecution/requestApproval", params{"command": strings.Repeat("🧪", 2050)}, nil, false, []string{"decline", "cancel"}},
		{"hidden command", "item/commandExecution/requestApproval", params{}, nil, false, []string{"decline", "cancel"}},
		{"unknown allow decision", "item/commandExecution/requestApproval", params{"command": "echo fixture", "availableDecisions": []any{params{"acceptForSession": true}}}, nil, false, nil},
		{"file change", "item/fileChange/requestApproval", params{"itemId": "file"}, []params{{"path": "README", "diff": "+fixture"}}, true, []string{"accept", "decline", "cancel"}},
		{"missing diff", "item/fileChange/requestApproval", params{"itemId": "file"}, nil, false, []string{"decline", "cancel"}},
		{"permissions", "item/permissions/requestApproval", params{"permissions": params{"network": params{"enabled": true}, "fileSystem": nil}}, nil, true, []string{"accept", "decline"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := approvals{thread: "fixture-thread", owner: testOwner, verify: func() error { return nil },
				report: func(string) {}, items: make(map[string]jsontextValue), pending: make(map[string]approval)}
			var offers []params
			a.bot = fakeBot{handle: func(_ context.Context, timeout time.Duration, method string, p params, result any) error {
				if method != "sendMessage" || timeout != 5*time.Second || p["protect_content"] != true || p["chat_id"] != int64(testOwner) ||
					p["link_preview_options"].(params)["is_disabled"] != true {
					t.Fatalf("incorrect protected approval offer: %v", p)
				}
				if err := json.Unmarshal([]byte(`{"message_id":37}`), result); err != nil {
					t.Fatal(err)
				}
				offers = append(offers, p)
				return nil
			}}
			if tc.changes != nil {
				event := approvalRPC(t, "item/started", nil, params{"item": params{"type": "fileChange", "id": "file", "changes": []params{{"path": "README", "diff": "+old"}}}})
				if err := a.receive(t.Context(), event); err != nil {
					t.Fatal(err)
				}
				event = approvalRPC(t, "item/fileChange/patchUpdated", nil, params{"itemId": "file", "changes": tc.changes})
				if err := a.receive(t.Context(), event); err != nil {
					t.Fatal(err)
				}
			}
			event := approvalRPC(t, tc.method, "string-id", tc.p)
			if err := a.receive(t.Context(), event); err != nil {
				t.Fatal(err)
			}
			if len(offers) != 1 {
				t.Fatalf("expected one offer, got %d", len(offers))
			}
			p := offers[0]
			keyboard := p["reply_markup"].(params)["inline_keyboard"].([][]params)
			var choices []string
			for _, row := range keyboard {
				for _, button := range row {
					data := button["callback_data"].(string)
					parts := strings.Split(data, ":")
					if len(data) > 64 || len(parts) != 3 || parts[0] != "approval" || len(parts[1]) != 32 {
						t.Fatal("invalid Telegram callback token")
					}
					choices = append(choices, parts[2])
				}
			}
			if !slices.Equal(choices, tc.choices) || slices.Contains(choices, "accept") != tc.accept {
				t.Fatalf("offered %v, want %v", choices, tc.choices)
			}
			if tc.name == "file change" && !strings.Contains(p["text"].(string), "+fixture") {
				t.Fatal("updated diff missing")
			}
			if tc.name == "permissions" {
				for _, pending := range a.pending {
					response := pending.responses["accept"]
					want := `{"permissions":{"network":{"enabled":true}},"scope":"turn"}`
					got, _ := json.Marshal(response, json.Deterministic(true))
					if string(got) != want {
						t.Errorf("permission response: %s", got)
					}
				}
			}
			if len(tc.choices) > 0 {
				if err := a.receive(t.Context(), event); err != nil || len(offers) != 1 {
					t.Fatal("pending request was offered twice")
				}
			}
		})
	}
}

func TestApprovalCallbackOwnerMessageAndResolution(t *testing.T) {
	decisions := make(chan rpcMessage, 2)
	raw := localAppServer(t, func(ws *websocket.Conn) {
		defer ws.Close()
		msg, ok := receiveTestRPC(t, ws)
		if ok {
			decisions <- msg
		}
	})
	c, err := connectCodex(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	verifyErr := error(nil)
	var events []string
	var sentMessage int64 = 38
	bot := fakeBot{handle: func(_ context.Context, _ time.Duration, method string, p params, result any) error {
		switch method {
		case "sendMessage":
			if err := json.Unmarshal([]byte(`{"message_id":38}`), result); err != nil {
				t.Fatal(err)
			}
		case "editMessageReplyMarkup":
			if p["message_id"] != sentMessage || len(p["reply_markup"].(params)["inline_keyboard"].([][]params)) != 0 {
				t.Fatal("approval keyboard not removed")
			}
			events = append(events, method)
		case "answerCallbackQuery":
			events = append(events, p["text"].(string))
		default:
			t.Fatalf("unhandled method %q", method)
		}
		return nil
	}}
	a := approvals{codex: c, thread: "fixture-thread", owner: testOwner, bot: bot, verify: func() error { return verifyErr },
		report: func(string) {}, items: make(map[string]jsontextValue), pending: make(map[string]approval)}
	msg := approvalRPC(t, "item/commandExecution/requestApproval", 7, params{"command": "echo fixture"})
	if err := a.receive(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	var token string
	for key := range a.pending {
		token = key
	}
	if token == "" {
		t.Fatal("no pending approval")
	}
	cb := callback{ID: "query", From: sender{ID: testOwner + 1}, Message: message{ID: sentMessage, Chat: chat{testOwner, "private"}}, Data: "approval:" + token + ":accept"}
	if err := a.answer(t.Context(), cb); err != nil || len(events) != 0 {
		t.Fatal("foreign callback accessed the approval")
	}
	cb.From.ID = testOwner
	cb.Message.ID++
	if err := a.answer(t.Context(), cb); err != nil {
		t.Fatal(err)
	}
	cb.Message.ID = sentMessage
	verifyErr = errors.New("owner revoked")
	if err := a.answer(t.Context(), cb); !errors.Is(err, verifyErr) {
		t.Fatalf("revoked owner: %v", err)
	}
	verifyErr = nil
	if err := a.answer(t.Context(), cb); err != nil {
		t.Fatal(err)
	}
	if err := a.answer(t.Context(), cb); err != nil {
		t.Fatal(err)
	}
	resolved := approvalRPC(t, "serverRequest/resolved", nil, params{"requestId": 7})
	if err := a.receive(t.Context(), resolved); err != nil {
		t.Fatal(err)
	}
	if len(a.pending) != 0 {
		t.Fatal("resolved approval was retained")
	}
	want := []string{"Запрос уже закрыт или кнопка устарела.", "Решение отправлено в Codex.", "Запрос уже закрыт или кнопка устарела.", "editMessageReplyMarkup"}
	if !slices.Equal(events, want) {
		t.Fatalf("callback events: %v", events)
	}
	select {
	case decision := <-decisions:
		if string(decision.ID) != "7" || decision.Method != "" || string(decision.Result) != `{"decision":"accept"}` {
			t.Fatalf("wrong Codex decision: %+v", decision)
		}
	case <-time.After(time.Second):
		t.Fatal("no approval decision sent to Codex")
	}
}
