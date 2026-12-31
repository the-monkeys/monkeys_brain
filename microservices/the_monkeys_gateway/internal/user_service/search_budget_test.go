package user_service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

type searchBudgetClient struct {
	pb.UserServiceClient
	remaining time.Duration
}

func (s *searchBudgetClient) SearchUser(ctx context.Context, _ ...grpc.CallOption) (pb.UserService_SearchUserClient, error) {
	deadline, _ := ctx.Deadline()
	s.remaining = time.Until(deadline)
	return emptySearchStream{}, nil
}

type emptySearchStream struct {
	pb.UserService_SearchUserClient
}

func (emptySearchStream) Send(*pb.UserDetailReq) error             { return nil }
func (emptySearchStream) CloseSend() error                         { return nil }
func (emptySearchStream) Recv() (*pb.FollowerFollowingResp, error) { return nil, io.EOF }

func TestUserSearchHonorsDatabaseBudgetAndCaller(t *testing.T) {
	for _, budget := range []time.Duration{3 * time.Second, 250 * time.Millisecond} {
		s := &searchBudgetClient{}
		h := &UserServiceClient{Client: s, log: zap.NewNop().Sugar()}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/?search_term=Leena", nil)
		if budget < time.Second {
			ctx, cancel := context.WithTimeout(c.Request.Context(), budget)
			defer cancel()
			c.Request = c.Request.WithContext(ctx)
		}
		h.SearchUserV2(c)
		if rec.Code != 200 || s.remaining <= budget-200*time.Millisecond || s.remaining > budget {
			t.Fatalf("budget %v remaining %v status %d", budget, s.remaining, rec.Code)
		}
	}
}
