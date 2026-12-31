package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_users/internal/database"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_users/internal/models"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type failedSearchDB struct {
	database.UserDb
	err error
}

func (db failedSearchDB) FindUsersV2(context.Context, string, int, int) ([]models.UserAccount, error) {
	return nil, db.err
}

type searchStream struct {
	pb.UserService_SearchUserServer
}

func (searchStream) Context() context.Context { return context.Background() }
func (searchStream) Recv() (*pb.UserDetailReq, error) {
	return &pb.UserDetailReq{SearchTerm: "Leena"}, nil
}

func TestSearchErrorsPreserveTimeoutAndHideInternalDetails(t *testing.T) {
	for cause, want := range map[error]codes.Code{context.DeadlineExceeded: codes.DeadlineExceeded, context.Canceled: codes.Canceled, errors.New("internal details"): codes.Internal} {
		service := UserSvc{dbConn: failedSearchDB{err: cause}, log: zap.NewNop().Sugar()}
		err := service.SearchUser(searchStream{})
		if status.Code(err) != want || strings.Contains(err.Error(), "internal details") {
			t.Errorf("expected %v, got %v", want, err)
		}
	}
}
