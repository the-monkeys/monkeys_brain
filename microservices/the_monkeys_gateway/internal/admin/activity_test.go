package admin

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	userpb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"github.com/the-monkeys/the_monkeys/constants"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/structpb"
)

type staffActivityStub struct {
	pb.ActivityServiceClient
	calls       int
	wantArticle string
	legacy      bool
}

func (s *staffActivityStub) GetContentAnalytics(ctx context.Context, req *pb.GetContentAnalyticsRequest, _ ...grpc.CallOption) (*pb.GetContentAnalyticsResponse, error) {
	s.calls++
	if _, ok := ctx.Deadline(); !ok || req.ContentId != s.wantArticle || req.ContentType != "staff_article_activity" || req.TimeRange != "7d" {
		panic("unexpected request")
	}
	data, _ := structpb.NewStruct(map[string]any{"opens": 42})
	if !s.legacy && s.wantArticle != "" {
		data.Fields["article_id"] = structpb.NewStringValue(s.wantArticle)
	}
	return &pb.GetContentAnalyticsResponse{StatusCode: 200, AnalyticsSummary: data}, nil
}
func TestStaffArticleFilter(t *testing.T) {
	for _, tc := range []struct {
		query  string
		legacy bool
		want   int
	}{
		{"article_id=lxd9so", false, 200},
		{"article_id=lxd9so", true, 503},
		{"article_id=*", false, 400},
		{"article_id=", false, 400},
		{"article_id=abc&article_id=lxd9so", false, 400},
		{"article_id=abc%2Fdef", false, 400},
		{"article_id=%zz", false, 400},
	} {
		stub := &staffActivityStub{wantArticle: "lxd9so", legacy: tc.legacy}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v1/admin/activity?"+tc.query, nil)
		(&AdminServiceClient{Activity: stub}).GetArticleActivity(c)
		if w.Code != tc.want || (tc.want == 400 && stub.calls != 0) {
			t.Errorf("%s: %d %s", tc.query, w.Code, w.Body)
		}
	}
}
func TestStaffActivityBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	log := zap.NewNop().Sugar()
	for _, tc := range []struct {
		peer, forwarded, role, window string
		want                          int
	}{
		{"203.0.113.4:1", "127.0.0.1", constants.RoleAdmin, "7d", 403},
		{"10.0.0.1:1", "127.0.0.1, 203.0.113.4", constants.RoleAdmin, "7d", 403},
		{"127.0.0.1:1", "", "", "7d", 401},
		{"127.0.0.1:1", "", constants.RoleSupport, "7d", 403},
		{"127.0.0.1:1", "", constants.RoleCommunity, "7d", 403},
		{"127.0.0.1:1", "", constants.RoleAdmin, "all", 400},
		{"192.168.0.4:1", "", constants.RoleAdmin, "7d", 200},
	} {
		r := gin.New()
		stub := &staffActivityStub{}
		group := r.Group("/api/v1/admin", LocalNetworkMiddleware(log), func(c *gin.Context) {
			if tc.role != "" {
				c.Set("accountId", "local")
				c.Set("userName", "test")
				c.Set("user_role", tc.role)
			}
		})
		registerStaffRoutes(group, &AdminServiceClient{Activity: stub}, log)
		if tc.want != 200 {
			for _, suffix := range []string{"actions?bad=" + tc.window, "referrals?range=" + tc.window, "most-active?period=" + tc.window} {
				check := httptest.NewRequest("GET", "/api/v1/admin/activity/"+suffix, nil)
				check.RemoteAddr = tc.peer
				if tc.forwarded != "" {
					check.Header.Set("X-Forwarded-For", tc.forwarded)
				}
				out := httptest.NewRecorder()
				r.ServeHTTP(out, check)
				if out.Code != tc.want || stub.calls != 0 {
					t.Fatalf("%s: %d, want %d", suffix, out.Code, tc.want)
				}
			}
		}
		req := httptest.NewRequest("GET", "/api/v1/admin/activity?range="+tc.window, nil)
		req.RemoteAddr = tc.peer
		if tc.forwarded != "" {
			req.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.want || (tc.want != 200 && stub.calls != 0) || (tc.want == 200 && (stub.calls != 1 || w.Header().Get("Cache-Control") != "no-store" || w.Body.String() != `{"opens":42}`)) {
			t.Errorf("%+v: %d %s", tc, w.Code, w.Body)
		}
	}
}

type staffReadersStub struct{ userpb.UserServiceClient }

type readerSearchStream struct {
	userpb.UserService_SearchUserClient
	sent bool
}

func (staffReadersStub) SearchUser(ctx context.Context, _ ...grpc.CallOption) (userpb.UserService_SearchUserClient, error) {
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 3*time.Second {
		panic("unbounded reader search")
	}
	return &readerSearchStream{}, nil
}

func (s *readerSearchStream) Send(req *userpb.UserDetailReq) error {
	if req.SearchTerm != "reader" || req.Limit != 10 {
		panic("unexpected search")
	}
	return nil
}

func (s *readerSearchStream) CloseSend() error { return nil }

func (s *readerSearchStream) Recv() (*userpb.FollowerFollowingResp, error) {
	if s.sent {
		return nil, io.EOF
	}
	s.sent = true
	return &userpb.FollowerFollowingResp{Users: []*userpb.User{{AccountId: "1", Username: "reader", FirstName: "Test", Bio: "private"}}}, nil
}

func TestStaffReaderLookup(t *testing.T) {
	for _, q := range []string{"%40reader", "", "%25", "___"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/search?q="+q, nil)
		(&AdminServiceClient{Client: staffReadersStub{}}).SearchReaders(c)
		if q == "%40reader" {
			if w.Code != 200 || strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), "Test") {
				t.Fatal(w.Code, w.Body.String())
			}
		} else if w.Code != 400 {
			t.Error(q, w.Code)
		}
	}
}

func (staffReadersStub) GetBatchUserDetails(_ context.Context, req *userpb.GetBatchUserDetailsReq, _ ...grpc.CallOption) (*userpb.GetBatchUserDetailsRes, error) {
	if len(req.AccountIds) != 2 {
		panic("not batched")
	}
	return &userpb.GetBatchUserDetailsRes{Users: []*userpb.UserDetailsResp{
		{AccountId: "b", Username: "second", Location: "secret"},
		{AccountId: "a", Username: "first", Bio: "secret"},
	}}, nil
}

func TestReaderJoinByID(t *testing.T) {
	report, _ := structpb.NewStruct(map[string]any{"readers": []any{map[string]any{"account_id": "a", "engaged": 3, "device": "secret"}, map[string]any{"account_id": "b", "engaged": 2}}})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	(&AdminServiceClient{Client: staffReadersStub{}}).writeReaders(context.Background(), c, "", report)
	s := w.Body.String()
	if w.Code != 200 || strings.Contains(s, "secret") || !strings.Contains(s, "first") || strings.Index(s, "second") < strings.Index(s, "first") {
		t.Fatal(s)
	}
}

func TestStaffReaderPermissions(t *testing.T) {
	log := zap.NewNop().Sugar()
	router := gin.New()
	group := router.Group("/admin", LocalNetworkMiddleware(log), func(c *gin.Context) {
		c.Set("accountId", "local")
		c.Set("userName", "test")
		c.Set("user_role", constants.RoleCommunity)
	})
	registerStaffRoutes(group, &AdminServiceClient{}, log)
	for _, path := range []string{"/admin/activity/readers", "/admin/activity/readers/search?q=local", "/admin/activity/opens?article_id=abc"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "127.0.0.1:80"
		router.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Error(w.Code)
		}
	}
}
