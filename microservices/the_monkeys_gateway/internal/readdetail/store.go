// Package readdetail keeps opted-in addresses out of the broker and search index.
package readdetail

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const key = "staff:read-ip:"

type Store struct {
	cache   redis.UniversalClient
	proxies []netip.Prefix
}

func New(cache redis.UniversalClient, cidrs string) *Store {
	s := &Store{cache: cache}
	for _, item := range strings.Split(cidrs, ",") {
		if p, err := netip.ParsePrefix(strings.TrimSpace(item)); err == nil && p.Bits() > 0 {
			s.proxies = append(s.proxies, p)
		}
	}
	return s
}

func (s *Store) trusted(ip netip.Addr) bool {
	for _, prefix := range s.proxies {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// Address uses the same trusted peer boundary for aggregate and staff diagnostics.
// Walk right to left so a supplied prefix cannot impersonate another reader.
func (s *Store) Address(r *http.Request) netip.Addr {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	ip := peer.Addr().Unmap()
	if s == nil || !s.trusted(ip) {
		return ip
	}
	chain := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(chain) - 1; i >= 0 && s.trusted(ip); i-- {
		next, err := netip.ParseAddr(strings.TrimSpace(chain[i]))
		if err != nil || next.Zone() != "" {
			return netip.Addr{}
		}
		ip = next.Unmap()
	}
	return ip
}

func (s *Store) Record(r *http.Request, session string) error {
	if s == nil || s.cache == nil || session == "" {
		return nil
	}
	addr := s.Address(r)
	if !addr.IsValid() {
		return nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Millisecond)
	defer cancel()
	// A replay within a read window must not replace the address or renew the TTL.
	return s.cache.SetNX(ctx, key+session, addr.String(), 24*time.Hour).Err()
}

func (s *Store) Lookup(ctx context.Context, sessions []string) ([]any, error) {
	if s == nil || s.cache == nil {
		return nil, redis.Nil
	}
	keys := make([]string, len(sessions))
	for i, id := range sessions {
		keys[i] = key + id
	}
	return s.cache.MGet(ctx, keys...).Result()
}
