package database

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
)

func TestReferralIndices(t *testing.T) {
	now := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	if got := activityMonths(now, 1); got != "activity-events_2026-02*,activity-events_2026-03*" {
		t.Fatal(got)
	}
	if got := referralIndices(now, 30); got != "activity-events_2026-01*,activity-events_2026-02*,activity-events_2026-03*,-activity-events_*-*-*" {
		t.Fatal(got)
	}
	if got := referralIndices(now.AddDate(0, 0, 10), 7); got != "activity-events_2026-03*,-activity-events_*-*-*" {
		t.Fatal(got)
	}
}

func TestReferralIsolation(t *testing.T) {
	req := &pb.TrackActivityRequest{Action: "page_referral", Resource: "Groups", ResourceId: "some-group", SessionId: strings.Repeat("a", 32), ClientInfo: &pb.ClientInfo{UtmSource: "Google", IpAddress: "81.2.69.23"}, AccountId: "private-user"}
	calls := 0
	db := articleTestDB(t, func(r *http.Request) (int, string) {
		calls++
		b, _ := io.ReadAll(r.Body)
		raw := string(b)
		for _, s := range []string{"some-group", "private-user", "user_id", "81.2.69.23", "resource_id", "read_blog", "read_duration"} {
			if strings.Contains(raw, s) {
				t.Fatal("unexpected field", s)
			}
		}
		if !strings.Contains(raw, referralKey(req.Resource, req.ResourceId)) || !strings.Contains(raw, "page_referral") {
			t.Fatal("missing filter")
		}
		if calls == 1 {
			if r.URL.Query().Get("op_type") != "create" || !strings.HasSuffix(r.URL.Path, "/ref_"+req.SessionId) {
				t.Fatal("non-idempotent write")
			}
			return 409, "{}"
		}
		if calls == 2 {
			return 200, `{"timed_out":true,"_shards":{"failed":0}}`
		}
		return 200, `{"timed_out":false,"_shards":{"failed":0},"aggregations":{"sources":{"buckets":[{"key":"Google","doc_count":2,"signed":{"doc_count":1}}]},"sections":{"buckets":[{"key":"Groups","doc_count":2,"signed":{"doc_count":1}}]}}}`
	})
	ctx := context.Background()
	if err := db.SaveReferral(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ReferralReport(ctx, "7d", "Groups", req.ResourceId); err == nil {
		t.Fatal("timeout reported as zero")
	}
	out, err := db.ReferralReport(ctx, "7d", "Groups", req.ResourceId)
	if err != nil || out["sources"].([]any)[0].(readAgg)["signed"] != int64(1) {
		t.Fatal(out, err)
	}
	if _, err = db.ReferralReport(ctx, "7d", "", "someone"); err == nil || calls != 3 {
		t.Fatal("invalid target")
	}
}
