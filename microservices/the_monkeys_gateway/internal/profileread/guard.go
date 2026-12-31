// Package profileread limits retries of idempotent profile reads.
package profileread

import (
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"sync/atomic"
	"time"
)

// Guard is per RPC to keep a counts outage from blocking the profile.
type Guard struct {
	failures atomic.Uint32
	until    atomic.Int64
}

func Do[T any](ctx context.Context, guard *Guard, read func() (*T, error)) (*T, error) {
	if time.Now().UnixNano() < guard.until.Load() {
		return nil, status.Error(codes.Unavailable, "temporarily unavailable")
	}
	value, err := read()
	if status.Code(err) == codes.Unavailable {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
		value, err = read()
	}
	if status.Code(err) != codes.Unavailable {
		guard.failures.Store(0)
	} else if guard.failures.Add(1) >= 3 {
		guard.until.Store(time.Now().Add(time.Second).UnixNano())
		guard.failures.Store(0)
	}
	return value, err
}
