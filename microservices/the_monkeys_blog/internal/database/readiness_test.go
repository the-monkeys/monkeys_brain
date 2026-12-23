package database

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestArticleIndexReadiness(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		wantErr  bool
		attempts int
	}{
		{"recovering primary", 503, `{"error":{"type":"no_shard_available_action_exception"}}`, false, 2},
		{"incomplete search", 200, `{"_shards":{"successful":1,"failed":1}}`, false, 2},
		{"timed out", 200, `{"timed_out":true,"_shards":{"successful":1}}`, false, 2},
		{"new installation", 404, `{"error":{"type":"index_not_found_exception"}}`, false, 1},
		{"unknown route", 404, `{}`, true, 1},
		{"permission denied", 403, `{}`, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			es := scopeStorage(t, func(r *http.Request) (*http.Response, error) {
				n++
				if r.URL.Path != "/the_monkeys_blogs/_search" || r.URL.Query().Get("allow_partial_search_results") != "false" || r.URL.Query().Get("size") != "0" {
					t.Fatal(r.URL)
				}
				if n == 1 {
					return scopeResponse(tc.status, tc.body), nil
				}
				return scopeResponse(200, `{"_shards":{"total":1,"successful":1,"failed":0}}`), nil
			})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := waitForArticleIndex(ctx, es.client, time.Millisecond)
			if (err != nil) != tc.wantErr || n != tc.attempts {
				t.Fatalf("requests=%d err=%v", n, err)
			}
		})
	}
}

func TestArticleIndexReadinessStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	es := scopeStorage(t, func(*http.Request) (*http.Response, error) {
		cancel()
		return scopeResponse(503, `{}`), nil
	})
	if err := waitForArticleIndex(ctx, es.client, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
