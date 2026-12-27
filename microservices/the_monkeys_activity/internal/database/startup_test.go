package database

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/the-monkeys/the_monkeys/config"
	"go.uber.org/zap"
)

func TestActivityStartupDenialNeverCreatesIndex(t *testing.T) {
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.Method == http.MethodPut {
			writes.Add(1)
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	cfg := &config.Config{Opensearch: config.Opensearch{Host: server.URL}}
	if _, err := NewActivityDB(cfg, zap.NewNop().Sugar()); err == nil || writes.Load() != 0 {
		t.Fatalf("denial must stop startup without writing, writes=%d err=%v", writes.Load(), err)
	}
}

func TestActivityStartupRecovers(t *testing.T) {
	var head, writes, probes int
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		DisableRetry: true,
		Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
			code, body := 200, ""
			switch {
			case r.Method == http.MethodHead && r.URL.Path == "/activity-events":
				head++
				switch head {
				case 1:
					return nil, errors.New("connection refused")
				case 2:
					code = 503
				case 3:
					code = 404
				}
			case r.Method == http.MethodHead:
			case r.Method == http.MethodPut:
				writes++
				if head != 3 || r.URL.Path != "/activity-events" {
					t.Fatalf("unexpected index write %s after %d checks", r.URL.Path, head)
				}
				// The node accepted the create but the reply was lost.
				return nil, errors.New("connection reset")
			case r.URL.Path == "/activity-events*/_search":
				b, err := io.ReadAll(r.Body)
				if err != nil || r.URL.Query().Get("allow_partial_search_results") != "false" ||
					!strings.Contains(string(b), `"gte":"now-1d"`) || !strings.Contains(string(b), `"field":"resource_id.keyword","size":100`) {
					t.Fatalf("expected the first Trending query, got %s %s", r.URL, b)
				}
				probes++
				switch probes {
				case 1:
					code = 429
				case 2:
					body = `{"timed_out":false,"_shards":{"successful":1,"failed":1},"aggregations":{"trending":{"buckets":[]}}}`
				case 3:
					body = `{"timed_out":true,"_shards":{"successful":1,"failed":0},"aggregations":{"trending":{"buckets":[]}}}`
				case 4:
					body = `{"timed_out":false,"_shards":{"successful":1,"failed":0}}`
				default:
					body = `{"timed_out":false,"_shards":{"successful":1,"failed":0},"aggregations":{"trending":{"buckets":[]}}}`
				}
			default:
				t.Fatalf("unexpected %s %s", r.Method, r.URL)
			}
			return &http.Response{StatusCode: code, Header: http.Header{"X-Elastic-Product": {"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	db := &ActivityDB{client: client, logger: zap.NewNop().Sugar()}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := db.initializeIndices(ctx, time.Millisecond); err != nil || head != 4 || writes != 1 || probes != 5 {
		t.Fatalf("head=%d writes=%d probes=%d err=%v", head, writes, probes, err)
	}
}

func TestActivityStartupCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		DisableRetry: true,
		Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
			cancel()
			return nil, errors.New("connection refused")
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	db := &ActivityDB{client: client, logger: zap.NewNop().Sugar()}
	if err := db.initializeIndices(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
