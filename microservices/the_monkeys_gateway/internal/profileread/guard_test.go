package profileread

import (
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
	"testing/synctest"
	"time"
)

func TestGuard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g Guard
		calls := 0
		read := func() (*int, error) { calls++; return nil, status.Error(codes.Unavailable, "offline") }
		for range 4 {
			Do(t.Context(), &g, read)
		}
		if calls != 6 {
			t.Fatal(calls)
		}
		time.Sleep(time.Second)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Do(ctx, &g, read); err != context.Canceled || calls != 7 {
			t.Fatal(err, calls)
		}
	})
}
