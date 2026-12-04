package blog

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	"github.com/the-monkeys/the_monkeys/common/publiccatalog"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/internal/moderation"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/anypb"
)

func TestPublicCatalogSharesOneDeadlineWithPolicyAdmission(t *testing.T) {
	var rpcDeadline time.Time
	reads := 0
	tr := metadataTransport{open: func(ctx context.Context) (grpc.ClientStream, error) {
		var ok bool
		rpcDeadline, ok = ctx.Deadline()
		if !ok {
			t.Fatal("RPC deadline missing")
		}
		return &metadataStream{ctx: ctx, send: func(*pb.BlogListReq) {}, recv: func(reply *anypb.Any) error {
			reads++
			if reads > 1 {
				return io.EOF
			}
			reply.Value = []byte(`{"catalog_version":"1","blogs":[]}`)
			return nil
		}}, nil
	}}
	asc := &BlogServiceClient{Client: pb.NewBlogServiceClient(tr)}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(moderation.PublicCatalogFilterKey, moderation.PublicCatalogFilter(func(rows []map[string]any, _ bool) ([]map[string]any, []publiccatalog.Location, error) {
			deadline, ok := c.Request.Context().Deadline()
			if !ok || !deadline.Equal(rpcDeadline) || time.Until(deadline) > 25*time.Second {
				t.Fatal("policy received a fresh timeout instead of the remaining request budget")
			}
			return rows, nil, nil
		}))
	})
	r.GET("/api/v2/blog/public-catalog", asc.GetPublicCatalog)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v2/blog/public-catalog?partition=0", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func catalogHTTP(t *testing.T, query, payload string, policy *topicPolicy) (*httptest.ResponseRecorder, int) {
	t.Helper()
	calls, reads := 0, 0
	tr := metadataTransport{open: func(ctx context.Context) (grpc.ClientStream, error) {
		calls++
		md, _ := metadata.FromOutgoingContext(ctx)
		if len(md.Get(publiccatalog.MetadataKey)) != 1 {
			t.Fatal("missing bounded catalog marker")
		}
		return &metadataStream{ctx: ctx, send: func(req *pb.BlogListReq) {
			if req.AccountId != "" || req.Offset != 0 || len(req.BlogIds) > 0 {
				t.Fatal("forwarded private or client IDs")
			}
		}, recv: func(reply *anypb.Any) error {
			reads++
			if reads > 1 {
				return io.EOF
			}
			reply.Value = []byte(payload)
			return nil
		}}, nil
	}}
	asc := &BlogServiceClient{Client: pb.NewBlogServiceClient(tr)}
	r := gin.New()
	r.Use(moderation.New(policy).Middleware(func(c *gin.Context) { c.Set("accountId", "adult-owner") }))
	r.GET("/api/v2/blog/public-catalog", asc.GetPublicCatalog)
	req := httptest.NewRequest("GET", "/api/v2/blog/public-catalog?"+query, nil)
	req.Header.Set("Cookie", "session=adult-revealed")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, calls
}

func TestPublicCatalogGatewayNeverExportsDeniedOrRevealedPosts(t *testing.T) {
	policy := &topicPolicy{}
	raw := `{"catalog_version":"1","blogs":[{"blog_id":"safe","title":"Public"},{"blog_id":"restricted","title":"secret body"},{"blog_id":"private","title":"private body"}]}`
	w, calls := catalogHTTP(t, "partition=0", raw, policy)
	if w.Code != 200 || calls != 1 || policy.account != "" || policy.calls != 1 {
		t.Fatal(w.Code, w.Body.String(), policy)
	}
	if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "restricted") {
		t.Fatal("denied identifier or content escaped", w.Body.String())
	}
	var page publiccatalog.Page
	if json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Blogs) != 1 || page.Blogs[0]["blog_id"] != "safe" {
		t.Fatal(w.Body.String())
	}
}

func TestPublicCatalogGatewayRejectsMalformedRequestsBeforeRPC(t *testing.T) {
	for _, query := range []string{"partition=-1", "partition=0&blog_id=a", "partition=0&limit=10000"} {
		w, calls := catalogHTTP(t, query, `{}`, &topicPolicy{})
		if w.Code != 400 || calls != 0 {
			t.Fatal(query, w.Code, calls)
		}
	}
}

func TestPublicCatalogGatewayCannotReturnEmptyOnPolicyOrVersionFailure(t *testing.T) {
	for _, tc := range []struct {
		raw    string
		policy *topicPolicy
	}{
		{`{"catalog_version":"1","blogs":[{"blog_id":"safe","title":"Public"}]}`, &topicPolicy{fail: true}},
		{`{"blogs":[]}`, &topicPolicy{}},
		{`{"catalog_version":"1","blogs":null}`, &topicPolicy{}},
	} {
		w, _ := catalogHTTP(t, "partition=0", tc.raw, tc.policy)
		if w.Code != 503 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
