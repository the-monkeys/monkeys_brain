package blog

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/anypb"
)

func TestTopicPageHTTPContractAndOldBackendFailure(t *testing.T) {
	for _, version := range []string{topicfeed.Version, ""} {
		reads, calls := 0, 0
		tr := metadataTransport{open: func(ctx context.Context) (grpc.ClientStream, error) {
			calls++
			md, _ := metadata.FromOutgoingContext(ctx)
			var options topicfeed.Request
			if len(md.Get(topicfeed.MetadataKey)) != 1 || json.Unmarshal([]byte(md.Get(topicfeed.MetadataKey)[0]), &options) != nil || options.Sense != "ai-model" {
				t.Fatal("missing topic options")
			}
			return &metadataStream{ctx: ctx, send: func(req *pb.BlogListReq) {
				if req.Limit != 24 || req.Offset != 0 || req.AccountId != "" || len(req.Tags) != 1 || req.Tags[0] != "Model" {
					t.Fatal("wrong topic scope")
				}
			}, recv: func(reply *anypb.Any) error {
				reads++
				if reads > 1 {
					return io.EOF
				}
				reply.Value, _ = json.Marshal(topicfeed.Page{Blogs: []map[string]any{}, Version: version})
				return nil
			}}, nil
		}}
		asc := &BlogServiceClient{Client: pb.NewBlogServiceClient(tr)}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v2/blog/topic-feed?tag=Model&sense=ai-model&limit=24", nil)
		asc.GetTopicPage(c)
		want := 200
		if version == "" {
			want = 503
		}
		if w.Code != want || calls != 1 {
			t.Fatalf("status=%d want=%d calls=%d", w.Code, want, calls)
		}
	}
}

func TestTopicPageAcceptsLargeCategoryPOST(t *testing.T) {
	tags := make([]string, 1145)
	for i := range tags {
		tags[i] = "Topic"
	}
	reads := 0
	tr := metadataTransport{open: func(ctx context.Context) (grpc.ClientStream, error) {
		return &metadataStream{ctx: ctx, send: func(req *pb.BlogListReq) {
			if len(req.Tags) != 1145 || req.Limit != 24 {
				t.Fatal("POST lost category membership")
			}
		}, recv: func(reply *anypb.Any) error {
			reads++
			if reads > 1 {
				return io.EOF
			}
			reply.Value = []byte(`{"blogs":[],"topic_page_version":"1"}`)
			return nil
		}}, nil
	}}
	body, _ := json.Marshal(topicfeed.Request{Tags: tags})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v2/blog/topic-feed?limit=24", strings.NewReader(string(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	(&BlogServiceClient{Client: pb.NewBlogServiceClient(tr)}).GetTopicPage(c)
	if w.Code != 200 || reads != 2 {
		t.Fatalf("large category POST failed: status=%d", w.Code)
	}
}
