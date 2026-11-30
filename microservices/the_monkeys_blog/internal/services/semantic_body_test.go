package services

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/database"
	"go.uber.org/zap"
)

type semanticBodyStore struct {
	database.ElasticsearchStorage
	body     map[string]any
	metadata map[string]any
}

func (s *semanticBodyStore) GetBlogByBlogId(context.Context, string, bool) (map[string]any, error) {
	return s.body, nil
}

func (s *semanticBodyStore) GetBlogsOfUsersByAccountIds(context.Context, []string, int32, int32) ([]map[string]any, error) {
	return []map[string]any{s.body}, nil
}
func (s *semanticBodyStore) GetPublishedBlogsByGroupSlug(context.Context, string, bool, int32, int32) ([]map[string]any, error) {
	return []map[string]any{s.body}, nil
}
func (s *semanticBodyStore) GetBlogsByTags(context.Context, []string, bool, int32, int32) ([]map[string]any, error) {
	return []map[string]any{s.body}, nil
}
func (s *semanticBodyStore) GetBlogsByAccountId(context.Context, string, bool, bool, int32, int32) ([]map[string]any, error) {
	return []map[string]any{s.body}, nil
}
func (s *semanticBodyStore) DoesBlogExist(context.Context, string) (bool, map[string]any, error) {
	return true, s.body, nil
}
func (s *semanticBodyStore) GetBlogsByBlogIdsV2(context.Context, []string, int32, int32) ([]map[string]any, error) {
	return []map[string]any{s.body}, nil
}
func (s *semanticBodyStore) GetAllPublishedBlogsLatestFirst(context.Context, int, int) ([]map[string]any, error) {
	return []map[string]any{s.body}, nil
}
func (s *semanticBodyStore) GetBlogsMetadataByTags(context.Context, []string, bool, int32, int32) ([]map[string]any, int, error) {
	return []map[string]any{s.metadata}, 1, nil
}
func (s *semanticBodyStore) GetBlogsMetaByAccountId(context.Context, string, bool, bool, bool, int32, int32) ([]map[string]any, int, error) {
	return []map[string]any{s.metadata}, 1, nil
}
func (s *semanticBodyStore) GetBlogsMetaByBlogIdsV2(context.Context, []string, bool, int32, int32) ([]map[string]any, int, error) {
	return []map[string]any{s.metadata}, 1, nil
}

func semanticBodyFixture() map[string]any {
	return map[string]any{
		"blog_id":          "article-1",
		"owner_account_id": "author-1",
		"audience":         "group_only",
		"group_slug":       "private-community",
		"is_draft":         false,
		"blog": map[string]any{
			"blocks": []any{
				map[string]any{"type": "paragraph", "data": map[string]any{"text": "Original author copy"}},
				map[string]any{"type": "unknown-author-block", "data": map[string]any{"topic_senses": "authored nested value"}},
			},
		},
		"tags":                 []any{"Model", "C++"},
		"unknown_author_field": map[string]any{"keep": true},
		"topic_semantics":      map[string]any{"source_revision": "untrusted"},
		"topic_senses":         []any{map[string]any{"id": "untrusted-sense"}},
		"action":               "legacy-action",
		"Ip":                   "legacy-address",
		"Client":               "legacy-client",
	}
}

func assertSemanticBodyResponse(t *testing.T, got map[string]any) {
	t.Helper()
	for _, key := range []string{"topic_semantics", "topic_senses", "action", "Ip", "Client"} {
		if _, exists := got[key]; exists {
			t.Errorf("response contains %s", key)
		}
	}
	want := semanticBodyFixture()
	for _, key := range []string{"topic_semantics", "topic_senses", "action", "Ip", "Client"} {
		delete(want, key)
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("author or visibility fields changed: got %#v", got)
	}
}

func TestV2TracksOrdinaryReadsButNotExactMaintenanceRead(t *testing.T) {
	const maintenanceUA = "Monkeys-Topic-Semantics-Bot/1.0"
	tests := []struct {
		name  string
		req   *pb.BlogReq
		track bool
	}{
		{"nil request", nil, true},
		{"empty user agent", &pb.BlogReq{}, true},
		{"ordinary client", &pb.BlogReq{UserAgent: "Mozilla/5.0"}, true},
		{"different version", &pb.BlogReq{UserAgent: "Monkeys-Topic-Semantics-Bot/2.0"}, true},
		{"different case", &pb.BlogReq{UserAgent: "monkeys-topic-semantics-bot/1.0"}, true},
		{"added suffix", &pb.BlogReq{UserAgent: maintenanceUA + " browser"}, true},
		{"exact public maintenance read", &pb.BlogReq{UserAgent: maintenanceUA}, false},
		{"draft activity is retained", &pb.BlogReq{UserAgent: maintenanceUA, IsDraft: true}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldTrackBlogRead(tt.req); got != tt.track {
				t.Errorf("shouldTrackBlogRead = %v, want %v", got, tt.track)
			}
		})
	}
}

func TestV2GetBlogRemovesReservedSemanticFields(t *testing.T) {
	store := &semanticBodyStore{body: semanticBodyFixture()}
	svc := &BlogService{osClient: store, logger: zap.NewNop().Sugar()}
	response, err := svc.GetBlog(context.Background(), &pb.BlogReq{
		BlogId: "article-1", UserAgent: "Monkeys-Topic-Semantics-Bot/1.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(response.Value, &got); err != nil {
		t.Fatal(err)
	}
	assertSemanticBodyResponse(t, got)
	if !reflect.DeepEqual(store.body, semanticBodyFixture()) {
		t.Error("response filtering mutated the storage row")
	}
}

func TestV2BodyListsRemoveReservedSemanticFields(t *testing.T) {
	type call func(*BlogService, *homepageServerStream) error
	cases := map[string]call{
		"following": func(s *BlogService, stream *homepageServerStream) error {
			return s.BlogsOfFollowingAccounts(&pb.FollowingAccounts{AccountIds: []string{"author-1"}}, stream)
		},
		"group": func(s *BlogService, stream *homepageServerStream) error {
			return s.GetBlogs(&pb.GetBlogsReq{GroupSlug: "private-community", IncludeGroupOnly: true}, stream)
		},
		"tags": func(s *BlogService, stream *homepageServerStream) error {
			return s.GetBlogs(&pb.GetBlogsReq{Tags: []string{"C++"}}, stream)
		},
		"account drafts": func(s *BlogService, stream *homepageServerStream) error {
			return s.GetBlogs(&pb.GetBlogsReq{AccountId: "author-1", IsDraft: true}, stream)
		},
		"account published": func(s *BlogService, stream *homepageServerStream) error {
			return s.GetBlogs(&pb.GetBlogsReq{AccountId: "author-1"}, stream)
		},
		"IDs": func(s *BlogService, stream *homepageServerStream) error {
			return s.GetBlogsBySlice(&pb.GetBlogsBySliceReq{BlogIds: []string{"article-1"}}, stream)
		},
		"latest bodies": func(s *BlogService, stream *homepageServerStream) error {
			return s.MetaGetFeedBlogs(&pb.BlogListReq{}, stream)
		},
		"feed bodies by tags": func(s *BlogService, stream *homepageServerStream) error {
			return s.MetaGetFeedBlogs(&pb.BlogListReq{Tags: []string{"C++"}}, stream)
		},
	}
	for name, invoke := range cases {
		t.Run(name, func(t *testing.T) {
			store := &semanticBodyStore{body: semanticBodyFixture()}
			svc := &BlogService{osClient: store, logger: zap.NewNop().Sugar()}
			stream := &homepageServerStream{ctx: context.Background()}
			if err := invoke(svc, stream); err != nil {
				t.Fatal(err)
			}
			var rows []map[string]any
			if stream.payload == nil {
				t.Fatal("response was not sent")
			}
			if err := json.Unmarshal(stream.payload.Value, &rows); err != nil || len(rows) != 1 {
				t.Fatalf("expected one response row: %v", err)
			}
			assertSemanticBodyResponse(t, rows[0])
			if !reflect.DeepEqual(store.body, semanticBodyFixture()) {
				t.Error("response filtering mutated the storage row")
			}
		})
	}
}

func TestV2MetadataListsPreserveVerifiedTopicSenses(t *testing.T) {
	type call func(*BlogService, *homepageServerStream) error
	cases := map[string]call{
		"tag metadata": func(s *BlogService, stream *homepageServerStream) error {
			return s.GetBlogsMetadata(&pb.BlogListReq{Tags: []string{"Model"}}, stream)
		},
		"account metadata": func(s *BlogService, stream *homepageServerStream) error {
			return s.MetaGetUsersBlogs(&pb.BlogListReq{AccountId: "author-1"}, stream)
		},
		"ID metadata": func(s *BlogService, stream *homepageServerStream) error {
			return s.MetaGetBlogsByBlogIds(&pb.BlogListReq{BlogIds: []string{"article-1"}}, stream)
		},
	}
	metadata := map[string]any{
		"blog_id": "article-1",
		"topic_senses": []any{map[string]any{
			"id": "verified", "slug": "ai-model", "label": "AI model", "category": "Technology",
			"topic_id": float64(7), "topic_label": "Model",
		}},
	}
	for name, invoke := range cases {
		t.Run(name, func(t *testing.T) {
			store := &semanticBodyStore{body: semanticBodyFixture(), metadata: metadata}
			svc := &BlogService{osClient: store, logger: zap.NewNop().Sugar()}
			stream := &homepageServerStream{ctx: context.Background()}
			if err := invoke(svc, stream); err != nil {
				t.Fatal(err)
			}
			if stream.payload == nil {
				t.Fatal("response was not sent")
			}
			var got struct {
				Total int              `json:"total_blogs"`
				Blogs []map[string]any `json:"blogs"`
			}
			if err := json.Unmarshal(stream.payload.Value, &got); err != nil {
				t.Fatal(err)
			}
			if got.Total != 1 || !reflect.DeepEqual(got.Blogs, []map[string]any{metadata}) {
				t.Errorf("verified metadata response changed: %#v", got)
			}
		})
	}
}
