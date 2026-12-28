package database

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"go.uber.org/zap"
)

func TestReadRetriesStayInOneMonthlyDocument(t *testing.T) {
	t.Setenv("ACTIVITY_GEOIP_PIPELINE", "")
	written := 0
	req := &pb.TrackActivityRequest{ResourceId: "a", Action: "read_blog", ClientInfo: &pb.ClientInfo{UserAgent: "never-store", Referer: "172.8.1.42", Platform: pb.Platform_PLATFORM_WEB, VisitorId: "alias"}}
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
			written++
			if r.URL.Path != "/activity-events_2026-12/_doc/read_blog_"+req.SessionId || r.URL.Query().Get("op_type") != "create" || r.URL.Query().Has("refresh") {
				t.Fatal(r.URL)
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err = json.Unmarshal(data, &doc); err != nil {
				t.Fatal(err)
			}
			if written == 1 && (doc["network_prefix"] != nil || doc["platform"] != nil || doc["traffic_source"] != nil) {
				t.Fatal("unexpected diagnostics without opt-in")
			}
			if written == 2 && (doc["network_prefix"] != "172.8.1.0" || doc["platform"] != "PLATFORM_WEB" || doc["traffic_source"] != "Search") {
				t.Fatal("missing masked diagnostics")
			}
			if doc["referrer"] != nil || doc["action"] != "read_blog" || strings.Contains(string(data), "never-store") || strings.Contains(string(data), "172.8.1.42") {
				t.Fatal("unexpected stored fields")
			}
			code := http.StatusCreated
			if written > 1 {
				code = http.StatusConflict
			}
			return &http.Response{StatusCode: code, Header: http.Header{"X-Elastic-Product": {"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})})
	if err != nil {
		t.Fatal(err)
	}
	db := &ActivityDB{client: client, logger: zap.NewNop().Sugar()}
	if id, err := db.SaveActivity(context.Background(), req); id != "" || err != nil || written != 0 {
		t.Fatal("unverified read indexed")
	}
	req.SessionId = "r1-202612312330-" + strings.Repeat("a", 22)
	req.ClientInfo.UtmSource = "Search"
	for i := 0; i < 2; i++ {
		if i == 1 {
			req.ClientInfo.Connection, req.ClientInfo.IpAddress = "public", "172.8.1.42"
		}
		if id, err := db.SaveActivity(context.Background(), req); id == "" || err != nil {
			t.Fatalf("attempt %d: %s %v", i, id, err)
		}
	}
	if written != 2 {
		t.Fatal("missing retry")
	}
}

func TestGeoPipelineFallback(t *testing.T) {
	t.Setenv("ACTIVITY_GEOIP_PIPELINE", "local-geo")
	for _, tc := range []struct {
		status int
		body   string
		retry  bool
	}{
		{400, `{"error":{"type":"illegal_argument_exception","reason":"pipeline with id [local-geo] does not exist"}}`, true},
		{400, `{"error":{"type":"mapper_parsing_exception","reason":"invalid field"}}`, false},
		{403, `{"error":{"type":"security_exception"}}`, false},
	} {
		calls := 0
		var original string
		db := articleTestDB(t, func(r *http.Request) (int, string) {
			calls++
			raw, _ := io.ReadAll(r.Body)
			if r.URL.Query().Get("op_type") != "create" || strings.Contains(string(raw), "81.2.69.27") {
				t.Fatal("invalid receipt write")
			}
			if calls == 1 {
				if r.URL.Query().Get("pipeline") != "local-geo" {
					t.Fatal("no lookup")
				}
				original = string(raw) + r.URL.Path
				return tc.status, tc.body
			}
			if r.URL.Query().Get("pipeline") != "" || original != string(raw)+r.URL.Path {
				t.Fatal("unsafe fallback")
			}
			return 409, "{}"
		})
		req := &pb.TrackActivityRequest{Action: "read_blog", ResourceId: "a", SessionId: "r1-202612312330-" + strings.Repeat("a", 22), ClientInfo: &pb.ClientInfo{Connection: "public", IpAddress: "81.2.69.27"}}
		_, err := db.SaveActivity(context.Background(), req)
		if (err == nil) != tc.retry || (calls == 2) != tc.retry {
			t.Fatalf("%d calls=%d err=%v", tc.status, calls, err)
		}
	}
}

func TestDurationUsesOneAtomicMaxUpdate(t *testing.T) {
	req := &pb.TrackActivityRequest{ResourceId: "a", Action: "read_duration", SessionId: "r1-202612312330-" + strings.Repeat("b", 22), DurationMs: 3100}
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{"http://offline.invalid"}, DisableRetry: true, Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/activity-events_2026-12/_update/read_duration_"+req.SessionId || r.URL.Query().Get("retry_on_conflict") == "" {
				t.Fatal(r.URL)
			}
			var v struct {
				Script struct {
					Source string
					Params struct{ Duration int64 }
				}
				Upsert struct {
					Duration int64 `json:"duration_ms"`
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil || v.Script.Params.Duration != 3100 || v.Upsert.Duration != 3100 || !strings.Contains(v.Script.Source, "noop") {
				t.Fatal("expected a conditional duration update")
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"X-Elastic-Product": {"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})})
	if err != nil {
		t.Fatal(err)
	}
	db := &ActivityDB{client: client, logger: zap.NewNop().Sugar()}
	if id, err := db.SaveActivity(context.Background(), req); id == "" || err != nil {
		t.Fatal(id, err)
	}
}
