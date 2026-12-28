package database

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/elastic/go-elasticsearch/v8"
	"go.uber.org/zap"
)

func articleTestDB(t *testing.T, reply func(*http.Request) (int, string)) *ActivityDB {
	t.Helper()
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{"http://offline.invalid"}, DisableRetry: true,
		Transport: homepageActivityTransport(func(r *http.Request) (*http.Response, error) {
			status, body := reply(r)
			return &http.Response{StatusCode: status, Header: http.Header{"X-Elastic-Product": {"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &ActivityDB{client: client, logger: zap.NewNop().Sugar()}
}

func TestBlogStatsSearch(t *testing.T) {
	const ok = `{"timed_out":false,"_shards":{"failed":0},"aggregations":`
	const all = "activity-events*/_search"
	const matches = `{"indices":{"sum_other_doc_count":0,"buckets":[{"key":"activity-events_2026-11-01"},{"key":"activity-events_2026-12"}]}}`
	const report = `{"views":{"doc_count":7,"unique_users":{"value":5},
		"countries":{"buckets":[]},"cities":{"buckets":[{"key":"City","doc_count":4}]},
		"platforms":{"buckets":[]},"isps":{"buckets":[]},"referrers":{"buckets":[]},
		"monthly_activity":{"buckets":[{"key":123,"key_as_string":"2026-12","doc_count":5}]},
		"daily_activity":{"histogram":{"buckets":[]}},"hourly_activity":{"histogram":{"buckets":[]}},
		"realtime_views":{"histogram":{"buckets":[]}}},
		"durations":{"doc_count":3,"bounces":{"doc_count":1},"valid_views":{"doc_count":2},
		"avg_read_time":{"value":null},"read_time_dist":{"buckets":[]}},"likes":{"doc_count":1}}`
	for _, tc := range []struct {
		name, probe, path, report string
		fail                      bool
	}{
		{"daily and monthly", ok + matches + "}", "activity-events_2026-11-01,activity-events_2026-12/_search", ok + report + "}", false},
		{"overflow", ok + strings.Replace(matches, "count\":0", "count\":1", 1) + "}", all, ok + report + "}", false},
		{"no activity", ok + `{"indices":{"sum_other_doc_count":0,"buckets":[]}}}`, "", "", false},
		{"partial probe", strings.Replace(ok, "failed\":0", "failed\":1", 1) + matches + "}", "", "", true},
		{"missing probe", ok + "{}}", "", "", true},
		{"timeout", ok + matches + "}", "activity-events_2026-11-01,activity-events_2026-12/_search", strings.Replace(ok, "false", "true", 1) + report + "}", true},
		{"partial report", ok + matches + "}", "activity-events_2026-11-01,activity-events_2026-12/_search", ok + "{}}", true},
		{"damaged bucket", ok + matches + "}", "activity-events_2026-11-01,activity-events_2026-12/_search", ok + strings.Replace(report, `"doc_count":4`, `"doc_count":null`, 1) + "}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			db := articleTestDB(t, func(r *http.Request) (int, string) {
				calls++
				body, _ := io.ReadAll(r.Body)
				raw := string(body)
				if !strings.Contains(raw, `"resource_id.keyword":"abc"`) || !strings.Contains(raw, `"track_total_hits":false`) || !strings.Contains(raw, `"size":0`) {
					t.Error("expected a bounded article aggregation")
				}
				if calls == 1 {
					if r.URL.Path != "/"+all || !strings.Contains(raw, `"field":"_index"`) || strings.Contains(raw, "histogram") {
						t.Error("expensive probe")
					}
					return 200, tc.probe
				}
				if r.URL.Path != "/"+tc.path || !strings.Contains(raw, "now-7d") || !strings.Contains(raw, "client_info.is_bot") {
					t.Errorf("wrong report %s", r.URL)
				}
				return 200, tc.report
			})
			got, err := db.GetBlogAnalytics(context.Background(), "abc", "7d")
			if (err != nil) != tc.fail || (calls == 1) != (tc.path == "") {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			if err == nil && tc.path == "" && (got.TotalReads != 0 || len(got.ReadTimeDistribution) != 4) {
				t.Fatal("empty response changed")
			}
			if err == nil && tc.path != "" && (got.TotalReads != 7 || got.TotalLikes != 1 || got.Cities["City"] != 4 ||
				got.UniqueReaders != 5 || got.MonthlyActivity["2026-12"] != 5 || got.ValidViews != 2 || got.Bounces != 1) {
				t.Fatal("missing counts")
			}
		})
	}
}
