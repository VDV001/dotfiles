package main

import (
	"context"
	"encoding/json/v2"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMigration(t *testing.T) {
	var h historyResult
	if err := json.Unmarshal([]byte(`{"data":[{"item":{"type":"reasoning","content":["internal"]}},{"item":{"type":"userMessage","content":[{"type":"text","text":"hello"}]}}]}`), &h); err != nil {
		t.Fatal(err)
	}
	if got, err := h.render(); err != nil || got != "Ты · hello" {
		t.Fatal(got, err)
	}
	wire, err := json.Marshal(requestBody(1, "remoteControl/status/read", nil))
	if err != nil || !strings.Contains(string(wire), `"params":null`) {
		t.Fatal(string(wire), err)
	}
	for _, status := range []int{401, 409} {
		ch := make(chan message, 2)
		m := photoMessage()
		calls := 0
		bot := fakeBot{handle: func(_ context.Context, _ time.Duration, _ string, _ params, result any) error {
			calls++
			if calls == 1 {
				*result.(*[]update) = []update{{ID: new(int64(5)), Message: &m}}
				return nil
			}
			return &telegramError{Code: status}
		}}
		err := pollOrdered(t.Context(), bot, testOwner, func() error { return nil }, filepath.Join(t.TempDir(), "cursor"), ch, nil, func(string) {})
		if err != nil || len(ch) != 2 || (<-ch).Photo == nil || (<-ch).pollErr == nil {
			t.Fatal(status, err)
		}
	}
}
