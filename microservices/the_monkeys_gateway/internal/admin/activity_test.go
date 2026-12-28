package admin

import (
	"context"
	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"github.com/the-monkeys/the_monkeys/constants"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/structpb"
	"net/http/httptest"
	"testing"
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
