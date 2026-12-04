package moderation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"google.golang.org/grpc"
)

type publicCatalogPolicy struct {
	pb.ModerationServiceClient
	accounts []string
	fail     bool
	batches  []int
}

func (p *publicCatalogPolicy) Check(_ context.Context, req *pb.CheckRequest, _ ...grpc.CallOption) (*pb.CheckResponse, error) {
	p.accounts = append(p.accounts, req.AccountId)
	p.batches = append(p.batches, len(req.Targets))
	if p.fail {
		return nil, errors.New("offline")
	}
	result := &pb.CheckResponse{}
	for _, target := range req.Targets {
		a := &pb.Access{Target: target, Revision: 1, ScanStatus: "unknown"}
		switch target.Id {
		case "restricted", "restricted-id", "homepage":
			a.IsNsfw = true
			a.Reason = "login_required"
		case "removed", "private":
			a.Reason = "not_found"
		}
		if req.AccountId != "" {
			a.Revealed = true
			a.CanReveal = true
		}
		result.Items = append(result.Items, a)
	}
	return result, nil
}

func TestPublicCatalogFilterForcesAnonymousBatchesAndCapabilitiesOnly(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		policy := &publicCatalogPolicy{}
		s := New(policy)
		if enabled {
			s.crawler = crawlerFixture{false}
		} else {
			s.crawler = nil
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/api/v2/blog/public-catalog?partition=0&include_restricted=1", nil)
		c.Set("accountId", "adult-owner")
		var restricted map[string]any
		json.Unmarshal([]byte(crawlerBlog), &restricted)
		restricted["canonical_slug"] = "original-restricted"
		restricted["content_modified_at"] = "private malformed date"
		rows := []map[string]any{{"blog_id": "safe", "title": "Public"}, {"blog_id": "removed", "title": "removed secret"}, {"blog_id": "private", "title": "private secret"}, restricted}
		for i := 0; i < 496; i++ {
			rows = append(rows, map[string]any{"blog_id": fmt.Sprintf("safe%d", i), "title": "Public"})
		}
		safe, locations, err := s.publicCatalogFilter(c)(rows, true)
		if err != nil || len(safe) != 497 {
			t.Fatalf("safe=%d err=%v", len(safe), err)
		}
		for _, account := range policy.accounts {
			if account != "" {
				t.Fatal("viewer consent inherited")
			}
		}
		if len(policy.batches) != 5 {
			t.Fatal("not batched", policy.batches)
		}
		for _, batch := range policy.batches {
			if batch > 100 {
				t.Fatal("policy batch exceeded")
			}
		}
		if enabled {
			if len(locations) != 1 || locations[0].Path != "/blog/original-restricted" {
				t.Fatal(locations)
			}
		} else if len(locations) != 0 {
			t.Fatal("capability enabled itself")
		}
		raw, _ := json.Marshal(struct {
			Safe      any
			Locations any
		}{safe, locations})
		for _, secret := range []string{"original secret", "private_email", "removed secret", "private secret", "blog\":", "restricted\",\"title"} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("restricted payload escaped", string(raw))
			}
		}
	}
}

func TestPublicCatalogMiddlewareRejectsResponsesThatSkippedAdmission(t *testing.T) {
	r := gin.New()
	r.Use(New(&publicCatalogPolicy{}).Middleware(nil))
	r.GET("/api/v2/blog/public-catalog", func(c *gin.Context) {
		c.JSON(200, gin.H{"catalog_version": "1", "blogs": []any{gin.H{"blog_id": "removed", "title": "must not escape"}}})
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v2/blog/public-catalog?partition=0", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "must not escape") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestPublicCatalogFilterFailureNeverMarksAdmission(t *testing.T) {
	s := New(&publicCatalogPolicy{fail: true})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/v2/blog/public-catalog", nil)
	if _, _, err := s.publicCatalogFilter(c)([]map[string]any{{"blog_id": "safe", "title": "Public"}}, false); err == nil {
		t.Fatal("policy outage became empty success")
	}
	if c.GetBool(publicCatalogFilteredKey) {
		t.Fatal("failed policy marked admitted")
	}
}

func TestPublicCatalogRestrictedLocationsRequireSupportedCrawlerIDs(t *testing.T) {
	policy := &publicCatalogPolicy{}
	s := New(policy)
	s.crawler = crawlerFixture{false}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/v2/blog/public-catalog", nil)
	callback := s.publicCatalogFilter(c)
	rows := []map[string]any{}
	for _, id := range []string{"restricted", "restricted-id", "homepage"} {
		rows = append(rows, map[string]any{"blog_id": id, "title": "secret", "audience": "public", "published_time": "2020-01-01T00:00:00Z"})
	}
	safe, locations, err := callback(rows, true)
	if err != nil || len(locations) != 1 || locations[0].Path != "/blog/post-restricted" || len(safe) != 0 {
		t.Fatal(locations, err)
	}
}

func TestPublicCatalogEmptyAdmissionCannotSucceedAfterDeadline(t *testing.T) {
	s := New(&publicCatalogPolicy{})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/v2/blog/public-catalog", nil)
	ctx, cancel := context.WithCancel(c.Request.Context())
	cancel()
	c.Request = c.Request.WithContext(ctx)
	if _, _, err := s.publicCatalogFilter(c)(nil, false); err == nil || c.GetBool(publicCatalogFilteredKey) {
		t.Fatal("expired empty catalog succeeded")
	}
}
