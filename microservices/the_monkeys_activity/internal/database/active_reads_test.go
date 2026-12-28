package database

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
)

func TestActiveReads(t *testing.T) {
	now := time.Date(2026, 12, 27, 18, 45, 0, 0, time.UTC)
	calls := 0
	page := `{"first":{"value":1798396270000},"longest":{"value":18000},"doc_count":2,"key":{"account_id":"member","kind":"discussion_duration","item":"thread","day":"2026-12-28"}}`
	buckets := strings.Repeat(page+",", 999) + page
	cursor := `,"after_key":{"item":"thread"}`
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		for _, key := range []string{"r1-", "d1-", "read_duration", "discussion_duration", `"gte":10000`, `"time_zone":"+05:30"`, "composite", "first", "longest", fmt.Sprint(now.Add(-15 * time.Minute).UnixMilli())} {
			if !strings.Contains(string(raw), key) {
				t.Errorf("missing %s in %s", key, raw)
			}
		}
		if calls == 2 {
			if !strings.Contains(string(raw), `"after":{"item":"thread"}`) {
				t.Error("missing next page key")
			}
			buckets = page
		}
		body := `{"timed_out":false,"_shards":{"failed":0},"aggregations":{"distinct":{"buckets":[` + buckets + `]` + cursor + `}}}`
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Elastic-Product": []string{"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	db := ActivityDB{client: client}
	if _, err := db.ActiveReads(context.Background(), "all", "", now); err == nil || calls != 0 {
		t.Fatal("unbounded query")
	}
	report, err := db.ActiveReads(context.Background(), "week", "member", now)
	if err != nil || calls != 2 || len(report["reads"].([]any)) != 1001 {
		t.Fatalf("paging %d: %v", calls, err)
	}
	row := report["reads"].([]any)[0].(readAgg)
	if row["first_ms"] != float64(1798396270000) || row["longest_ms"] != float64(18000) || row["occurrences"] != 2 {
		t.Fatal("missing grouped read evidence")
	}
	cursor = ""
	buckets = strings.Repeat(page+",", 999) + page
	if _, err = db.ActiveReads(context.Background(), "week", "member", now); err == nil {
		t.Error("accepted partial results without continuation")
	}
}
