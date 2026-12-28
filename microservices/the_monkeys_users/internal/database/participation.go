package database

import (
	"context"
	_ "embed"
	"encoding/json"
	"time"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_user/pb"
	"github.com/the-monkeys/the_monkeys/common/analytics"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

//go:embed participation.sql
var participationSQL string

func (uh *uDBHandler) AdminActiveUsers(ctx context.Context, req *pb.AdminActiveUsersReq) (*pb.AdminActiveUsersResp, error) {
	at := time.UnixMilli(req.GetAsOfMs())
	start, ok := analytics.PeriodStart(req.GetPeriod(), at)
	invalid := status.Error(codes.InvalidArgument, "invalid activity window or read")
	if !ok || req.GetOffset() < 0 || (req.GetReviewAccount() == "" && req.GetOffset() != 0) || req.GetAsOfMs() <= 0 || len(req.GetReads()) > analytics.MaxActiveReads {
		return nil, invalid
	}
	first, last := start.Format(time.DateOnly), at.In(analytics.ActivityZone).Format(time.DateOnly)
	for _, r := range req.Reads {
		if r.GetAccountId() == "" || r.Item == "" || r.Day < first || r.Day > last || (r.Kind != analytics.Article.Duration && r.Kind != analytics.Discussion.Duration) {
			return nil, invalid
		}
		// Older Activity versions only supply times for the reviewed member.
		if r.FirstMs != 0 || r.AccountId == req.ReviewAccount {
			firstRead := time.UnixMilli(r.FirstMs)
			if firstRead.Before(start) || !firstRead.Before(at) || firstRead.In(analytics.ActivityZone).Format(time.DateOnly) != r.Day ||
				(r.AccountId == req.ReviewAccount && (r.LongestMs < 10000 || r.LongestMs > 1800000 || r.Occurrences < 1)) {
				return nil, invalid
			}
		}
	}
	payload := "[]"
	if len(req.Reads) > 0 {
		b, err := json.Marshal(req.Reads)
		if err != nil {
			return nil, err
		}
		payload = string(b)
	}
	rows, err := uh.db.QueryContext(ctx, participationSQL, start, at, payload, analytics.ActivityLimit, req.ReviewAccount, req.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	res := &pb.AdminActiveUsersResp{}
	for rows.Next() {
		m := new(pb.AdminActiveMember)
		var entries, matches []byte
		if err := rows.Scan(&res.Total, &m.Rank, &m.Tied, &m.Username, &m.Name, &m.EmailVerified, &m.Days, &m.Points, &m.ArticlesRead, &m.DiscussionsRead, &m.Posts, &m.Replies, &m.Community, &m.AccountId, &entries, &matches); err != nil {
			return nil, err
		}
		if len(matches) > 0 {
			if err := json.Unmarshal(matches, &m.ActivityMatches); err != nil {
				return nil, err
			}
		}
		if len(entries) > 0 {
			if req.ReviewAccount == "" || m.AccountId != req.ReviewAccount {
				return nil, invalid
			}
			if err := json.Unmarshal(entries, &res.Entries); err != nil {
				return nil, err
			}
		}
		res.Members = append(res.Members, m)
	}
	return res, rows.Err()
}
