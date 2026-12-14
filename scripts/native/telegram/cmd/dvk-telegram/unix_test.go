package main

import (
	"golang.org/x/net/websocket"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Run on the host as a separate acceptance check, outside the Nix build sandbox.
func TestUnixTransport(t *testing.T) {
	if os.Getenv("DVK_TEST_UNIX") != "1" {
		t.Skip("set DVK_TEST_UNIX=1 to exercise the local Unix socket")
	}
	address := filepath.Join(shortTemp(t), "app.sock")
	l, err := net.Listen("unix", address)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{ReadHeaderTimeout: time.Second, Handler: websocket.Server{
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler: func(ws *websocket.Conn) {
			defer ws.Close()
			m, ok := receiveTestRPC(t, ws)
			if ok {
				sendTestRPC(t, ws, params{"id": m.ID, "result": params{"data": []any{}}})
			}
		},
	}}
	done := make(chan struct{})
	go func() { defer close(done); s.Serve(l) }()
	defer func() { s.Close(); <-done }()
	c, err := dialCodex(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	if _, err := c.history(t.Context(), "fixture"); err != nil {
		t.Fatal(err)
	}
}
