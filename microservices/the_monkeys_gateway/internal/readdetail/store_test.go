package readdetail

import (
	"context"
	"github.com/redis/go-redis/v9"
	"net/http/httptest"
	"testing"
	"time"
)

type testCache struct {
	redis.UniversalClient
	ttl time.Duration
	ip  string
}

func (f *testCache) SetNX(ctx context.Context, k string, v any, ttl time.Duration) *redis.BoolCmd {
	f.ttl = ttl
	f.ip = v.(string)
	return redis.NewBoolResult(true, nil)
}
func TestOnlyTrustedProxyMayForward(t *testing.T) {
	cache := new(testCache)
	store := New(cache, "10.0.0.0/24")
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "192.0.2.9:1412"
	r.Header.Add("X-Forwarded-For", "192.0.2.25, 2001:db8::8, 10.0.0.2")
	if err := store.Record(r, "r1-abc"); err != nil || cache.ttl != 24*time.Hour || cache.ip != "192.0.2.9" {
		t.Fatal("untrusted header or wrong expiry")
	}
	r.RemoteAddr = "10.0.0.1:443"
	if store.Address(r).String() != "2001:db8::8" {
		t.Fatal("wrong forwarding boundary")
	}
	r.Header.Set("X-Forwarded-For", "invalid")
	if store.Address(r).IsValid() {
		t.Fatal("accepted invalid proxy chain")
	}
}
