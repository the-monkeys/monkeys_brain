package blogsearch

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/cache/searchcache"
)

func TestCardSnippetsSkipBodyAndKeepLegacyCacheSeparate(t *testing.T) {
	var requests []queryProjection
	es := testClient(t, currentCaps, twoHits, func(q queryProjection) { requests = append(requests, q) })
	h := &Handlers{es: es, log: es.log, cache: &memoryCache{entries: make(map[string]string)}}
	for _, extra := range []string{"&snippets=card", "", "&snippets=card"} {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/?q=python"+extra, nil)
		h.Search(ctx)
		if rec.Code != http.StatusOK {
			t.Fatal(rec.Code)
		}
	}
	if len(requests) != 2 {
		t.Fatalf("expected one read per snippet format, got %d", len(requests))
	}
	card, full := requests[0], requests[1]
	if len(card.Highlight.Fields) != 2 || card.Highlight.Fields["title"] == nil || card.Highlight.Fields["summary"] == nil || full.Highlight.Fields["body"] == nil {
		t.Error("wrong snippet fields")
	}
	if !slices.Equal(card.Query.Bool.Must[0].Score.Query.Match.Fields, full.Query.Bool.Must[0].Score.Query.Match.Fields) {
		t.Error("card snippets changed the search fields")
	}
}

func TestSearchCursorHTTP(t *testing.T) {
	h := delayedSearchHandlers(t, 0, false)
	encode := func(json string) string { return base64.RawURLEncoding.EncodeToString([]byte(json)) }
	for _, tc := range []struct {
		name, cursor string
		want         int
	}{
		{"first page", "", http.StatusOK},
		{"legacy", encode(`[1,"article"]`), http.StatusOK},
		{"ranked", encode(`{"after":[1,"article"],"as_of":"2026-01-01T00:00:00Z"}`), http.StatusOK},
		{"malformed", "invalid!", http.StatusBadRequest},
		{"oversize", strings.Repeat("A", 2049), http.StatusBadRequest},
		{"missing timestamp", encode(`{"after":[1,"article"]}`), http.StatusBadRequest},
		{"invalid score", encode(`[null,"article"]`), http.StatusBadRequest},
		{"missing id", encode(`[1," "]`), http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(res)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v2/blog/search/v2?q=test&cursor="+tc.cursor, nil)
			h.Search(ctx)
			if res.Code != tc.want || (tc.want == http.StatusBadRequest && res.Body.String() != `{"message":"invalid cursor"}`) {
				t.Fatalf("want %d, got %d: %s", tc.want, res.Code, res.Body)
			}
		})
	}
}

type memoryCache struct {
	entries map[string]string
	reads   int
}

func (c *memoryCache) Get(_ context.Context, key string) (string, error) {
	c.reads++
	value, ok := c.entries[key]
	if !ok {
		return "", searchcache.ErrCacheMiss
	}
	return value, nil
}

func (c *memoryCache) Set(_ context.Context, key, value string, _ time.Duration) {
	c.entries[key] = value
}

func TestSearchValidatesBeforeCacheAndPreservesCursorBytes(t *testing.T) {
	cache := &memoryCache{entries: make(map[string]string)}
	calls := 0
	client := testClient(t, currentCaps, twoHits, func(queryProjection) { calls++ })
	h := &Handlers{es: client, cache: cache, log: client.log}
	request := func(query, cursor string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/?q="+query+"&cursor="+cursor+"&limit=1", nil)
		h.Search(ctx)
		if w.Code != status {
			t.Fatalf("expected %d for %q: %d %s", status, query, w.Code, w.Body)
		}
		if status != http.StatusOK {
			return ""
		}
		var page SearchResult
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page.NextCursor
	}
	// Distinct, well-formed legacy cursors differing by a single case bit.
	a := base64.RawURLEncoding.EncodeToString([]byte(`[1,"!@"]`))
	b := base64.RawURLEncoding.EncodeToString([]byte(`[1,"!Z"]`))
	malformed := strings.ToLower(a[:1]) + a[1:]
	request("grafana", malformed, http.StatusBadRequest)
	next := request("Grafana", a, http.StatusOK)
	request("grafana", malformed, http.StatusBadRequest)
	request("grafana", a, http.StatusOK)
	request("grafana", b, http.StatusOK)
	request("python", next, http.StatusBadRequest)
	if cache.reads != 3 || calls != 2 || len(cache.entries) != 2 {
		t.Fatalf("reads=%d calls=%d entries=%d", cache.reads, calls, len(cache.entries))
	}
}
