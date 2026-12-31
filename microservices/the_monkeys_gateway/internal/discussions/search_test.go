package discussions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type searchClient struct {
	pb.DiscussionServiceClient
	req    *pb.ListDiscussionsReq
	old    bool
	budget time.Duration
}

func (s *searchClient) ListDiscussions(ctx context.Context, req *pb.ListDiscussionsReq, _ ...grpc.CallOption) (*pb.ListDiscussionsResp, error) {
	s.req = req
	deadline, _ := ctx.Deadline()
	s.budget = time.Until(deadline)
	if req.SearchQuery == "slow" {
		return nil, status.Error(codes.DeadlineExceeded, "deadline")
	}
	return &pb.ListDiscussionsResp{SearchApplied: !s.old, SearchReplies: req.SearchReplies}, nil
}

func TestSearchIsPublicBoundedAndFailsClosedOnOldService(t *testing.T) {
	for _, tc := range []struct {
		q    string
		old  bool
		code int
	}{
		{"?q=local&tab=replies&before_id=previous&accountId=forged", false, 200},
		{"?q=slow", false, 504}, {"?q=local", true, 503}, {"?q=", false, 400}, {"?q=a", false, 400}, {"?q=hello&tab=all", false, 400},
	} {
		s := &searchClient{old: tc.old}
		c := &Client{svc: s, log: zap.NewNop().Sugar()}
		r := gin.New()
		r.GET("/search", c.Search)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/search"+tc.q, nil))
		if w.Code != tc.code || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal(tc, w.Code)
		}
		if tc.code == 200 && (s.budget < 4*time.Second || s.budget > 5*time.Second) {
			t.Fatalf("discussion search budget %v", s.budget)
		}
		if tc.code == 400 && s.req != nil {
			t.Fatal("invalid request reached service")
		}
		if tc.code == 200 && (s.req.GetSearchQuery() != "local" || !s.req.GetSearchReplies() || s.req.GetBeforePublicId() != "previous" || s.req.GetAccountId() != "") {
			t.Fatal("wrong search scope")
		}
	}
}
