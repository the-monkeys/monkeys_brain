package moderation

import (
	"context"
	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"google.golang.org/grpc"
	"net/http/httptest"
	"strings"
	"testing"
)

type catalogPolicy struct{ *fakePolicy }

func (f catalogPolicy) Check(ctx context.Context, req *pb.CheckRequest, opts ...grpc.CallOption) (*pb.CheckResponse, error) {
	out, err := f.fakePolicy.Check(ctx, req, opts...)
	if err != nil {
		return nil, err
	}
	for _, a := range out.Items {
		if !a.IsNsfw && a.Reason != "not_found" {
			a.Reason = ""
			a.Revealed = false
			a.CanReveal = false
		}
	}
	return out, nil
}
func TestPublicCatalogAlwaysAnonymousAndRechecksIDs(t *testing.T) {
	for _, tc := range []struct {
		name, body   string
		fail, denied bool
		want         int
	}{
		{"safe", `{"discussion_ids":["safe"]}`, false, false, 200},
		{"empty", `{"discussion_ids":[]}`, false, false, 200},
		{"nsfw", `{"discussion_ids":["restricted"]}`, false, false, 503},
		{"inaccessible", `{"discussion_ids":["private-id"]}`, false, true, 503},
		{"unavailable", `{"discussion_ids":["safe"]}`, true, false, 503},
		{"missing-list", `{}`, false, false, 503},
		{"null-list", `{"discussion_ids":null}`, false, false, 503},
		{"duplicate", `{"discussion_ids":["safe","safe"]}`, false, false, 503},
		{"extra-content", `{"discussion_ids":["safe"],"body":"secret"}`, false, false, 503},
		{"invalid-continuation", `{"discussion_ids":["safe"],"next_cursor":"safe"}`, false, false, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			f := &fakePolicy{fail: tc.fail, denied: tc.denied, revealed: true}
			identityCalls := 0
			r := gin.New()
			r.Use(New(catalogPolicy{f}).Middleware(func(c *gin.Context) { identityCalls++; c.Set("accountId", "adult-owner") }))
			r.GET("/api/v1/discussions/public-catalog", func(c *gin.Context) { c.Data(200, "application/json", []byte(tc.body)) })
			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "/api/v1/discussions/public-catalog", nil)
			req.Header.Set("Cookie", "mat=never-read")
			req.Header.Set("Authorization", "Bearer never-read")
			r.ServeHTTP(w, req)
			if w.Code != tc.want || identityCalls != 0 || f.lastAccount != "" {
				t.Fatalf("code=%d identity=%d account=%q body=%s", w.Code, identityCalls, f.lastAccount, w.Body.String())
			}
			if tc.want != 200 && (strings.Contains(w.Body.String(), "private-id") || strings.Contains(w.Body.String(), "restricted")) {
				t.Fatal("unsafe IDs escaped")
			}
			if tc.name == "safe" && f.calls != 1 {
				t.Fatal("IDs bypassed gateway policy")
			}
		})
	}
}
