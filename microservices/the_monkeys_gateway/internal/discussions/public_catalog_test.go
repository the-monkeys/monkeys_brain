package discussions

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http/httptest"
	"testing"
)

type catalogSvc struct {
	pb.DiscussionServiceClient
	calls    int
	before   string
	response *pb.PublicDiscussionCatalogResp
	err      error
}

func (s *catalogSvc) PublicDiscussionCatalog(_ context.Context, req *pb.PublicDiscussionCatalogReq, _ ...grpc.CallOption) (*pb.PublicDiscussionCatalogResp, error) {
	s.calls++
	s.before = req.BeforeId
	return s.response, s.err
}
func TestPublicCatalogRouteContractAndRateBudget(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &catalogSvc{}
	r := gin.New()
	registerPublicCatalog(r.Group("/api/v1/discussions", rateLimit(rateRead)), &Client{svc: svc})
	r.GET("/api/v1/discussions/:id", func(c *gin.Context) { c.Status(418) })
	cursor := ""
	count := 0
	for page := 0; page < 3; page++ {
		ids := []string{}
		for i := 0; i < 1000 && count < 2401; i++ {
			ids = append(ids, fmt.Sprintf("post%d", count))
			count++
		}
		svc.response = &pb.PublicDiscussionCatalogResp{DiscussionIds: ids}
		if count < 2401 {
			svc.response.NextCursor = ids[len(ids)-1]
		}
		path := "/api/v1/discussions/public-catalog"
		if cursor != "" {
			path += "?before_id=" + cursor
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Cookie", "mat=ignored")
		r.ServeHTTP(w, req)
		if w.Code != 200 || svc.before != cursor || w.Header().Get("X-RateLimit-Limit") != "120" {
			t.Fatalf("code=%d before=%q body=%s", w.Code, svc.before, w.Body.String())
		}
		var body struct {
			IDs  []string `json:"discussion_ids"`
			Next string   `json:"next_cursor"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.IDs) != len(ids) {
			t.Fatal(err, w.Body.String())
		}
		cursor = body.Next
	}
	if count != 2401 || cursor != "" || svc.calls != 3 {
		t.Fatalf("count=%d cursor=%q calls=%d", count, cursor, svc.calls)
	}
	for i := 3; i < 121; i++ {
		svc.response = &pb.PublicDiscussionCatalogResp{}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/discussions/public-catalog", nil))
		if i == 3 && (w.Code != 200 || w.Body.String() != `{"discussion_ids":[]}`) {
			t.Fatal(w.Code, w.Body.String())
		}
		if i == 120 && w.Code != 429 {
			t.Fatal(w.Code)
		}
	}
}
func TestPublicCatalogRouteRejectsMalformedAndUnavailable(t *testing.T) {
	for _, tc := range []struct {
		query       string
		err         error
		want, calls int
	}{
		{"?before_id=bad%2Fid", nil, 400, 0}, {"?before_id=a&before_id=b", nil, 400, 0},
		{"?limit=100000", nil, 400, 0}, {"?account_id=owner", nil, 400, 0},
		{"", status.Error(codes.Unimplemented, "old service"), 503, 1}, {"", status.Error(codes.Unavailable, "policy unavailable"), 503, 1},
	} {
		t.Run(tc.query+fmt.Sprint(tc.want), func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			svc := &catalogSvc{err: tc.err}
			r := gin.New()
			registerPublicCatalog(r.Group("/api/v1/discussions"), &Client{svc: svc})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/discussions/public-catalog"+tc.query, nil))
			if w.Code != tc.want || svc.calls != tc.calls {
				t.Fatalf("code=%d calls=%d body=%s", w.Code, svc.calls, w.Body.String())
			}
		})
	}
}

func TestPublicCatalogRouteRejectsMalformedServicePages(t *testing.T) {
	for _, res := range []*pb.PublicDiscussionCatalogResp{
		nil, {DiscussionIds: []string{"a", "a"}},
		{DiscussionIds: []string{"bad/id"}},
		{DiscussionIds: []string{"a"}, NextCursor: "other"},
		{DiscussionIds: make([]string, 1001)},
	} {
		gin.SetMode(gin.TestMode)
		svc := &catalogSvc{response: res}
		r := gin.New()
		registerPublicCatalog(r.Group("/api/v1/discussions"), &Client{svc: svc})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/discussions/public-catalog", nil))
		if w.Code != 503 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
