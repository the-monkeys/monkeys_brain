package admin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	activity "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	user "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/structpb"
)

type rankingStub struct {
	activity.ActivityServiceClient
	user.StaffParticipationClient
	legacy bool
	calls  int
}

func (s *rankingStub) GetContentAnalytics(ctx context.Context, req *activity.GetContentAnalyticsRequest, _ ...grpc.CallOption) (*activity.GetContentAnalyticsResponse, error) {
	s.calls++
	if _, ok := ctx.Deadline(); !ok || req.ContentType != "staff_active_users" || req.TimeRange != "week" {
		panic("unexpected analytics request")
	}
	data, _ := structpb.NewStruct(map[string]any{"period": "week", "as_of_ms": time.Now().UnixMilli(), "reads": []any{map[string]any{"account_id": "private", "item": "secret", "kind": "read_duration", "day": "2026-12-28"}}})
	if s.legacy {
		delete(data.Fields, "reads")
	}
	return &activity.GetContentAnalyticsResponse{StatusCode: 200, AnalyticsSummary: data}, nil
}

func (s *rankingStub) AdminActiveUsers(ctx context.Context, req *user.AdminActiveUsersReq, _ ...grpc.CallOption) (*user.AdminActiveUsersResp, error) {
	if _, ok := ctx.Deadline(); !ok || req.Period != "week" || len(req.Reads) != 1 || req.Reads[0].AccountId != "private" || req.Reads[0].Item != "secret" {
		panic("unexpected ranking request")
	}
	return &user.AdminActiveUsersResp{}, nil
}

func TestMostActiveUsers(t *testing.T) {
	for _, tc := range []struct {
		query  string
		legacy bool
		want   int
	}{
		{"period=week", false, 200}, {"period=week", true, 503}, {"", false, 400}, {"period=all", false, 400},
		{"period=week&period=today", false, 400}, {"period=week&user=a", false, 400},
	} {
		stub := &rankingStub{legacy: tc.legacy}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v1/admin/activity/most-active?"+tc.query, nil)
		(&AdminServiceClient{Activity: stub, Participation: stub}).MostActive(c)
		body := w.Body.String()
		if w.Code != tc.want || tc.want == 400 && stub.calls > 0 || w.Header().Get("Cache-Control") != "private, no-store" ||
			strings.Contains(body, "secret") || strings.Contains(body, "private") || tc.want == 200 && !strings.Contains(body, `"members":[]`) {
			t.Errorf("%+v got %d %s", tc, w.Code, body)
		}
	}
}
