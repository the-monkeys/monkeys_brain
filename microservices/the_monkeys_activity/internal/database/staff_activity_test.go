package database

import (
	"context"
	"github.com/elastic/go-elasticsearch/v8"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestStaffActivity(t *testing.T) {
	calls := 0
	result := ""
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		for _, v := range []string{`"size":0`, "r1-", "now-7d", "read_blog", "read_duration", "10000", "client_info.browser.keyword"} {
			if !strings.Contains(string(raw), v) {
				t.Errorf("missing %s", v)
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Elastic-Product": []string{"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(result))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	db := ActivityDB{client: client}
	if _, err := db.StaffActivity(context.Background(), "1y"); err == nil || calls != 0 {
		t.Fatal("invalid window reached Elasticsearch")
	}
	for _, bad := range []string{`{}`, `{"timed_out":true,"_shards":{"failed":0},"aggregations":{}}`, `{"timed_out":false,"_shards":{"failed":1},"aggregations":{}}`} {
		result = bad
		if _, err := db.StaffActivity(context.Background(), "7d"); err == nil {
			t.Error("accepted partial results")
		}
	}
	result = `{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_source":{"account_id":"private"}}]},"aggregations":{"opens":{"doc_count":8,"readers":{"value":5},"signed":{"doc_count":3},"articles":{"buckets":[{"key":"abc","doc_count":4}]},"private":"private"},"durations":{"doc_count":6,"engaged":{"doc_count":4},"average":{"value":12200}}}}`
	data, err := db.StaffActivity(context.Background(), "7d")
	if err != nil || data["opens"] != int64(8) || data["readers"] != int64(5) || data["engaged"] != int64(4) || len(data["articles"].([]any)) != 1 || data["private"] != nil || calls != 4 {
		t.Fatalf("summary %v %v calls=%d", data, err, calls)
	}
}
