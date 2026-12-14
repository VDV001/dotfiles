package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestDelivery(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		count  int
		ok     bool
	}{{200, `{"ok":true}`, 1, true}, {200, `{"ok":false}`, 1, false}, {400, "", 1, false}, {503, "", 4, false}} {
		n := 0
		c := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			n++
			if r.PostFormValue("chat_id") != "42" || r.PostFormValue("text") != "тест" {
				t.Fatal("form")
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		if deliver(c, "fake", "42", "тест", func(time.Duration) {}) != tc.ok || n != tc.count {
			t.Fatal(tc, n)
		}
	}
}
func TestOwner(t *testing.T) {
	for s, w := range map[string]string{`{"dmPolicy":"allowlist","allowFrom":[42,"42"]}`: "42", `{"dmPolicy":"allowlist","allowFrom":[42,43]}`: "", `{"allowFrom":["42"]}`: ""} {
		if owner([]byte(s)) != w {
			t.Fatal(s)
		}
	}
}
