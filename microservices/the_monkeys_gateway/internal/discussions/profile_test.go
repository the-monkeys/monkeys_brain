package discussions

import (
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_discussion/pb"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"net/http"
	"net/http/httptest"
	"testing"
)

type profileFeedClient struct {
	pb.DiscussionServiceClient
	req *pb.ListDiscussionsReq
	old bool
}

func (s *profileFeedClient) ListDiscussions(_ context.Context, req *pb.ListDiscussionsReq, _ ...grpc.CallOption) (*pb.ListDiscussionsResp, error) {
	s.req = req
	out := &pb.ListDiscussionsResp{}
	if !s.old {
		out.ProfileUsername = req.ProfileUsername
		out.ProfileReplies = req.ProfileReplies
	}
	for i := 0; i < 20; i++ {
		post := &pb.Discussion{PublicId: "thread"}
		if req.ProfileReplies {
			post.Replies = []*pb.DiscussionReply{{PublicId: "reply"}}
		}
		out.Discussions = append(out.Discussions, post)
	}
	return out, nil
}

func TestProfileListScopeAndPagination(t *testing.T) {
	for _, tc := range []struct {
		tab, cursor string
		old         bool
		code        int
	}{
		{"discussions", "thread", false, 200}, {"replies", "reply", false, 200}, {"replies", "", true, 503}, {"unsupported", "", false, 400},
	} {
		client := &profileFeedClient{old: tc.old}
		c := &Client{svc: client, log: zap.NewNop().Sugar()}
		router := gin.New()
		router.GET("/profile/:username", c.ListProfile)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/profile/sam?tab="+tc.tab+"&before_id=before&accountId=forged", nil))
		if w.Code != tc.code || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal(tc, w.Code)
		}
		if tc.code == 400 && client.req != nil {
			t.Fatal("unexpected call")
		}
		var body struct {
			Next  string            `json:"next_cursor"`
			Items []json.RawMessage `json:"discussions"`
		}
		if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Next != tc.cursor || (tc.code != 200 && len(body.Items) > 0) {
			t.Fatal("invalid cursor or scope", tc)
		}
		if tc.code == 200 && (client.req.ProfileUsername != "sam" || client.req.ProfileReplies != (tc.tab == "replies") || client.req.BeforePublicId != "before" || client.req.AccountId != "") {
			t.Fatalf("invalid request: %+v", client.req)
		}
	}
}

func TestRejectInvalidParticipationCursor(t *testing.T) {
	for _, route := range []string{"/profile/alice?before_id=bad%00id", "/search?q=term&before_id=bad%00id", "/detail/abc?reply_id=bad%00id"} {
		router := gin.New()
		client := &Client{}
		router.GET("/profile/:username", client.ListProfile)
		router.GET("/search", client.Search)
		router.GET("/detail/:id", client.GetDiscussion)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route, nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: got %d", route, w.Code)
		}
	}
}
