package main

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"golang.org/x/net/websocket"
)

type jsontextValue = jsontext.Value

const rpcTimeout = 30 * time.Second

type rpcMessage struct {
	ID     jsontextValue `json:"id,omitempty"`
	Method string        `json:"method,omitempty"`
	Params jsontextValue `json:"params,omitempty"`
	Result jsontextValue `json:"result,omitempty"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type codexRequestError struct{ message string }

func (e *codexRequestError) Error() string { return e.message }

type codex struct {
	conn       *websocket.Conn
	inbox      chan rpcMessage
	receiveErr error // Published by closing inbox.
	nextID     uint64
	onNotice   func(rpcMessage) error
	close      func()
}

// Codex's Unix WebSocket client does not send an Origin header. x/net adds
// one unconditionally, so preserve the native handshake on this local socket.
type unixHandshake struct {
	net.Conn
	upgrading bool
}

func (u *unixHandshake) Write(p []byte) (int, error) {
	if !u.upgrading {
		return u.Conn.Write(p)
	}
	originalSize := len(p)
	p = bytes.Replace(p, []byte("\r\nOrigin: http://localhost\r\n"), []byte("\r\n"), 1)
	if _, err := u.Conn.Write(p); err != nil {
		return 0, err
	}
	return originalSize, nil
}

func dialCodex(ctx context.Context, address string) (*codex, error) {
	ctxHandshake, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := (&net.Dialer{}).DialContext(ctxHandshake, "unix", address)
	if err != nil {
		return nil, fmt.Errorf("не удалось подключиться к сокету Codex: %w", err)
	}
	return connectCodex(ctx, raw)
}

func connectCodex(ctx context.Context, raw net.Conn) (*codex, error) {
	ctxHandshake, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw.SetDeadline(time.Now().Add(15 * time.Second))
	stopHandshake := context.AfterFunc(ctxHandshake, func() { raw.Close() })
	config, err := websocket.NewConfig("ws://localhost/", "http://localhost")
	if err != nil {
		stopHandshake()
		raw.Close()
		return nil, err
	}
	stream := &unixHandshake{Conn: raw, upgrading: true}
	conn, err := websocket.NewClient(config, stream)
	stopHandshake()
	if err != nil || ctxHandshake.Err() != nil {
		raw.Close()
		return nil, errors.New("не удалось согласовать WebSocket с Codex app-server")
	}
	stream.upgrading = false
	raw.SetDeadline(time.Time{})
	inbox := make(chan rpcMessage, 32)
	readerCtx, stopReader := context.WithCancel(ctx)
	done := make(chan struct{})
	c := &codex{conn: conn, inbox: inbox}
	stopClose := context.AfterFunc(readerCtx, func() { raw.Close() })
	c.close = sync.OnceFunc(func() {
		stopReader()
		stopClose()
		raw.Close()
		<-done
	})
	go func() {
		defer close(done)
		defer close(inbox)
		// Decode a stream of JSON objects so fragmented WebSocket messages
		// work as well. Refill the limit only after consuming a complete value.
		const maxMessage = 32 << 20
		input := &io.LimitedReader{R: conn, N: maxMessage}
		decoder := jsontext.NewDecoder(input)
		var previous int64
		for {
			data, err := decoder.ReadValue()
			if err != nil {
				c.receiveErr = errors.New("соединение с Codex app-server закрыто или получено некорректное сообщение")
				return
			}
			offset := decoder.InputOffset()
			input.N += offset - previous
			previous = offset
			var msg rpcMessage
			if json.Unmarshal(data, &msg) != nil {
				c.receiveErr = errors.New("некорректное сообщение Codex app-server")
				return
			}
			select {
			case inbox <- msg:
			case <-readerCtx.Done():
				return
			}
		}
	}()
	return c, nil
}

func (c *codex) send(ctx context.Context, msg any) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return errors.New("не удалось подготовить сообщение для Codex app-server")
	}
	deadline := time.Now().Add(rpcTimeout)
	if limit, ok := ctx.Deadline(); ok {
		if limit.Before(deadline) {
			deadline = limit
		}
	}
	c.conn.SetWriteDeadline(deadline)
	if websocket.Message.Send(c.conn, string(data)) != nil {
		return errors.New("не удалось отправить сообщение Codex app-server")
	}
	return nil
}

func (c *codex) received(ctx context.Context, msg rpcMessage, ok bool) (rpcMessage, error) {
	if ctx.Err() != nil {
		return rpcMessage{}, ctx.Err()
	}
	if !ok {
		if c.receiveErr != nil {
			return rpcMessage{}, c.receiveErr
		}
		return rpcMessage{}, errors.New("соединение с Codex app-server закрыто")
	}
	if c.onNotice != nil {
		if err := c.onNotice(msg); err != nil {
			return rpcMessage{}, err
		}
	}
	return msg, nil
}

func (c *codex) receive(ctx context.Context) (rpcMessage, error) {
	select {
	case <-ctx.Done():
		return rpcMessage{}, ctx.Err()
	case msg, ok := <-c.inbox:
		return c.received(ctx, msg, ok)
	}
}

func requestBody(id uint64, method string, values any) params {
	return params{"id": id, "method": method, "params": values}
}

func (c *codex) request(ctx context.Context, method string, values any, result any, notice func(rpcMessage)) error {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	c.nextID++
	id, _ := json.Marshal(c.nextID)
	if err := c.send(ctx, requestBody(c.nextID, method, values)); err != nil {
		return err
	}
	for {
		msg, err := c.receive(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			return &codexRequestError{fmt.Sprintf("Codex %s: истекло время ожидания ответа app-server.", method)}
		}
		if err != nil {
			return err
		}
		if msg.Method == "" && bytes.Equal(msg.ID, id) {
			if msg.Error != nil {
				detail := msg.Error.Message
				if detail == "" {
					detail = "ошибка"
				}
				return &codexRequestError{fmt.Sprintf("Codex %s: %s", method, detail)}
			}
			if len(msg.Result) == 0 || result != nil && json.Unmarshal(msg.Result, result) != nil {
				return &codexRequestError{fmt.Sprintf("Codex %s: некорректный результат app-server.", method)}
			}
			return nil
		}
		if notice != nil {
			notice(msg)
		}
	}
}

func (c *codex) start(ctx context.Context, directory, resume string, approvals, shared bool) (string, error) {
	if err := c.request(ctx, "initialize", params{
		"clientInfo":   params{"name": "codex-terminal-telegram", "version": "2.0.0"},
		"capabilities": params{"experimentalApi": true, "requiredHumanApproval": approvals},
	}, nil, nil); err != nil {
		return "", err
	}
	if err := c.send(ctx, params{"method": "initialized"}); err != nil {
		return "", err
	}
	values := params{"cwd": directory}
	if shared {
		var status struct {
			Status string `json:"status"`
		}
		if err := c.request(ctx, "remoteControl/status/read", nil, &status, nil); err != nil {
			return "", err
		}
		if status.Status != "connected" {
			return "", &codexRequestError{"Remote Control общего сервера не подключён. Проверь codex remote-control start и подключение телефона."}
		}
		if resume != "" {
			clear(values)
		}
	} else {
		values["approvalsReviewer"] = "user"
	}
	var result struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		Reviewer jsontextValue `json:"approvalsReviewer"`
	}
	method := "thread/start"
	if resume != "" {
		method = "thread/resume"
		values["threadId"], values["excludeTurns"] = resume, true
	}
	if err := c.request(ctx, method, values, &result, nil); err != nil {
		return "", err
	}
	thread := result.Thread.ID
	if thread == "" {
		return "", &codexRequestError{"Codex не вернул ID диалога."}
	}
	if !shared && len(result.Reviewer) != 0 && string(result.Reviewer) != `"user"` {
		return "", &codexRequestError{"Codex не применил ручное подтверждение для этого диалога."}
	}
	if resume == "" {
		name := "Codex Telegram"
		if shared {
			name = "Codex All · " + filepath.Base(directory)
		}
		if err := c.request(ctx, "thread/name/set", params{"threadId": thread, "name": name}, nil, nil); err != nil {
			return "", err
		}
	}
	return thread, nil
}

type itemEvent struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	Item     struct {
		Type     string  `json:"type"`
		ClientID string  `json:"clientId"`
		Phase    *string `json:"phase"`
		Text     string  `json:"text"`
	} `json:"item"`
	Turn struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"turn"`
}

func (c *codex) turn(ctx context.Context, thread string, inputs []input) (string, error) {
	id := uuid.NewV4().String()
	var turnID string
	var final, plain []string
	var done bool
	var answerErr error
	handle := func(msg rpcMessage) {
		if done {
			return
		}
		switch msg.Method {
		case "item/started", "item/completed", "turn/completed":
		default:
			return
		}
		var event itemEvent
		if json.Unmarshal(msg.Params, &event) != nil || event.ThreadID != thread {
			return
		}
		switch msg.Method {
		case "item/started":
			if turnID == "" && event.Item.Type == "userMessage" && event.Item.ClientID == id {
				turnID = event.TurnID
			}
		case "item/completed":
			if turnID != "" && event.TurnID == turnID && event.Item.Type == "agentMessage" && event.Item.Text != "" {
				switch {
				case event.Item.Phase == nil:
					plain = append(plain, event.Item.Text)
				case *event.Item.Phase == "final_answer" || *event.Item.Phase == "partial_answer":
					final = append(final, event.Item.Text)
				}
			}
		case "turn/completed":
			if turnID == "" || event.Turn.ID != turnID {
				return
			}
			done = true
			if event.Turn.Status != "completed" {
				answerErr = &codexRequestError{strings.TrimSpace(fmt.Sprintf("Ответ Codex не завершён (%s). %s", event.Turn.Status, event.Turn.Error.Message))}
			}
		}
	}
	if err := c.request(ctx, "thread/queue/add", params{"threadId": thread, "clientUserMessageId": id, "input": inputs}, nil, handle); err != nil {
		return "", err
	}
	for !done {
		msg, err := c.receive(ctx)
		if err != nil {
			return "", err
		}
		handle(msg)
	}
	if answerErr != nil {
		return "", answerErr
	}
	if len(final) == 0 {
		final = plain
	}
	if len(final) == 0 {
		return "Codex завершил задачу без текстового ответа.", nil
	}
	return strings.Join(final, "\n\n"), nil
}

type historyResult struct {
	Data []struct {
		Item struct {
			Type    string         `json:"type"`
			Phase   string         `json:"phase"`
			Text    string         `json:"text"`
			Content jsontext.Value `json:"content"`
		} `json:"item"`
	} `json:"data"`
}

func (c *codex) history(ctx context.Context, thread string) (string, error) {
	var result historyResult
	if err := c.request(ctx, "thread/items/list", params{"threadId": thread, "sortDirection": "desc", "limit": 30}, &result, nil); err != nil {
		return "", err
	}
	return result.render()
}
func (result historyResult) render() (string, error) {
	var messages []string
	for _, entry := range result.Data {
		item := entry.Item
		var label, text string
		switch {
		case item.Type == "userMessage":
			label = "Ты"
			var parts []string
			var content []input
			if len(item.Content) > 0 {
				if err := json.Unmarshal(item.Content, &content); err != nil {
					return "", err
				}
			}
			for _, part := range content {
				switch part.Type {
				case "text":
					parts = append(parts, part.Text)
				case "image", "localImage":
					parts = append(parts, "[фото]")
				}
			}
			text = strings.Join(parts, "\n")
		case item.Type == "agentMessage" && item.Phase != "commentary":
			label, text = "Codex", item.Text
		}
		if strings.TrimSpace(text) != "" {
			if runes := []rune(text); len(runes) > 1000 {
				text = string(runes[:999]) + "…"
			}
			messages = append(messages, label+" · "+text)
			if len(messages) == 6 {
				break
			}
		}
	}
	if len(messages) == 0 {
		return "В недавней истории нет текстовых сообщений.", nil
	}
	slices.Reverse(messages)
	return strings.Join(messages, "\n\n"), nil
}
