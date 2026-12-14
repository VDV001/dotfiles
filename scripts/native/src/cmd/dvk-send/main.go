package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

func owner(b []byte) string {
	var a struct {
		Policy string           `json:"dmPolicy"`
		IDs    []jsontext.Value `json:"allowFrom"`
	}
	if json.Unmarshal(b, &a) != nil || a.Policy != "allowlist" {
		return ""
	}
	id := ""
	for _, v := range a.IDs {
		s := strings.Trim(string(v), "\"")
		if !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(s) || id != "" && id != s {
			return ""
		}
		id = s
	}
	return id
}
func deliver(c *http.Client, token, id, msg string, pause func(time.Duration)) bool {
	form := url.Values{"text": {msg}, "chat_id": {id}, "parse_mode": {"HTML"}, "disable_web_page_preview": {"true"}}
	for i := range 4 {
		if i > 0 {
			pause(5 * time.Second << (i - 1))
		}
		r, err := c.PostForm("https://api.telegram.org/bot"+token+"/sendMessage", form)
		if err != nil {
			continue
		}
		var reply struct {
			OK bool `json:"ok"`
		}
		err = json.UnmarshalRead(io.LimitReader(r.Body, 1<<20), &reply)
		r.Body.Close()
		if r.StatusCode == 200 {
			return err == nil && reply.OK
		}
		if r.StatusCode < 500 && r.StatusCode != 429 {
			return false
		}
	}
	return false
}
func fail(s string) { fmt.Fprintln(os.Stderr, "FAIL:", s); os.Exit(1) }
func main() {
	file := flag.String("file", "", "JSON карточек")
	text := flag.String("text", "", "текст")
	chat := flag.String("chat", "", "ID владельца")
	dry := flag.Bool("dry-run", false, "показать без отправки")
	flag.Parse()
	if (*file == "") == (*text == "") || flag.NArg() != 0 {
		fail("укажите --text или --file")
	}
	messages := []string{*text}
	if *file != "" {
		var p struct {
			Header string           `json:"header"`
			Date   string           `json:"date"`
			Cards  []jsontext.Value `json:"cards"`
		}
		b, e := os.ReadFile(*file)
		if e != nil || json.Unmarshal(b, &p) != nil {
			fail("не удалось прочесть карточки")
		}
		if p.Header == "" {
			p.Header = "🗞 Дайджест " + p.Date
		}
		messages[0] = p.Header
		for _, v := range p.Cards {
			var card struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(v, &card) != nil && json.Unmarshal(v, &card.Text) != nil || card.Text == "" {
				fail("пустая или повреждённая карточка")
			}
			messages = append(messages, card.Text)
		}
		messages = append(messages, "⚖️ Жду фидбэк: ответь «добавь #id» (KEEP) или «скип #id» в этом чате - живая сессия добавит в KB.")
	}
	if *dry {
		for _, s := range messages {
			fmt.Println("---8<--- (dry-run) ---\n" + s + "\n--->8---")
		}
		return
	}
	dir := os.Getenv("TELEGRAM_STATE_DIR")
	if dir == "" {
		h, e := os.UserHomeDir()
		if e != nil {
			fail("нет HOME")
		}
		dir = filepath.Join(h, ".claude/channels/telegram")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "access.json"))
	id := owner(b)
	if id == "" || *chat != "" && *chat != id {
		fail("проверьте единственного получателя в access.json")
	}
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		env, _ := os.ReadFile(filepath.Join(dir, ".env"))
		for line := range strings.SplitSeq(string(env), "\n") {
			k, v, _ := strings.Cut(line, "=")
			if strings.TrimSpace(k) == "TELEGRAM_BOT_TOKEN" {
				token = strings.Trim(strings.TrimSpace(v), "\"'")
				break
			}
		}
	}
	if !regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`).MatchString(token) {
		fail("проверьте настройки бота")
	}
	c := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	sent := 0
	for i, msg := range messages {
		if i > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		if deliver(c, token, id, msg, time.Sleep) {
			sent++
		}
	}
	if sent != len(messages) {
		fail(fmt.Sprintf("доставлено %d из %d", sent, len(messages)))
	}
	fmt.Println("ok")
}
