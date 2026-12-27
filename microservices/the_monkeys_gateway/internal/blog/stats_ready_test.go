package blog

import (
	"context"
	"github.com/gin-gonic/gin"
	a "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	b "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"
	"net/http/httptest"
	"testing"
)

type startingBlog struct {
	b.BlogServiceClient
	err error
}

func (s startingBlog) GetBlog(context.Context, *b.BlogReq, ...grpc.CallOption) (*anypb.Any, error) {
	return &anypb.Any{Value: []byte("{}")}, s.err
}

type startingActivity struct {
	a.ActivityServiceClient
	err  error
	code int32
}

func (s startingActivity) GetContentAnalytics(context.Context, *a.GetContentAnalyticsRequest, ...grpc.CallOption) (*a.GetContentAnalyticsResponse, error) {
	return &a.GetContentAnalyticsResponse{StatusCode: s.code}, s.err
}
func TestStatsDependencies(t *testing.T) {
	down := status.Error(codes.Unavailable, "not serving")
	for _, tc := range []struct {
		blog, activity error
		code           int32
		want           int
	}{
		{down, nil, 0, 503}, {nil, down, 0, 503}, {nil, nil, 500, 503}, {status.Error(codes.NotFound, "missing"), nil, 0, 404}, {nil, nil, 200, 200},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/x/stats", nil)
		c.Params = gin.Params{{Key: "blog_id", Value: "x"}}
		svc := BlogServiceClient{Client: startingBlog{err: tc.blog}, ActivityCli: startingActivity{err: tc.activity, code: tc.code}, log: zap.NewNop().Sugar()}
		svc.GetBlogStats(c)
		if w.Code != tc.want || (tc.want == 503 && w.Header().Get("Retry-After") == "") {
			t.Errorf("want %d got %d %s", tc.want, w.Code, w.Body)
		}
	}
}
