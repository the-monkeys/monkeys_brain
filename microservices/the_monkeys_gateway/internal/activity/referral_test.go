package activity

import (
	"context"
	"github.com/gin-gonic/gin"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_activity/pb"
	"google.golang.org/grpc"
	"net/http/httptest"
	"strings"
	"testing"
)

type capture struct {
	pb.ActivityServiceClient
	event *pb.TrackActivityRequest
}

func (s *capture) TrackActivity(_ context.Context, r *pb.TrackActivityRequest, _ ...grpc.CallOption) (*pb.TrackActivityResponse, error) {
	s.event = r
	return &pb.TrackActivityResponse{StatusCode: 200}, nil
}
func TestPageReferral(t *testing.T) {
	const valid = `{"section":"Discussions","item":"abc","source":"Monkeys / Groups","visit":"0123456789abcdef0123456789abcdef","consent":true}`
	for _, tc := range []struct {
		raw, header string
		want        int
		sent        bool
	}{
		{valid, "", 204, true}, {valid, "Sec-GPC", 204, false}, {valid, "DNT", 204, false},
		{strings.Replace(valid, "true", "false", 1), "", 400, false},
		{strings.Replace(valid, "Monkeys / Groups", "https://site/private?a=b", 1), "", 400, false},
		{strings.Replace(valid, "Discussions", "Auth", 1), "", 400, false},
		{strings.Replace(valid, "abc", "invite/code", 1), "", 400, false},
	} {
		s := new(capture)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("accountId", "private-account")
		c.Request = httptest.NewRequest("POST", "/api/v2/activity/referrals", strings.NewReader(tc.raw))
		c.Request.Header.Set("User-Agent", "Mozilla/5.0 Chrome/130.0.0.0 Safari/537.36")
		c.Request.Header.Set("Content-Type", "application/json")
		if tc.header != "" {
			c.Request.Header.Set(tc.header, "1")
		}
		Referral(s)(c)
		c.Writer.WriteHeaderNow()
		if w.Code != tc.want || (s.event != nil) != tc.sent {
			t.Fatalf("got %d on %s %s", w.Code, tc.raw, tc.header)
		}
		if s.event != nil && (s.event.GetAction() != "page_referral" || strings.Contains(s.event.String(), "private-account") || !s.event.Metadata.Fields["signed"].GetBoolValue()) {
			t.Fatal("invalid payload")
		}
	}
}
