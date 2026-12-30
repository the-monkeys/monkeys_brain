package database

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/the-monkeys/the_monkeys/common/analytics"
)

func TestStaffActivity(t *testing.T) {
	calls := 0
	result := ""
	history := `{"timed_out":false,"_shards":{"failed":0},"aggregations":{"historical":{"doc_count":231}}}`
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), `"historical"`) {
			if !strings.HasPrefix(r.URL.Path, "/activity-events_") || strings.Contains(r.URL.Path, "_*") || strings.Contains(string(raw), "resource_id") {
				t.Errorf("expected month-limited overview: %s %s", r.URL.Path, raw)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"X-Elastic-Product": []string{"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(history))}, nil
		}
		if r.URL.Path != "/activity-events_*,-activity-events_*-*-*/_search" {
			t.Errorf("unexpected staff query indices %q", r.URL.Path)
		}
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
	if _, err := db.ReadReport(analytics.Article).StaffActivity(context.Background(), "1y", ""); err == nil || calls != 0 {
		t.Fatal("invalid window reached Elasticsearch")
	}
	for _, bad := range []string{`{}`, `{"timed_out":true,"_shards":{"failed":0},"aggregations":{}}`, `{"timed_out":false,"_shards":{"failed":1},"aggregations":{}}`} {
		result = bad
		if _, err := db.ReadReport(analytics.Article).StaffActivity(context.Background(), "7d", ""); err == nil {
			t.Error("accepted partial results")
		}
	}
	result = `{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_source":{"account_id":"private"}}]},"aggregations":{"opens":{"doc_count":8,"readers":{"value":5},"signed":{"doc_count":3},"articles":{"buckets":[{"key":"abc","doc_count":4}]},"private":"private"},"durations":{"doc_count":6,"engaged":{"doc_count":4},"average":{"value":12200}}}}`
	data, err := db.ReadReport(analytics.Article).StaffActivity(context.Background(), "7d", "")
	if err != nil || data["historical_opens"] != int64(231) || data["opens"] != int64(8) || data["readers"] != int64(5) || data["engaged"] != int64(4) || len(data["articles"].([]any)) != 1 || data["private"] != nil || calls != 5 {
		t.Fatalf("summary %v %v calls=%d", data, err, calls)
	}
	short, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	data, err = db.ReadReport(analytics.Article).StaffActivity(short, "7d", "")
	if err != nil || data["opens"] != int64(8) || data["historical_opens"] != nil || calls != 6 {
		t.Fatalf("optional history used the remaining RPC deadline: %v %v calls=%d", data, err, calls)
	}
	for _, broken := range []string{`{"timed_out":true,"_shards":{"failed":0}}`, `{"timed_out":false,"_shards":{"failed":1},"aggregations":{"historical":{"doc_count":42}}}`, `{"timed_out":false,"_shards":{"failed":0},"aggregations":{"historical":{}}}`} {
		history = broken
		data, err = db.ReadReport(analytics.Article).StaffActivity(context.Background(), "7d", "")
		if err != nil || data["historical_opens"] != nil || data["opens"] != int64(8) {
			t.Errorf("history failure affected verified data or reported a false count: %v %v", data, err)
		}
	}
}

func TestStaffArticleBreakdown(t *testing.T) {
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), `"historical"`) {
			for _, clause := range []string{`"size":0`, `"gte":"now-7d"`, `"resource_id.keyword":"lxd9so"`, `"action.keyword":"read_blog"`, `"must_not":[{"prefix":{"session_id.keyword":"r1-"}},{"term":{"client_info.is_bot":true}}]`} {
				if !strings.Contains(string(raw), clause) {
					t.Errorf("missing historical boundary %s in %s", clause, raw)
				}
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"X-Elastic-Product": []string{"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(`{"timed_out":false,"_shards":{"failed":0},"aggregations":{"historical":{"doc_count":0}}}`))}, nil
		}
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
	data, err := db.ReadReport(analytics.Article).StaffActivity(context.Background(), "7d", "lxd9so")
	if err != nil {
		t.Fatal(err)
	}
	if data["article_id"] != "lxd9so" || data["historical_opens"] != int64(0) || data["signed"] != int64(2) || data["signed_readers"] != int64(1) || data["guest_readers"] != int64(5) {
		t.Fatalf("audience: %v", data)
	}
	for key, label := range map[string]string{"prefixes": "2001:db8:1::/48", "cities": "London", "systems": "iOS 17"} {
		rows := data[key].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["label"] != label {
			t.Errorf("%s: %v", key, rows)
		}
	}
}

func TestStaffOpens(t *testing.T) {
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		for _, v := range []string{`"resource_id.keyword":"abc"`, `"from":25`, `"size":25`, "now-24h", "read_blog", "r1-"} {
			if !strings.Contains(string(raw), v) {
				t.Errorf("missing %s", v)
			}
		}
		result := `{"timed_out":false,"_shards":{"failed":0},"hits":{"total":{"value":51},"hits":[{"_source":{"session_id":"r1-test","account_id":"exclude","client_info":{"os":"iOS","os_version":"17","visitor_id":"exclude"}}},{"_source":{"session_id":"r1-guest"}}]}}`
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Elastic-Product": []string{"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(result))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	db := ActivityDB{client: client}
	if _, err := db.ReadReport(analytics.Article).StaffOpens(context.Background(), "", 0); err == nil {
		t.Fatal("allowed cross-article lookup")
	}
	data, err := db.ReadReport(analytics.Article).StaffOpens(context.Background(), "abc", 25)
	if err != nil || data["more"] != true {
		t.Fatal(err)
	}
	rows := data["rows"].([]any)
	row := rows[0].(readAgg)
	if row["signed"] != true || row["os"] != "iOS 17" || row["account_id"] != nil || row["visitor_id"] != nil || rows[1].(readAgg)["signed"] != false {
		t.Fatal("incorrect projection")
	}
}

func TestStaffReaders(t *testing.T) {
	account := "user123"
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		for _, want := range []string{`"resource_id.keyword":"abc"`, `"account_id.keyword":"user123"`, `"size":0`, `"exclude":""`, `"gte":10000`, `"order":[{"engaged":"desc"},{"opens":"desc"},{"_key":"asc"}]`} {
			if !strings.Contains(string(raw), want) {
				t.Error(want)
			}
		}
		if strings.Contains(string(raw), "client_info") {
			t.Error("diagnostics requested for an account")
		}
		data := `{"timed_out":false,"_shards":{"failed":0},"aggregations":{"accounts":{"buckets":[{"key":"` + account + `","opens":{"doc_count":3},"timed":{"doc_count":2,"ms":{"value":15000}},"engaged":{"doc_count":1}}]}}}`
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Elastic-Product": {"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(data))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	db := ActivityDB{client: client}
	data, err := db.ReadReport(analytics.Article).StaffReaders(context.Background(), "30d", "abc", account)
	if err != nil {
		t.Fatal(err)
	}
	row := data["readers"].([]any)[0].(map[string]any)
	if row["opens"] != int64(3) || row["engaged"] != int64(1) || row["total_ms"] != float64(15000) {
		t.Fatal(row)
	}
	for _, account = range []string{"", "different"} {
		if _, err = db.ReadReport(analytics.Article).StaffReaders(context.Background(), "30d", "abc", "user123"); err == nil {
			t.Fatal("accepted wrong account")
		}
	}
}

func TestDiscussionReportsIsolateContent(t *testing.T) {
	db := articleTestDB(t, func(req *http.Request) (int, string) {
		b, _ := io.ReadAll(req.Body)
		body := string(b)
		if strings.Contains(body, "read_blog") || strings.Contains(body, "read_duration") || !strings.Contains(body, "read_discussion") || !strings.Contains(body, "d1-") || !strings.Contains(body, "thread42") {
			t.Fatal("wrong scope", body)
		}
		if strings.Contains(body, `"_source"`) {
			return 200, `{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[]}}`
		}
		if !strings.Contains(body, "discussion_duration") {
			t.Fatal(body)
		}
		return 200, `{"timed_out":false,"_shards":{"failed":0},"aggregations":{"opens":{"doc_count":1,"signed":{"doc_count":1}},"durations":{"doc_count":0},"accounts":{"buckets":[]}}}`
	})
	r := db.ReadReport(analytics.Discussion)
	ctx := context.Background()
	overview, err := r.StaffActivity(ctx, "7d", "thread42")
	if err != nil || overview["discussion_id"] != "thread42" || overview["article_id"] != nil {
		t.Fatal(overview, err)
	}
	readers, err := r.StaffReaders(ctx, "7d", "thread42", "")
	if err != nil || readers["discussion_id"] != "thread42" {
		t.Fatal(readers, err)
	}
	opens, err := r.StaffOpens(ctx, "thread42", 0)
	if err != nil || opens["discussion_id"] != "thread42" {
		t.Fatal(opens, err)
	}
}

func TestReviewOpens(t *testing.T) {
	calls := 0
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		for _, want := range []string{"now-24h", `"account_id.keyword":"m"`, `"resource_id.keyword":["a","d"]`, "discussion_duration", "read_discussion", "read_blog", "read_duration"} {
			if !strings.Contains(string(raw), want) {
				t.Errorf("missing %s", want)
			}
		}
		body := `{"timed_out":false,"_shards":{"failed":0},"hits":{"total":{"value":1},"hits":[{"_source":{"session_id":"d1-x","account_id":"m","action":"read_discussion","resource_id":"d"}}]}}`
		if calls == 2 {
			body = strings.Replace(body, `"value":1`, `"value":501`, 1)
		}
		if calls == 3 {
			body = strings.Replace(body, `"m"`, `"other"`, 1)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Elastic-Product": []string{"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	db := (&ActivityDB{client: client}).ReadReport(analytics.Article)
	ctx := context.Background()
	if _, err = db.ReviewOpens(ctx, "", "a"); err == nil {
		t.Fatal("empty account")
	}
	if _, err = db.ReviewOpens(ctx, "m", strings.Repeat("a,", 25)+"b"); err == nil {
		t.Fatal("unbounded query")
	}
	data, err := db.ReviewOpens(ctx, "m", "a,d")
	if err != nil || data["rows"].([]any)[0].(readAgg)["item"] != "d" {
		t.Fatal("missing open", err)
	}
	for i := 0; i < 2; i++ {
		if _, err = db.ReviewOpens(ctx, "m", "a,d"); err == nil {
			t.Fatal("accepted partial or cross-member results")
		}
	}
}
