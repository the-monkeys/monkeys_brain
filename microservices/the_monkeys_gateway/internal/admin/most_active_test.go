package admin

import (
	"context"
	blog "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"google.golang.org/protobuf/types/known/anypb"
	"io"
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
	if req.ReviewAccount != "" {
		return &user.AdminActiveUsersResp{
			Total: 1, Members: []*user.AdminActiveMember{{AccountId: "member", ArticlesRead: 1, Replies: 1}},
			Entries: []*user.AdminActivityEntry{{Item: "a1", Kind: "article_read", Points: 1}, {Item: "a1", Kind: "article_reply", Points: 1}},
		}, nil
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
		{"period=week&account_id=", false, 400}, {"period=week&account_id=*&offset=1", false, 400},
		{"period=week&account_id=a&account_id=b", false, 400}, {"period=week&offset=1", false, 400},
		{"period=week&account_id=member&offset=-1", false, 400}, {"period=week&account_id=member&offset=10", false, 409},
		{"period=week&account_id=unranked", false, 409},
		{"period=week&details=1", false, 400}, {"period=week&account_id=member&details=0", false, 400},
		{"period=week&account_id=member&details=1&details=1", false, 400},
		{"period=week&account_id=unranked&details=1", false, 409},
	} {
		stub := &rankingStub{legacy: tc.legacy}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v1/admin/activity/most-active?"+tc.query, nil)
		(&AdminServiceClient{Activity: stub, Participation: stub}).MostActive(c)
		body := w.Body.String()
		if w.Code != tc.want || tc.want == 400 && stub.calls > 0 || w.Header().Get("Cache-Control") != "private, no-store" ||
			strings.Contains(body, "secret") || strings.Contains(body, "a1") || strings.Contains(body, "private") || tc.want == 200 && !strings.Contains(body, `"members":[]`) {
			t.Errorf("%+v got %d %s", tc, w.Code, body)
		}
	}
}

type titleStub struct{ blog.BlogServiceClient }
type titleStream struct {
	grpc.ServerStreamingClient[anypb.Any]
	sent bool
}

func (titleStub) MetaGetBlogsByBlogIds(_ context.Context, in *blog.BlogListReq, _ ...grpc.CallOption) (grpc.ServerStreamingClient[anypb.Any], error) {
	if len(in.BlogIds) != 1 || in.BlogIds[0] != "a1" || in.IsDraft {
		panic("unexpected title lookup")
	}
	return &titleStream{}, nil
}
func (s *titleStream) Recv() (*anypb.Any, error) {
	if s.sent {
		return nil, io.EOF
	}
	s.sent = true
	return &anypb.Any{Value: []byte(`{"blogs":[{"blog_id":"a1","title":"<b>Science</b> &amp; art","body":"private"}]}`)}, nil
}

func TestMemberReview(t *testing.T) {
	for _, client := range []blog.BlogServiceClient{nil, titleStub{}} {
		stub := &rankingStub{}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v1/admin/activity/most-active?period=week&account_id=member", nil)
		(&AdminServiceClient{Activity: stub, Participation: stub, Blogs: client}).MostActive(c)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, `"review"`) || strings.Count(body, `"item":"a1"`) != 2 || strings.Contains(body, "private") || strings.Contains(body, "secret") || (client != nil && strings.Count(body, "Science") != 2) {
			t.Fatalf("review: %d %s", w.Code, body)
		}
	}
}

func TestMatchReadOpens(t *testing.T) {
	at := time.Date(2026, 12, 27, 18, 32, 30, 0, time.UTC)
	day := "2026-12-28"
	req := &user.AdminActiveUsersReq{ReviewAccount: "m", Reads: []*user.AdminEngagedRead{
		{AccountId: "m", Day: day, Kind: "discussion_duration", Item: "x", FirstMs: at.UnixMilli()},
		{AccountId: "other", Day: day, Kind: "read_duration", Item: "x", FirstMs: at.UnixMilli()},
	}}
	entries := []*user.AdminActivityEntry{
		{Day: day, Kind: "article_read", Item: "x"}, {Day: day, Kind: "discussion_reply", Item: "x"},
		{Day: day, Kind: "discussion_read", Item: "x"}, {Day: "2026-12-27", Kind: "discussion_read", Item: "x"},
	}
	value := func(action, session, item string, delta int) *structpb.Value {
		row, err := structpb.NewValue(map[string]any{"action": action, "signed": true, "session": session, "item": item, "at": at.Add(time.Duration(delta) * time.Millisecond).Format(time.RFC3339Nano), "duration_ms": 11000})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	rows := []*structpb.Value{
		value("discussion_duration", "d1-later", "x", 1), value("read_discussion", "d1-later", "x", 0),
		value("read_duration", "r1-first", "x", 0), value("read_blog", "r1-first", "x", 0),
		value("discussion_duration", "d1-first", "x", 0), value("read_discussion", "d1-first", "y", 0),
	}
	if len(matchOpens(req, entries, rows)) != 0 {
		t.Fatal("joined by proximity or wrong item/account")
	}
	rows[5] = value("read_discussion", "d1-first", "x", -11000)
	m := matchOpens(req, entries, rows)
	if len(m) != 1 || m[0].position != 2 || m[0].open["session"].GetStringValue() != "d1-first" {
		t.Fatal("wrong day, action or session")
	}
	rows[0] = value("discussion_duration", "d1-later", "x", 0)
	if len(matchOpens(req, entries, rows)) != 0 {
		t.Fatal("ambiguous time")
	}
}
