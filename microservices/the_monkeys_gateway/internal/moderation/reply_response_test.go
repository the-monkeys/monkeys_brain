package moderation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"google.golang.org/grpc"
)

type replyParentPolicy struct {
	*fakePolicy
	parent string
}

func (f replyParentPolicy) Check(ctx context.Context, req *pb.CheckRequest, opts ...grpc.CallOption) (*pb.CheckResponse, error) {
	res, err := f.fakePolicy.Check(ctx, req, opts...)
	if err != nil {
		return nil, err
	}
	for _, item := range res.Items {
		if item.Target.Kind != "discussion" || item.Target.Id != f.parent {
			item.Reason = "not_found"
			item.IsNsfw, item.Revealed, item.CanReveal = false, false, false
		}
	}
	return res, nil
}

func TestReplyResponseUsesParentDiscussionPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, parent string
		policy       *fakePolicy
		wantStatus   int
		wantBody     string
		wantReply    bool
	}{
		{"public parent", "safe", &fakePolicy{}, http.StatusCreated, "nested reply", true},
		{"restricted parent", "restricted", &fakePolicy{}, http.StatusCreated, "Sensitive content", false},
		{"revealed parent", "restricted", &fakePolicy{revealed: true}, http.StatusCreated, "nested reply", true},
		{"inaccessible parent", "safe", &fakePolicy{denied: true}, http.StatusCreated, "Content unavailable", false},
		{"unavailable policy", "safe", &fakePolicy{fail: true}, http.StatusServiceUnavailable, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			router := gin.New()
			router.Use(New(replyParentPolicy{tc.policy, tc.parent}).Middleware(nil))
			path := "/api/v1/discussions/" + tc.parent + "/replies"
			router.POST(path, func(c *gin.Context) {
				c.Data(http.StatusCreated, "application/json", []byte(`{"public_id":"reply1","parent_public_id":"reply0","body":"nested reply","author_username":"ada","status":"visible"}`))
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path, nil))
			if response.Code != tc.wantStatus {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if tc.wantBody != "" && body["body"] != tc.wantBody {
				t.Fatalf("reply body = %v, want %q", body["body"], tc.wantBody)
			}
			if tc.wantStatus == http.StatusCreated && (body["public_id"] != "reply1" || body["parent_public_id"] != "reply0") {
				t.Fatalf("reply identity or parent lost: %s", response.Body.String())
			}
			if !tc.wantReply && strings.Contains(response.Body.String(), "nested reply") {
				t.Fatalf("restricted reply leaked: %s", response.Body.String())
			}
			if response.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal("reply response lost its private cache policy")
			}
		})
	}
}

func TestSensitiveParentReplyIDRemainsAnOpaqueDiscussionIdentifier(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		parent     any
		keep       bool
	}{
		{"reply relationship", "discussion", "reply0", true},
		{"malformed relationship", "discussion", map[string]any{"body": "private"}, false},
		{"article field", "blog", "private", false},
		{"event field", "event", "private", false},
		{"group field", "group", "private", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := map[string]any{"public_id": "reply1", "parent_public_id": tc.parent, "body": "private reply"}
			applyRating(row, &pb.Access{Target: &pb.Target{Kind: tc.kind, Id: "parent"}, IsNsfw: true})
			_, kept := row["parent_public_id"]
			if kept != tc.keep {
				t.Fatalf("relationship retained=%v, want%v", kept, tc.keep)
			}
			if row["body"] == "private reply" {
				t.Fatal("private reply leaked")
			}
		})
	}
}
