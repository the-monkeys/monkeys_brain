package admin

import (
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	blogpb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_blog/pb"
	eventpb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_event/pb"
	grouppb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	userpb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/structpb"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVisibleOpen(t *testing.T) {
	data, _ := structpb.NewStruct(map[string]any{"at": "now", "signed": true, "device": "mobile", "session": "never", "city": "Sample city", "network": "192.0.2.0", "account_id": "never"})
	if len(visibleOpen(data.Fields, "")) != 2 {
		t.Fatal("details without consent or after expiry")
	}
	for _, ip := range []string{"192.168.1.2", "127.0.0.1", "198.51.100.1", "192.0.2.22"} {
		row := visibleOpen(data.Fields, ip)
		if row["ip"] != ip || row["device"] != "mobile" || row["account_id"] != nil || row["session"] != nil || (row["city"] == "Sample city") != (ip == "192.0.2.22") {
			t.Fatal(row)
		}
	}
}

type overviewUsers struct{ userpb.UserServiceClient }

func (overviewUsers) AdminUserStats(context.Context, *userpb.AdminEmpty, ...grpc.CallOption) (*userpb.AdminUserStatsResp, error) {
	return &userpb.AdminUserStatsResp{Total: 10}, nil
}
func (overviewUsers) AdminBlogStats(context.Context, *userpb.AdminEmpty, ...grpc.CallOption) (*userpb.AdminBlogStatsResp, error) {
	return &userpb.AdminBlogStatsResp{Published: 4}, nil
}

type overviewEvents struct{ eventpb.EventServiceClient }

func (overviewEvents) AdminEventStats(context.Context, *eventpb.AdminEmpty, ...grpc.CallOption) (*eventpb.AdminEventStatsResp, error) {
	return &eventpb.AdminEventStatsResp{}, nil
}

type overviewGroups struct{ grouppb.GroupServiceClient }

func (overviewGroups) AdminGroupStats(context.Context, *grouppb.AdminEmpty, ...grpc.CallOption) (*grouppb.AdminGroupStatsResp, error) {
	return nil, errors.New("offline")
}

type overviewBlogs struct{ blogpb.BlogServiceClient }

func (overviewBlogs) AdminListESBlogIds(context.Context, *blogpb.AdminListESBlogIdsReq, ...grpc.CallOption) (*blogpb.AdminListESBlogIdsResp, error) {
	return nil, errors.New("offline")
}
func TestStatsPartial(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/stats", nil)
	(&AdminServiceClient{logger: zap.NewNop().Sugar(), Client: overviewUsers{}, Groups: overviewGroups{}, Blogs: overviewBlogs{}, Events: overviewEvents{}}).GetStats(c)
	s := w.Body.String()
	if w.Code != 200 || strings.Contains(s, "groups") || !strings.Contains(s, `"partial":true`) || !strings.Contains(s, `"total":10`) || !strings.Contains(s, `"published":4`) {
		t.Fatal(s)
	}
}
