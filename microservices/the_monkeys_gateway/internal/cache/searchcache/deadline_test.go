package searchcache

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/config"
	"go.uber.org/zap"
)

func TestSilentRedisFallsThroughWithoutRetries(t *testing.T) {
	// The local socket accepts TCP handshakes but never answers Redis.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var cfg config.Config
	cfg.Redis.Host = ln.Addr().String()
	c := New(&cfg, zap.NewNop().Sugar())
	defer c.Close()
	if opts := c.rdb.Options(); !opts.ContextTimeoutEnabled || opts.MaxRetries != 0 {
		t.Fatal("Redis must honor request deadlines without retries")
	}
	for _, op := range []string{"get", "set"} {
		t.Run(op, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			started := time.Now()
			if op == "get" {
				if _, err := c.Get(ctx, "test"); !errors.Is(err, ErrCacheMiss) {
					t.Fatalf("expected miss, got %v", err)
				}
			} else {
				c.Set(ctx, "test", "value", time.Minute)
			}
			if elapsed := time.Since(started); elapsed >= 180*time.Millisecond {
				t.Errorf("slow cache %s took %s", op, elapsed)
			} else {
				t.Logf("silent cache %s returned in %s", op, elapsed)
			}
		})
	}
}
