package main

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"uuid"
)

type approval struct {
	requestID jsontextValue
	messageID int64
	responses map[string]params
}

type approvals struct {
	codex   *codex
	thread  string
	bot     telegramAPI
	owner   int64
	verify  func() error
	report  reportFunc
	items   map[string]jsontextValue
	pending map[string]approval
}

func (a *approvals) receive(ctx context.Context, msg rpcMessage) error {
	if len(msg.Params) == 0 {
		return nil
	}
	var event struct {
		ThreadID string `json:"threadId"`
		Item     struct {
			Type    string        `json:"type"`
			ID      string        `json:"id"`
			Changes jsontextValue `json:"changes"`
		} `json:"item"`
		ItemID    string        `json:"itemId"`
		Changes   jsontextValue `json:"changes"`
		RequestID jsontextValue `json:"requestId"`
	}
	if json.Unmarshal(msg.Params, &event) != nil || event.ThreadID != a.thread {
		return nil
	}
	switch msg.Method {
	case "item/started":
		if event.Item.Type == "fileChange" {
			a.items[event.Item.ID] = event.Item.Changes
		}
	case "item/completed":
		if event.Item.Type == "fileChange" {
			delete(a.items, event.Item.ID)
		}
	case "turn/completed":
		clear(a.items)
	case "item/fileChange/patchUpdated":
		a.items[event.ItemID] = event.Changes
	case "serverRequest/resolved":
		for token, pending := range a.pending {
			if bytes.Equal(pending.requestID, event.RequestID) {
				delete(a.pending, token)
				if err := a.telegram(ctx, "editMessageReplyMarkup", params{"chat_id": a.owner, "message_id": pending.messageID,
					"reply_markup": params{"inline_keyboard": [][]params{}}}, nil); err != nil {
					return err
				}
			}
		}
	default:
		if len(msg.ID) != 0 {
			return a.offer(ctx, msg, event.ItemID)
		}
	}
	return nil
}

func (a *approvals) offer(ctx context.Context, msg rpcMessage, itemID string) error {
	for existing := range maps.Values(a.pending) {
		if bytes.Equal(existing.requestID, msg.ID) {
			return nil
		}
	}
	var values map[string]jsontextValue
	if json.Unmarshal(msg.Params, &values) != nil {
		return nil
	}
	responses := map[string]params{"accept": {"decision": "accept"}, "decline": {"decision": "decline"}, "cancel": {"decision": "cancel"}}
	details := make(map[string]jsontextValue)
	var title string
	canAccept := true
	switch msg.Method {
	case "item/commandExecution/requestApproval":
		title = "Codex запрашивает разрешение на команду"
		for _, key := range []string{"command", "cwd", "environmentId", "networkApprovalContext", "additionalPermissions"} {
			details[key] = values[key]
		}
		kind := "command"
		if raw := values["kind"]; len(raw) > 0 && json.Unmarshal(raw, &kind) != nil {
			kind = ""
		}
		canAccept = (kind == "command" || kind == "humanCommand") && (truthy(values["command"]) || truthy(values["networkApprovalContext"]))
		if kind == "writeStdin" {
			title = "Codex запрашивает разрешение на ввод в терминал"
		}
		if available := values["availableDecisions"]; len(available) > 0 && string(available) != "null" {
			// Object decisions carry extra data. Offer only the simple decisions
			// represented by the Telegram buttons.
			var decisions []jsontextValue
			if json.Unmarshal(available, &decisions) != nil {
				clear(responses)
			}
			maps.DeleteFunc(responses, func(key string, _ params) bool {
				return !slices.ContainsFunc(decisions, func(raw jsontextValue) bool {
					var decision string
					return json.Unmarshal(raw, &decision) == nil && decision == key
				})
			})
		}
	case "item/fileChange/requestApproval":
		title = "Codex запрашивает разрешение изменить файлы"
		details["changes"], details["grantRoot"] = a.items[itemID], values["grantRoot"]
		var changes []jsontextValue
		canAccept = json.Unmarshal(details["changes"], &changes) == nil && len(changes) > 0
	case "item/permissions/requestApproval":
		title = "Codex запрашивает дополнительные разрешения на текущий ход"
		var requested map[string]jsontextValue
		canAccept = json.Unmarshal(values["permissions"], &requested) == nil && requested != nil
		maps.DeleteFunc(requested, func(_ string, value jsontextValue) bool { return string(value) == "null" })
		for _, key := range []string{"cwd", "environmentId", "permissions"} {
			details[key] = values[key]
		}
		responses = map[string]params{
			"accept":  {"permissions": requested, "scope": "turn"},
			"decline": {"permissions": params{}, "scope": "turn"},
		}
	default:
		return nil
	}
	maps.DeleteFunc(details, func(_ string, value jsontextValue) bool { return len(value) == 0 || string(value) == "null" })
	data, err := json.Marshal(details, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		canAccept = false
	}
	body := title + "\n\n" + string(data)
	if raw := values["reason"]; len(raw) > 0 && string(raw) != "null" {
		var reason string
		if json.Unmarshal(raw, &reason) != nil {
			canAccept = false
		}
		if reason != "" {
			body += "\n\nПричина из Codex\n" + reason
		}
	}
	length := 0
	for _, r := range body {
		length += utf16.RuneLen(r)
	}
	if !canAccept || length > 4000 {
		delete(responses, "accept")
		body = title + "\n\nПолные детали запроса доступны в Terminal."
	}
	token := strings.ReplaceAll(uuid.NewV4().String(), "-", "")
	labels := map[string]string{"accept": "Разрешить один раз", "decline": "Отклонить", "cancel": "Прервать"}
	var buttons []params
	for _, key := range []string{"accept", "decline", "cancel"} {
		if responses[key] != nil {
			buttons = append(buttons, params{"text": labels[key], "callback_data": "approval:" + token + ":" + key})
		}
	}
	keyboard := [][]params{}
	if len(buttons) > 0 {
		keyboard = append(keyboard, buttons)
	}
	var sent struct {
		ID int64 `json:"message_id"`
	}
	if err := a.telegram(ctx, "sendMessage", params{"chat_id": a.owner, "text": body, "protect_content": true,
		"link_preview_options": params{"is_disabled": true}, "reply_markup": params{"inline_keyboard": keyboard}}, &sent); err != nil {
		return err
	}
	if sent.ID > 0 && len(buttons) > 0 {
		a.pending[token] = approval{msg.ID, sent.ID, responses}
	}
	return nil
}

func truthy(raw jsontextValue) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case float64:
		return v != 0
	case map[string]any:
		return len(v) > 0
	case []any:
		return len(v) > 0
	default:
		return false
	}
}

func (a *approvals) answer(ctx context.Context, cb callback) error {
	if !ownerDM(cb.Message.Chat, cb.From, a.owner) {
		return nil
	}
	prefix, data, _ := strings.Cut(cb.Data, ":")
	if prefix != "approval" {
		return nil
	}
	token, decision, ok := strings.Cut(data, ":")
	pending := a.pending[token]
	text := "Запрос уже закрыт или кнопка устарела."
	if ok && pending.responses[decision] != nil && cb.Message.ID == pending.messageID {
		if err := a.verify(); err != nil {
			return err
		}
		if err := a.codex.send(ctx, params{"id": pending.requestID, "result": pending.responses[decision]}); err != nil {
			return err
		}
		clear(pending.responses)
		text = "Решение отправлено в Codex."
	}
	return a.telegram(ctx, "answerCallbackQuery", params{"callback_query_id": cb.ID, "text": text}, nil)
}

func (a *approvals) telegram(ctx context.Context, method string, values params, result any) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := a.verify(); err != nil {
		return err
	}
	if err := a.bot.call(ctx, 5*time.Second, method, values, result); err != nil && ctx.Err() == nil {
		a.report(method + ": " + err.Error())
	}
	return ctx.Err()
}

func approvalSession(ctx context.Context, address, directory, thread string, bot telegramAPI, owner int64,
	verify func() error, callbacks <-chan callback, report reportFunc) error {
	c, err := dialCodex(ctx, address)
	if err != nil {
		return err
	}
	defer c.close()
	a := approvals{codex: c, thread: thread, bot: bot, owner: owner, verify: verify, report: report,
		items: make(map[string]jsontextValue), pending: make(map[string]approval)}
	c.onNotice = func(msg rpcMessage) error { return a.receive(ctx, msg) }
	id, err := c.start(ctx, directory, thread, true, false)
	if err != nil {
		return err
	}
	if id != thread {
		return &codexRequestError{"Codex возобновил другой диалог для подтверждений."}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-c.inbox:
			if _, err := c.received(ctx, msg, ok); err != nil {
				return err
			}
		case cb, ok := <-callbacks:
			if !ok {
				return ctx.Err()
			}
			if err := a.answer(ctx, cb); err != nil {
				return err
			}
		}
	}
}
