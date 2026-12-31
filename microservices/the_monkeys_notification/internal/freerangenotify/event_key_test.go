package freerangenotify

import (
	frn "github.com/the-monkeys/freerangenotify/sdk/go/freerangenotify"
	"go.uber.org/zap"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEventReplayHeaders(t *testing.T) {
	keys := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys <- r.Header.Get("Idempotency-Key")
		w.Write([]byte("{}"))
	}))
	defer server.Close()
	c := NewClient(server.URL, "test", zap.NewNop().Sugar())
	for _, ch := range []string{"in_app", "in_app", "sse", ""} {
		ctx := t.Context()
		if ch != "" {
			ctx = WithEventID(ctx, "same", ch)
		}
		if err := c.Send(ctx, frn.NotificationSendParams{UserID: "u", Channel: ch}); err != nil {
			t.Fatal(err)
		}
	}
	a, b, s, other := <-keys, <-keys, <-keys, <-keys
	if a != "monkeys-discussion-same-in_app" || a != b || s != "monkeys-discussion-same-sse" || other != "" {
		t.Fatal("incorrect event idempotency headers")
	}
}
