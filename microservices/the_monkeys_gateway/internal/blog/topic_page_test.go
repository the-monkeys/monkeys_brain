package blog

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	moderationpb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"github.com/the-monkeys/the_monkeys/config"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/moderation"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/anypb"
)

type topicPolicy struct {
	moderationpb.ModerationServiceClient
	calls   int
	account string
	fail    bool
}

func (p *topicPolicy) Check(_ context.Context, req *moderationpb.CheckRequest, _ ...grpc.CallOption) (*moderationpb.CheckResponse, error) {
	p.calls++
	p.account = req.AccountId
	if p.fail {
		return nil, io.ErrUnexpectedEOF
	}
	out := &moderationpb.CheckResponse{}
	for _, target := range req.Targets {
		a := &moderationpb.Access{Target: target, Revision: 1, ScanStatus: "unknown"}
		if target.Id == "restricted" {
			a.IsNsfw = true
			a.Reason = "login_required"
		}
		if target.Id == "private" {
			a.Reason = "not_found"
			a.Revision = 0
			a.ScanStatus = ""
		}
		out.Items = append(out.Items, a)
	}
	return out, nil
}

func topicHTTP(t *testing.T, request topicfeed.Request, page topicfeed.Page, key string, policy *topicPolicy) (*httptest.ResponseRecorder, topicfeed.Request, int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var forwarded topicfeed.Request
	calls, reads := 0, 0
	tr := metadataTransport{open: func(ctx context.Context) (grpc.ClientStream, error) {
		calls++
		md, _ := metadata.FromOutgoingContext(ctx)
		if err := json.Unmarshal([]byte(md.Get(topicfeed.MetadataKey)[0]), &forwarded); err != nil {
			t.Fatal(err)
		}
		return &metadataStream{ctx: ctx, send: func(*pb.BlogListReq) {}, recv: func(reply *anypb.Any) error {
			reads++
			if reads > 1 {
				return io.EOF
			}
			reply.Value, _ = json.Marshal(page)
			return nil
		}}, nil
	}}
	asc := &BlogServiceClient{Client: pb.NewBlogServiceClient(tr), config: &config.Config{JWT: config.JWT{SecretKey: key}}}
	r := gin.New()
	r.Use(moderation.New(policy).Middleware(func(c *gin.Context) { c.Set("accountId", "adult-owner") }))
	r.POST("/api/v2/blog/topic-feed", asc.GetTopicPage)
	body, _ := json.Marshal(request)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/api/v2/blog/topic-feed", strings.NewReader(string(body))))
	return w, forwarded, calls
}

func installTopicTestFilter(c *gin.Context) {
	c.Set(moderation.TopicPageFilterKey, moderation.TopicPageFilter(func(rows []map[string]any) ([]map[string]any, error) { return rows, nil }))
}

func TestTopicPageCatalogScopeSurvivesRPCAndContinuation(t *testing.T) {
	request := topicfeed.Request{Catalog: true}
	raw, err := request.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"skipped"`)})
	if err != nil {
		t.Fatal(err)
	}
	w, forwarded, _ := topicHTTP(t, request, topicfeed.Page{Blogs: []map[string]any{}, Version: topicfeed.Version, NextCursor: raw}, "test-key", &topicPolicy{})
	if w.Code != 200 || !forwarded.Catalog {
		t.Fatal("catalog scope lost before RPC", w.Code, forwarded)
	}
	var public topicfeed.Page
	if json.Unmarshal(w.Body.Bytes(), &public) != nil || public.NextCursor == "" {
		t.Fatal(w.Body.String())
	}
	request.Cursor = public.NextCursor
	w, forwarded, _ = topicHTTP(t, request, topicfeed.Page{Blogs: []map[string]any{}, Version: topicfeed.Version}, "test-key", &topicPolicy{})
	if w.Code != 200 || !forwarded.Catalog || forwarded.Cursor != raw {
		t.Fatal("catalog continuation lost scope", w.Code, forwarded)
	}
}

func TestDirectorySearchScopeSurvivesGatewayAndCannotReuseAnotherSearchCursor(t *testing.T) {
	request := topicfeed.Request{Catalog: true, Search: "fashion", Tags: []string{"Runway"}}
	raw, err := request.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"position"`)})
	if err != nil {
		t.Fatal(err)
	}
	w, forwarded, _ := topicHTTP(t, request, topicfeed.Page{Blogs: []map[string]any{}, Version: topicfeed.Version, NextCursor: raw}, "key", &topicPolicy{})
	if w.Code != 200 || forwarded.Search != "fashion" {
		t.Fatalf("search lost before RPC: %d %+v", w.Code, forwarded)
	}
	var page topicfeed.Page
	if json.Unmarshal(w.Body.Bytes(), &page) != nil {
		t.Fatal(w.Body.String())
	}
	request.Cursor = page.NextCursor
	request.Search = "technology"
	w, _, calls := topicHTTP(t, request, topicfeed.Page{Blogs: []map[string]any{}, Version: topicfeed.Version}, "key", &topicPolicy{})
	if w.Code != 400 || calls != 0 {
		t.Fatal("public cursor crossed global search scope", w.Code, calls)
	}
}

func TestTopicPagePublicCursorIsConfidentialAndAuthenticated(t *testing.T) {
	request := topicfeed.Request{Tags: []string{"Go"}}
	raw, err := request.Continue([]json.RawMessage{json.RawMessage(`"2026-01-01T00:00:00Z"`), json.RawMessage(`"private-skipped-row"`)})
	if err != nil {
		t.Fatal(err)
	}
	page := topicfeed.Page{Blogs: []map[string]any{}, Version: topicfeed.Version, NextCursor: raw}
	w, _, _ := topicHTTP(t, request, page, "test-only-secret", &topicPolicy{})
	var public topicfeed.Page
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &public) != nil || public.NextCursor == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	encoded := strings.TrimPrefix(public.NextCursor, "tp1_")
	decoded, _ := base64.RawURLEncoding.DecodeString(encoded)
	if public.NextCursor == raw || strings.Contains(string(decoded), "private-skipped-row") || strings.Contains(string(decoded), "2026-01-01") {
		t.Fatal("internal sort escaped public cursor")
	}
	if len(public.NextCursor) > 4096 || !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(public.NextCursor) {
		t.Fatal("public cursor is incompatible with topic URLs")
	}
	request.Cursor = public.NextCursor
	w, forwarded, _ := topicHTTP(t, request, topicfeed.Page{Blogs: []map[string]any{}, Version: topicfeed.Version}, "test-only-secret", &topicPolicy{})
	if w.Code != 200 || forwarded.Cursor != raw {
		t.Fatal("sealed cursor did not resume internal pagination", w.Code)
	}
	for _, tc := range []struct {
		name    string
		request topicfeed.Request
		key     string
	}{
		{"legacy", topicfeed.Request{Tags: []string{"Go"}, Cursor: raw}, "test-only-secret"},
		{"prefixed-legacy", topicfeed.Request{Tags: []string{"Go"}, Cursor: "tp1_" + raw}, "test-only-secret"},
		{"scope", topicfeed.Request{Tags: []string{"Rust"}, Cursor: public.NextCursor}, "test-only-secret"},
		{"tampered", topicfeed.Request{Tags: []string{"Go"}, Cursor: public.NextCursor + "x"}, "test-only-secret"},
		{"wrong-key", request, "other-key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _, calls := topicHTTP(t, tc.request, page, tc.key, &topicPolicy{})
			if w.Code != 400 || calls != 0 {
				t.Fatal(w.Code, calls, w.Body.String())
			}
		})
	}
	w, _, calls := topicHTTP(t, topicfeed.Request{Tags: []string{"Go"}}, page, "", &topicPolicy{})
	if w.Code != 503 || calls != 0 {
		t.Fatal("missing cursor key did not fail closed", w.Code, calls)
	}
}

func TestTopicPageDisplaysOnlyCurrentlyApprovedSpelling(t *testing.T) {
	request := topicfeed.Request{Tags: []string{"data science"}, Slug: "data-science"}
	raw, _ := request.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"prior"`)}, "DATA--SCIENCE")
	client := &BlogServiceClient{config: &config.Config{JWT: config.JWT{SecretKey: "test-key"}}}
	cipher, err := client.topicCursorCipher()
	if err != nil {
		t.Fatal(err)
	}
	request.Cursor, err = sealTopicCursor(cipher, raw)
	if err != nil {
		t.Fatal(err)
	}
	response, _, _ := topicHTTP(t, request, topicfeed.Page{Version: topicfeed.Version, Blogs: []map[string]any{{"blog_id": "current", "tags": []string{"Data Science"}}}}, "test-key", &topicPolicy{})
	var page topicfeed.Page
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Topic != "Data Science" {
		t.Fatalf("unapproved historical spelling returned: %s", response.Body.String())
	}
}

func TestTopicPagePublicCursorIsStableForSamePosition(t *testing.T) {
	request := topicfeed.Request{Tags: []string{"Go"}}
	raw, err := request.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"same-position"`)})
	if err != nil {
		t.Fatal(err)
	}
	page := topicfeed.Page{Blogs: []map[string]any{}, Version: topicfeed.Version, NextCursor: raw}
	first, _, _ := topicHTTP(t, request, page, "test-key", &topicPolicy{})
	second, _, _ := topicHTTP(t, request, page, "test-key", &topicPolicy{})
	var one, two topicfeed.Page
	if first.Code != 200 || second.Code != 200 || json.Unmarshal(first.Body.Bytes(), &one) != nil || json.Unmarshal(second.Body.Bytes(), &two) != nil || one.NextCursor == "" || one.NextCursor != two.NextCursor {
		t.Fatal("same search position created duplicate public pagination URLs")
	}
}

func TestTopicPageLabelsComeFromAnonymousApprovedRows(t *testing.T) {
	request := topicfeed.Request{Tags: []string{"C"}, Slug: "c"}
	raw, err := request.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"skipped"`)}, "C++")
	if err != nil {
		t.Fatal(err)
	}
	page := topicfeed.Page{Version: topicfeed.Version, Topic: "C++", NextCursor: raw, Blogs: []map[string]any{
		{"blog_id": "restricted", "tags": []string{"C++"}, "title": "restricted-title"},
		{"blog_id": "private", "tags": []string{"C++"}, "title": "private-title"},
		{"blog_id": "safe-sharp", "tags": []string{"C#"}, "title": "approved"},
		{"blog_id": "safe-c", "tags": []string{"C"}, "title": "other-spelling"},
	}}
	policy := &topicPolicy{}
	w, _, _ := topicHTTP(t, request, page, "test-only-secret", policy)
	var public topicfeed.Page
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &public) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	if public.Topic != "C#" || len(public.Blogs) != 1 || public.Blogs[0]["blog_id"] != "safe-sharp" || policy.account != "" || policy.calls != 1 {
		t.Fatal("public discovery used viewer identity or unapproved label", w.Body.String(), policy.account, policy.calls)
	}
	if strings.Contains(w.Body.String(), "C++") || strings.Contains(w.Body.String(), "restricted") || strings.Contains(w.Body.String(), "private-title") {
		t.Fatal("moderated metadata escaped", w.Body.String())
	}
	request.Cursor = public.NextCursor
	w, forwarded, _ := topicHTTP(t, request, topicfeed.Page{Version: topicfeed.Version, Blogs: []map[string]any{}}, "test-only-secret", &topicPolicy{})
	if w.Code != 200 || forwarded.CursorTopic() != "C#" {
		t.Fatal("approved identity not bound into continuation", w.Code, forwarded.CursorTopic())
	}
}

func TestTopicPageEmptyApprovedPageDoesNotClaimLegacyLabel(t *testing.T) {
	request := topicfeed.Request{Tags: []string{"C"}, Slug: "c"}
	raw, err := request.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"skipped-private-row"`)}, "C++")
	if err != nil {
		t.Fatal(err)
	}
	page := topicfeed.Page{Version: topicfeed.Version, Topic: "C++", NextCursor: raw, Blogs: []map[string]any{{"blog_id": "restricted", "tags": []string{"C++"}}}}
	w, _, _ := topicHTTP(t, request, page, "test-key", &topicPolicy{})
	var public topicfeed.Page
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &public) != nil || len(public.Blogs) != 0 || public.Topic != "" || public.NextCursor == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	request.Cursor = public.NextCursor
	w, forwarded, _ := topicHTTP(t, request, topicfeed.Page{Version: topicfeed.Version, Blogs: []map[string]any{{"blog_id": "safe-sharp", "tags": []string{"C#"}}}}, "test-key", &topicPolicy{})
	if w.Code != 200 || forwarded.CursorTopic() != "" || json.Unmarshal(w.Body.Bytes(), &public) != nil || public.Topic != "C#" {
		t.Fatal("hidden candidate claimed label across sparse pages", w.Code, w.Body.String())
	}
}

func TestTopicPageRevokedPriorLabelRemainsOnlyInPrivateContinuation(t *testing.T) {
	request := topicfeed.Request{Tags: []string{"C"}, Slug: "c"}
	firstRaw, err := request.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"first-position"`)}, "C++")
	if err != nil {
		t.Fatal(err)
	}
	first := topicfeed.Page{Version: topicfeed.Version, NextCursor: firstRaw, Blogs: []map[string]any{{"blog_id": "initial-public", "tags": []string{"C++"}}}}
	w, _, _ := topicHTTP(t, request, first, "test-key", &topicPolicy{})
	var public topicfeed.Page
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &public) != nil || public.Topic != "C++" || public.NextCursor == "" {
		t.Fatal("initial public label was not established", w.Code, w.Body.String())
	}
	request.Cursor = public.NextCursor
	nextRaw, err := request.Continue([]json.RawMessage{json.RawMessage(`2`), json.RawMessage(`"revoked-position"`)}, "C++")
	if err != nil {
		t.Fatal(err)
	}
	revoked := topicfeed.Page{Version: topicfeed.Version, Topic: "C++", NextCursor: nextRaw, Blogs: []map[string]any{
		{"blog_id": "restricted", "tags": []string{"C++"}},
		{"blog_id": "different-spelling", "tags": []string{"C#"}},
	}}
	w, _, _ = topicHTTP(t, request, revoked, "test-key", &topicPolicy{})
	public = topicfeed.Page{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &public) != nil || len(public.Blogs) != 0 || public.Topic != "" || public.NextCursor == "" || strings.Contains(w.Body.String(), `"topic_label"`) {
		t.Fatal("revoked prior label escaped or lost sparse continuation", w.Code, w.Body.String())
	}
	request.Cursor = public.NextCursor
	restored := topicfeed.Page{Version: topicfeed.Version, Blogs: []map[string]any{{"blog_id": "restored-public", "tags": []string{"C++"}}}}
	w, forwarded, _ := topicHTTP(t, request, restored, "test-key", &topicPolicy{})
	public = topicfeed.Page{}
	if w.Code != 200 || forwarded.CursorTopic() != "C++" || json.Unmarshal(w.Body.Bytes(), &public) != nil || public.Topic != "C++" || len(public.Blogs) != 1 {
		t.Fatal("private topic membership was lost or approved label was not restored", w.Code, w.Body.String())
	}
}

func TestTopicPagePolicyFailureDoesNotEmitLabelsOrCursor(t *testing.T) {
	page := topicfeed.Page{Version: topicfeed.Version, Topic: "private-label", Blogs: []map[string]any{{"blog_id": "safe", "title": "private-title"}}}
	w, _, _ := topicHTTP(t, topicfeed.Request{Tags: []string{"Go"}}, page, "test-key", &topicPolicy{fail: true})
	if w.Code != 503 || strings.Contains(w.Body.String(), "private-") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestTopicPageMissingPolicyBoundaryStopsBeforeRPC(t *testing.T) {
	calls := 0
	tr := metadataTransport{open: func(context.Context) (grpc.ClientStream, error) { calls++; return nil, io.ErrUnexpectedEOF }}
	asc := &BlogServiceClient{Client: pb.NewBlogServiceClient(tr), config: &config.Config{JWT: config.JWT{SecretKey: "test-key"}}}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v2/blog/topic-feed", strings.NewReader(`{"tags":["Go"]}`))
	asc.GetTopicPage(c)
	if w.Code != 503 || calls != 0 {
		t.Fatal("missing moderation boundary reached RPC", w.Code, calls)
	}
}

func TestTopicPageHTTPContractAndOldBackendFailure(t *testing.T) {
	for _, version := range []string{topicfeed.Version, "1", ""} {
		reads, calls := 0, 0
		tr := metadataTransport{open: func(ctx context.Context) (grpc.ClientStream, error) {
			calls++
			md, _ := metadata.FromOutgoingContext(ctx)
			var options topicfeed.Request
			if len(md.Get(topicfeed.MetadataKey)) != 1 || json.Unmarshal([]byte(md.Get(topicfeed.MetadataKey)[0]), &options) != nil || options.Sense != "ai-model" {
				t.Fatal("missing topic options")
			}
			return &metadataStream{ctx: ctx, send: func(req *pb.BlogListReq) {
				if req.Limit != 2 || req.Offset != 0 || req.AccountId != "" || len(req.Tags) != 1 || req.Tags[0] != "Model" {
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
		asc := &BlogServiceClient{Client: pb.NewBlogServiceClient(tr), config: &config.Config{JWT: config.JWT{SecretKey: "test-only-key"}}}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/api/v2/blog/topic-feed", strings.NewReader(`{"tags":["Model"],"sense":"ai-model","limit":2}`))
		installTopicTestFilter(c)
		asc.GetTopicPage(c)
		want := 200
		if version != topicfeed.Version {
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
			reply.Value, _ = json.Marshal(topicfeed.Page{Blogs: []map[string]any{}, Version: topicfeed.Version})
			return nil
		}}, nil
	}}
	body, _ := json.Marshal(topicfeed.Request{Tags: tags})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v2/blog/topic-feed", strings.NewReader(string(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	installTopicTestFilter(c)
	(&BlogServiceClient{Client: pb.NewBlogServiceClient(tr), config: &config.Config{JWT: config.JWT{SecretKey: "test-only-key"}}}).GetTopicPage(c)
	if w.Code != 200 || reads != 2 {
		t.Fatalf("large category POST failed: status=%d", w.Code)
	}
}

func TestTopicPageRejectsInvalidBodyLimits(t *testing.T) {
	for _, body := range []string{`{"tags":["Go"],"limit":0}`, `{"tags":["Go"],"limit":25}`, `{"tags":["Go"],"limit":-1}`, `{"tags":["Go"],"limit":"all"}`} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/api/v2/blog/topic-feed", strings.NewReader(body))
		(&BlogServiceClient{}).GetTopicPage(c)
		if w.Code != 400 {
			t.Fatalf("invalid body limit reached service: %s status=%d", body, w.Code)
		}
	}
}
