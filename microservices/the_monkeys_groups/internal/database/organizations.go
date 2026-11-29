package database

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// Explicit profiles reuse group ownership and access. Old groups never acquire
// a profile implicitly and old clients can keep managing the backing group.
const organizationOnlyFilter = " AND EXISTS (SELECT 1 FROM organizations o WHERE o.group_id = g.id)"

func (db *groupDB) CreateOrganization(ctx context.Context, req *pb.CreateGroupReq) (*pb.Group, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "organization details are required")
	}
	if strings.TrimSpace(req.AccountId) == "" {
		return nil, status.Error(codes.Unauthenticated, "account id is required")
	}
	if strings.TrimSpace(req.Name) == "" || utf8.RuneCountInString(req.Name) > 255 {
		return nil, status.Error(codes.InvalidArgument, "organization name must contain 1 to 255 characters")
	}
	switch req.Visibility {
	case "public", "private", "unlisted":
	default:
		return nil, status.Error(codes.InvalidArgument, "organization visibility is required")
	}
	group, err := db.createGroup(ctx, req, true)
	if status.Code(err) == codes.Internal {
		return nil, status.Error(codes.Internal, "failed to create organization")
	}
	return group, err
}

func (db *groupDB) GetOrganization(ctx context.Context, req *pb.GetGroupReq) (*pb.Group, error) {
	if req == nil || strings.TrimSpace(req.Slug) == "" {
		return nil, status.Error(codes.InvalidArgument, "organization slug is required")
	}
	var id int64
	err := db.db.QueryRowContext(ctx, `SELECT g.id FROM groups g JOIN organizations o ON o.group_id = g.id WHERE g.slug = $1`, req.Slug).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, status.Error(codes.NotFound, "organization not found")
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to load organization")
	}
	return db.getGroupByID(ctx, db.db, id, req.AccountId)
}

func (db *groupDB) ListOrganizations(ctx context.Context, req *pb.ListGroupsReq) ([]*pb.Group, int32, error) {
	if req == nil {
		req = &pb.ListGroupsReq{}
	}
	scoped := proto.Clone(req).(*pb.ListGroupsReq)
	// This is public discovery even when a signed-in caller asks for drafts.
	scoped.Status = "published"
	if scoped.Offset < 0 {
		scoped.Offset = 0
	}
	return db.listGroups(ctx, scoped, true)
}

func (db *groupDB) GetUserOrganizations(ctx context.Context, req *pb.ListGroupsReq) ([]*pb.Group, int32, error) {
	if req == nil || strings.TrimSpace(req.AccountId) == "" {
		return nil, 0, status.Error(codes.Unauthenticated, "account id is required")
	}
	if req.Username != "" {
		return nil, 0, status.Error(codes.InvalidArgument, "mine does not accept another user identity")
	}
	scoped := proto.Clone(req).(*pb.ListGroupsReq)
	if scoped.Offset < 0 {
		scoped.Offset = 0
	}
	return db.getUserGroups(ctx, scoped, true)
}
