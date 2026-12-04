package services

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/database"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type topicPageStore struct {
	database.ElasticsearchStorage
	calls int
}

func (s *topicPageStore) GetTopicPage(ctx context.Context, request topicfeed.Request, limit int) (topicfeed.Page, error) {
	s.calls++
	if limit != 24 || len(request.Tags) != 1 || request.Tags[0] != "Model" || request.Sense != "ai-model" {
		panic("topic scope changed")
	}
	return topicfeed.Page{Blogs: []map[string]any{{"blog_id": "a"}}, Version: topicfeed.Version}, ctx.Err()
}
func TestTopicPageRPCPreservesScopeAndRejectsPrivateSelectors(t *testing.T) {
	for _, private := range []bool{false, true} {
		store := &topicPageStore{}
		svc := &BlogService{osClient: store}
		options, _ := json.Marshal(topicfeed.Request{Sense: "ai-model"})
		stream := &homepageServerStream{ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs(topicfeed.MetadataKey, string(options)))}
		req := &pb.BlogListReq{Tags: []string{"Model"}, Limit: 24, IncludeGroupOnly: private}
		err := svc.GetBlogsMetadata(req, stream)
		if private {
			if status.Code(err) != codes.InvalidArgument || store.calls != 0 {
				t.Fatalf("private request reached public query: %v", err)
			}
		} else if err != nil || store.calls != 1 {
			t.Fatalf("topic RPC failed: %v", err)
		}
	}
}
