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
		if r.URL.Path != "/activity-events_*,-activity-events_*-*-*/_search" {
			t.Errorf("unexpected staff query indices %q", r.URL.Path)
		}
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
	if _, err := db.StaffActivity(context.Background(), "1y", ""); err == nil || calls != 0 {
		t.Fatal("invalid window reached Elasticsearch")
	}
	for _, bad := range []string{`{}`, `{"timed_out":true,"_shards":{"failed":0},"aggregations":{}}`, `{"timed_out":false,"_shards":{"failed":1},"aggregations":{}}`} {
		result = bad
		if _, err := db.StaffActivity(context.Background(), "7d", ""); err == nil {
			t.Error("accepted partial results")
		}
	}
	result = `{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_source":{"account_id":"private"}}]},"aggregations":{"opens":{"doc_count":8,"readers":{"value":5},"signed":{"doc_count":3},"articles":{"buckets":[{"key":"abc","doc_count":4}]},"private":"private"},"durations":{"doc_count":6,"engaged":{"doc_count":4},"average":{"value":12200}}}}`
	data, err := db.StaffActivity(context.Background(), "7d", "")
	if err != nil || data["opens"] != int64(8) || data["readers"] != int64(5) || data["engaged"] != int64(4) || len(data["articles"].([]any)) != 1 || data["private"] != nil || calls != 4 {
		t.Fatalf("summary %v %v calls=%d", data, err, calls)
	}
}

func TestStaffArticleBreakdown(t *testing.T) {
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		for _, s := range []string{`"term":{"resource_id.keyword":"lxd9so"}`, `"size":0`, `"guest"`, `"network_scope.keyword":"public"`, "network_prefix.keyword", "city.keyword", "country.keyword", "client_info.os_version.keyword"} {
			if !strings.Contains(string(raw), s) {
				t.Errorf("missing %s", s)
			}
		}
		if strings.Contains(string(raw), "ip_address") {
			t.Error("raw IP in aggregate query")
		}
		result := `{"timed_out":false,"_shards":{"failed":0},"aggregations":{"opens":{"doc_count":7,"readers":{"value":6},
			"signed":{"doc_count":2,"readers":{"value":1}},"guest":{"doc_count":5,"readers":{"value":5}},
			"diagnostics":{"doc_count":5,"systems":{"buckets":[{"key":"iOS","doc_count":2,"versions":{"buckets":[{"key":"17","doc_count":2}]}}]}},
			"public":{"prefixes":{"buckets":[{"key":"2001:db8:1::","doc_count":3,"readers":{"value":3}},{"key":"203.0.113.95","doc_count":7,"readers":{"value":6}},{"key":"192.0.2.0","doc_count":6,"readers":{"value":1}}]},
			"cities":{"buckets":[{"key":"Hidden","doc_count":4,"readers":{"value":1}},{"key":"London","doc_count":3,"readers":{"value":3}}]}}},
			"durations":{"doc_count":5,"engaged":{"doc_count":2},"average":{"value":4300}}}}`
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Elastic-Product": []string{"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(result))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	db := ActivityDB{client: client}
	data, err := db.StaffActivity(context.Background(), "7d", "lxd9so")
	if err != nil {
		t.Fatal(err)
	}
	if data["article_id"] != "lxd9so" || data["signed"] != int64(2) || data["signed_readers"] != int64(1) || data["guest_readers"] != int64(5) {
		t.Fatalf("audience: %v", data)
	}
	for key, label := range map[string]string{"prefixes": "2001:db8:1::/48", "cities": "London", "systems": "iOS 17"} {
		rows := data[key].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["label"] != label {
			t.Errorf("%s: %v", key, rows)
		}
	}
}
