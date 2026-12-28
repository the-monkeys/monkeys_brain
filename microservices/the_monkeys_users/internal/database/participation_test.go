package database

import (
	"context"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRejectInvalidActivityBeforeDatabase(t *testing.T) {
	at := time.Date(2026, 12, 27, 19, 0, 0, 0, time.UTC).UnixMilli()
	for _, read := range []*pb.AdminEngagedRead{
		nil,
		{AccountId: "a", Item: "b", Kind: "read_duration", Day: "2026-12-27"},
		{AccountId: "a", Item: "b", Kind: "discussion_duration", Day: "2026-12-29"},
		{AccountId: "a", Item: "b", Kind: "read_blog", Day: "2026-12-28"},
		{Item: "b", Kind: "read_duration", Day: "2026-12-28"},
	} {
		_, err := (&uDBHandler{}).AdminActiveUsers(context.Background(), &pb.AdminActiveUsersReq{AsOfMs: at, Period: "week", Reads: []*pb.AdminEngagedRead{read}})
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
