package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

const (
	maxTelegramFile = 20_000_000
	// ponytail: a single image fits within 2.5 MB. Resize larger originals if
	// Telegram has no smaller variant and larger originals become necessary.
	maxImage           = 2_500_000
	networkUnavailable = "соединение недоступно"
)

type params = map[string]any

type attachment struct {
	ID     string `json:"file_id"`
	Size   int64  `json:"file_size"`
	Width  int64  `json:"width"`
	Height int64  `json:"height"`
	MIME   string `json:"mime_type"`
	Name   string `json:"file_name"`
}

type entity struct {
	Type   string `json:"type"`
	Offset *int   `json:"offset"`
	Length *int   `json:"length"`
	URL    string `json:"url"`
}

type chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type sender struct {
	ID  int64 `json:"id"`
	Bot bool  `json:"is_bot"`
}

type message struct {
	pollErr         error
	ID              int64          `json:"message_id"`
	Chat            chat           `json:"chat"`
	From            sender         `json:"from"`
	Text            *string        `json:"text"`
	Caption         string         `json:"caption"`
	Entities        []entity       `json:"entities"`
	CaptionEntities []entity       `json:"caption_entities"`
	Photo           []attachment   `json:"photo"`
	Document        *attachment    `json:"document"`
	Video           *attachment    `json:"video"`
	VideoNote       *attachment    `json:"video_note"`
	Animation       *attachment    `json:"animation"`
	Voice           *attachment    `json:"voice"`
	Original        *message       `json:"reply_to_message"`
	ForwardOrigin   map[string]any `json:"forward_origin"`
}

type callback struct {
	ID      string  `json:"id"`
	From    sender  `json:"from"`
	Message message `json:"message"`
	Data    string  `json:"data"`
}

type update struct {
	ID       *int64    `json:"update_id"`
	Message  *message  `json:"message"`
	Callback *callback `json:"callback_query"`
}

func ownerDM(chat chat, from sender, owner int64) bool {
	return chat.Type == "private" && owner > 0 && chat.ID == owner && from.ID == owner && !from.Bot
}

func (m message) images() []attachment {
	if len(m.Photo) != 0 {
		photos := slices.Clone(m.Photo)
		slices.SortStableFunc(photos, func(a, b attachment) int { return cmp.Compare(b.Width*b.Height, a.Width*a.Height) })
		return photos
	}
	if doc := m.Document; doc != nil && slices.Contains([]string{"image/jpeg", "image/png", "image/webp"}, doc.MIME) {
		return []attachment{*doc}
	}
	return nil
}

func (m message) video() *attachment {
	if inline := cmp.Or(m.Video, m.VideoNote, m.Animation); inline != nil {
		return inline
	}
	doc := m.Document
	if doc == nil {
		return nil
	}
	kind := doc.MIME
	if kind == "" || kind == "application/octet-stream" {
		ext := strings.ToLower(filepath.Ext(doc.Name))
		switch ext {
		case ".ts", ".mts", ".m2ts", ".mkv", ".mov", ".avi", ".flv", ".webm", ".mp4", ".3gp", ".mpeg", ".mpg", ".m4v", ".wmv", ".ogv", ".mxf", ".asf", ".rm", ".rmvb", ".vob", ".f4v", ".m1v", ".m2v", ".3g2", ".divx":
			return doc
		}
		kind = mime.TypeByExtension(ext)
	}
	if strings.HasPrefix(kind, "video/") || kind == "image/gif" || kind == "application/mxf" {
		return doc
	}
	return nil
}

func (m message) body() string {
	text, entities := m.Caption, m.CaptionEntities
	if m.Text != nil {
		text, entities = *m.Text, m.Entities
	}
	if len(entities) == 0 {
		return text
	}
	units := utf16.Encode([]rune(text))
	var links []string
	seen := make(map[string]bool)
	for _, link := range entities {
		if link.Type != "text_link" || seen[link.URL] || strings.ContainsFunc(link.URL, func(r rune) bool { return unicode.IsSpace(r) || r < 32 }) || link.Offset == nil || link.Length == nil {
			continue
		}
		u, err := url.Parse(link.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			continue
		}
		start, length := *link.Offset, *link.Length
		label := ""
		if start >= 0 && start < len(units) && length > 0 && length <= len(units)-start {
			end := start + length
			if units[start] >= 0xDC00 && units[start] <= 0xDFFF || units[end-1] >= 0xD800 && units[end-1] <= 0xDBFF {
				continue
			}
			label = strings.Join(strings.Fields(string(utf16.Decode(units[start:end]))), " ")
		}
		seen[link.URL] = true
		switch {
		case label == "":
			links = append(links, link.URL)
		case label != link.URL:
			links = append(links, label+": "+link.URL)
		}
	}
	if len(links) != 0 {
		text += "\n\nСсылки из Telegram:\n" + strings.Join(links, "\n")
	}
	return text
}

func (m message) hasContent() bool {
	return m.Text != nil && *m.Text != "" || m.Caption != "" || m.Voice != nil || len(m.images()) > 0 || m.video() != nil
}

type telegramError struct {
	Code       int
	Detail     string
	RetryAfter int
}

func (e *telegramError) Error() string {
	if e.Detail != "" {
		return "Telegram API: " + e.Detail
	}
	return fmt.Sprintf("Telegram API: %d", e.Code)
}

var errFileTooLarge = errors.New("превышен лимит скачивания")

type telegramAPI interface {
	call(context.Context, time.Duration, string, params, any) error
	download(context.Context, attachment, int64) ([]byte, error)
}

type telegram struct {
	token  string
	client *http.Client
}

func newTelegram(token string) *telegram {
	return &telegram{token: token, client: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type telegramResponse struct {
	OK         bool          `json:"ok"`
	Result     jsontextValue `json:"result"`
	Code       int           `json:"error_code"`
	Parameters struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

func (t *telegram) open(ctx context.Context, endpoint string, data []byte) (*http.Response, error) {
	method := http.MethodGet
	if data != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://api.telegram.org/"+endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, &telegramError{Detail: networkUnavailable}
	}
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, &telegramError{Detail: networkUnavailable}
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	apiErr := &telegramError{Code: resp.StatusCode}
	if resp.StatusCode == 429 {
		var payload telegramResponse
		if json.UnmarshalRead(io.LimitReader(resp.Body, 64<<10), &payload) == nil {
			apiErr.RetryAfter = payload.Parameters.RetryAfter
		}
	}
	return nil, apiErr
}

func (t *telegram) call(ctx context.Context, timeout time.Duration, method string, values params, result any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	payload, err := json.Marshal(values)
	if err != nil {
		return &telegramError{Detail: "некорректный запрос"}
	}
	resp, err := t.open(ctx, "bot"+t.token+"/"+method, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20+1))
	if err != nil {
		return &telegramError{Detail: networkUnavailable}
	}
	var answer telegramResponse
	if len(data) > 32<<20 || json.Unmarshal(data, &answer) != nil {
		return &telegramError{Detail: "некорректный ответ"}
	}
	if !answer.OK {
		if answer.Code == 0 {
			return &telegramError{Detail: "ошибка ответа"}
		}
		return &telegramError{Code: answer.Code, RetryAfter: answer.Parameters.RetryAfter}
	}
	if len(answer.Result) == 0 || result != nil && json.Unmarshal(answer.Result, result) != nil {
		return &telegramError{Detail: "некорректный ответ"}
	}
	return nil
}

func (t *telegram) download(ctx context.Context, file attachment, limit int64) ([]byte, error) {
	if file.Size > limit {
		return nil, errFileTooLarge
	}
	var meta struct {
		Size int64  `json:"file_size"`
		Path string `json:"file_path"`
	}
	if err := t.call(ctx, 15*time.Second, "getFile", params{"file_id": file.ID}, &meta); err != nil {
		return nil, err
	}
	size := cmp.Or(meta.Size, file.Size)
	if size > limit {
		return nil, errFileTooLarge
	}
	if meta.Path == "" {
		return nil, &telegramError{Detail: "Telegram не вернул путь к вложению"}
	}
	path := (&url.URL{Path: "/" + meta.Path}).EscapedPath()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	resp, err := t.open(ctx, "file/bot"+t.token+path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	size = max(size, resp.ContentLength)
	if size > limit {
		return nil, errFileTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) < size {
		return nil, &telegramError{Detail: networkUnavailable}
	}
	if int64(len(data)) > limit {
		return nil, errFileTooLarge
	}
	return data, nil
}

func wait(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func reply(ctx context.Context, bot telegramAPI, m message, text string, protect bool, verify func() error) error {
	runes := []rune(text)
	for start := 0; start < len(runes); start += 2000 {
		values := params{"chat_id": m.Chat.ID, "text": string(runes[start:min(start+2000, len(runes))]),
			"reply_parameters": params{"message_id": m.ID, "allow_sending_without_reply": true}}
		if protect {
			values["protect_content"] = true
		}
		if err := verify(); err != nil {
			return err
		}
		err := bot.call(ctx, 15*time.Second, "sendMessage", values, nil)
		if apiErr, ok := errors.AsType[*telegramError](err); ok && apiErr.Code == 429 && apiErr.RetryAfter > 0 && apiErr.RetryAfter <= 60 {
			if !wait(ctx, time.Duration(apiErr.RetryAfter)*time.Second) {
				return ctx.Err()
			}
			if err := verify(); err != nil {
				return err
			}
			err = bot.call(ctx, 15*time.Second, "sendMessage", values, nil)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
