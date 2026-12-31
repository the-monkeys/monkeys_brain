package blogsearch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/cache/searchcache"
	"go.uber.org/zap"
)

func delayedSearchHandlers(t *testing.T, delay time.Duration, streamHeaders bool) *Handlers {
	t.Helper()
	shutdown := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		write := func(body string) {
			if _, err := io.WriteString(w, body); err != nil && r.Context().Err() == nil {
				t.Errorf("write ES response: %v", err)
			}
		}
		if r.URL.Path == "/" {
			write(`{"version":{"number":"8.16.1"}}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/_field_caps") {
			write(currentCaps)
			return
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil && r.Context().Err() == nil {
			t.Errorf("read ES request: %v", err)
			return
		}
		if streamHeaders {
			w.WriteHeader(http.StatusOK)
			if err := http.NewResponseController(w).Flush(); err != nil && r.Context().Err() == nil {
				t.Errorf("flush ES headers: %v", err)
				return
			}
		}
		select {
		case <-time.After(delay):
			write(`{"took":1200,"timed_out":false,"hits":{"total":{"value":1},"hits":[{"_id":"public-article","_score":1,"_source":{"blog_id":"public-article","title":"Handwritten notes"},"sort":[1,"public-article"]}]}}`)
		case <-r.Context().Done():
		case <-shutdown:
		}
	}))
	t.Cleanup(func() { close(shutdown); server.Close() })
	var cfg config.Config
	cfg.Opensearch.Host = server.URL
	log := zap.NewNop().Sugar()
	return &Handlers{es: NewClient(&cfg, log), cache: &searchcache.Cache{}, log: log}
}

func searchRequest(h *Handlers, parent context.Context, suggest bool) *httptest.ResponseRecorder {
	return postRequest(h, parent, suggest, "/?q=handwritten")
}

func postRequest(h *Handlers, parent context.Context, suggest bool, path string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(response)
	ctx.Request = httptest.NewRequest(http.MethodGet, path, nil).WithContext(parent)
	if suggest {
		h.Suggest(ctx)
	} else {
		h.Search(ctx)
	}
	return response
}

func TestSearchCompletesWithinItsRequestBudget(t *testing.T) {
	for _, delay := range []time.Duration{900 * time.Millisecond, 1200 * time.Millisecond, 3200 * time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			h := delayedSearchHandlers(t, delay, false)
			response := searchRequest(h, context.Background(), false)
			if response.Code != http.StatusOK {
				t.Fatalf("valid search discarded before completion: status=%d body=%s", response.Code, response.Body.String())
			}
			var result SearchResult
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Hits) != 1 || result.Hits[0].BlogID != "public-article" || result.NextCursor != "" {
				t.Fatalf("unexpected final page: %+v", result)
			}
		})
	}
}

func TestSearchCancelsAtEarlierCallerDeadline(t *testing.T) {
	for _, streamHeaders := range []bool{false, true} {
		t.Run(map[bool]string{false: "waiting-for-headers", true: "reading-body"}[streamHeaders], func(t *testing.T) {
			h := delayedSearchHandlers(t, time.Second, streamHeaders)
			parent, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			started := time.Now()
			response := searchRequest(h, parent, false)
			if response.Code != http.StatusGatewayTimeout || time.Since(started) > time.Second {
				t.Fatalf("caller cancellation not respected: status=%d elapsed=%s", response.Code, time.Since(started))
			}
		})
	}
}

func TestSearchBoundsConcurrentUnresponsiveElasticsearch(t *testing.T) {
	h := delayedSearchHandlers(t, time.Hour, false)
	started := time.Now()
	const requests = 36
	responses := make(chan int, requests)
	for range requests {
		go func() { responses <- searchRequest(h, context.Background(), false).Code }()
	}
	for range requests {
		if status := <-responses; status != http.StatusGatewayTimeout {
			t.Errorf("unresponsive search returned %d", status)
		}
	}
	if elapsed := time.Since(started); elapsed > 6*time.Second {
		t.Fatalf("concurrent searches exceeded shared budget: %s", elapsed)
	}
}

func TestSuggestRetainsShortDeadlineAndEmptyFallback(t *testing.T) {
	h := delayedSearchHandlers(t, time.Second, false)
	started := time.Now()
	response := searchRequest(h, context.Background(), true)
	var result SearchResult
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || len(result.Hits) != 0 || time.Since(started) > time.Second {
		t.Fatalf("suggest lost bounded empty fallback: status=%d hits=%d elapsed=%s", response.Code, len(result.Hits), time.Since(started))
	}
}

func TestTimedOutSearchNeverCachesPartialResults(t *testing.T) {
	cache := &memoryCache{entries: make(map[string]string)}
	es := testClient(t, currentCaps, `{"timed_out":true,"hits":{"hits":[{"_id":"partial"}]}}`, nil)
	h := &Handlers{es: es, log: es.log, cache: cache}
	response := searchRequest(h, context.Background(), false)
	if response.Code != http.StatusGatewayTimeout || len(cache.entries) > 0 || strings.Contains(response.Body.String(), "partial") {
		t.Fatalf("timed-out search leaked partial data: status=%d body=%s cache=%d", response.Code, response.Body, len(cache.entries))
	}
}

func TestSubmittedSearchSurvivesIndexPause(t *testing.T) {
	h := delayedSearchHandlers(t, searchHTTPTimeout+300*time.Millisecond, false)
	res := postRequest(h, context.Background(), false, "/?q=handwritten&wait=extended")
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Handwritten notes") {
		t.Fatalf("lost results during temporary pause: %d %s", res.Code, res.Body)
	}
}

func TestSearchSharesColdMissWithIndependentDeadlines(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	es := testClient(t, currentCaps, twoHits, func(queryProjection) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
	})
	h := &Handlers{es: es, cache: &searchcache.Cache{}, log: es.log}
	first := make(chan int, 1)
	go func() { first <- searchRequest(h, context.Background(), false).Code }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("search never reached index")
	}
	defer func() {
		close(release)
		if code := <-first; code != http.StatusOK {
			t.Errorf("first request returned %d", code)
		}
	}()
	parent, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	other := make(chan int, 1)
	go func() { other <- searchRequest(h, parent, false).Code }()
	select {
	case status := <-other:
		if status != http.StatusGatewayTimeout {
			t.Errorf("waiter returned %d", status)
		}
	case <-time.After(time.Second):
		t.Error("waiter ignored deadline")
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("identical cache misses started %d searches", n)
	}
}

func TestFailedShardsDoNotCacheIncompletePages(t *testing.T) {
	cache := &memoryCache{entries: make(map[string]string)}
	es := testClient(t, currentCaps, `{"_shards":{"failed":1},"hits":{"hits":[{"_id":"partial"}]}}`, nil)
	h := &Handlers{es: es, cache: cache, log: es.log}
	response := searchRequest(h, context.Background(), false)
	if response.Code != http.StatusServiceUnavailable || len(cache.entries) != 0 || strings.Contains(response.Body.String(), "partial") {
		t.Fatalf("partial response: %d %s", response.Code, response.Body)
	}
}

func TestColdSearchLimitAndLastWaiterCancellation(t *testing.T) {
	var searches inFlight[string]
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	running := make(chan struct{}, maxColdSearches)
	stopped := make(chan struct{}, maxColdSearches)
	done := make(chan error, maxColdSearches)
	block := func(ctx context.Context) (string, error) {
		running <- struct{}{}
		<-ctx.Done()
		stopped <- struct{}{}
		return "", ctx.Err()
	}
	for i := range maxColdSearches {
		go func() {
			_, err := searches.do(parent, strconv.Itoa(i), block)
			done <- err
		}()
	}
	deadline := time.After(3 * time.Second)
	for range maxColdSearches {
		select {
		case <-running:
		case <-deadline:
			t.Fatal("did not start cold searches")
		}
	}
	quick := func(context.Context) (string, error) { return "ok", nil }
	if _, err := searches.do(parent, "excess", quick); !errors.Is(err, errSearchUnavailable) {
		t.Errorf("overflow error: %v", err)
	}
	cancel()
	for range maxColdSearches {
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("abandoned request: %v", err)
			}
		case <-deadline:
			t.Fatal("blocked caller")
		}
		select {
		case <-stopped:
		case <-deadline:
			t.Fatal("abandoned search still running")
		}
	}
	if v, err := searches.do(context.Background(), "0", quick); err != nil || v != "ok" {
		t.Errorf("slot not recovered: %q %v", v, err)
	}
}

// A cache miss must already have the handler deadline. A slow suggestion
// cache write must also use the time left after Elasticsearch responds.
type budgetCache struct {
	read, write time.Time
}

func (c *budgetCache) Get(ctx context.Context, _ string) (string, error) {
	c.read, _ = ctx.Deadline()
	return "", searchcache.ErrCacheMiss
}

func (c *budgetCache) Set(ctx context.Context, _, _ string, _ time.Duration) {
	c.write, _ = ctx.Deadline()
}

func TestCacheUsesSearchDeadline(t *testing.T) {
	for _, tc := range []struct {
		name, suffix string
		suggest      bool
		budget       time.Duration
	}{
		{"default", "", false, searchHTTPTimeout},
		{"submitted", "&wait=extended", false, submittedSearchTimeout},
		{"suggest", "", true, suggestHTTPTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := delayedSearchHandlers(t, 0, false)
			cache := new(budgetCache)
			h.cache = cache
			res := postRequest(h, context.Background(), tc.suggest, "/?q=handwritten"+tc.suffix)
			if res.Code != http.StatusOK || cache.read.IsZero() || time.Until(cache.read) > tc.budget {
				t.Fatalf("status %d, cache read deadline %v, expected within %s", res.Code, cache.read, tc.budget)
			}
			if tc.suggest && !cache.write.Equal(cache.read) {
				t.Fatalf("suggestion cache write deadline %v, expected %v", cache.write, cache.read)
			}
		})
	}
}
