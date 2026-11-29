package database

import (
	"context"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
)

func expectModeratorGrant(mock sqlmock.Sqlmock, permission string, allowed bool) {
	mock.ExpectQuery("SELECT id FROM user_account").WithArgs("moderator-id").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(8))
	mock.ExpectQuery("SELECT id, organizer_id FROM groups").WithArgs("college").WillReturnRows(sqlmock.NewRows([]string{"id", "organizer_id"}).AddRow(12, 7))
	n := 0
	if allowed {
		n = 1
	}
	mock.ExpectQuery("SELECT COUNT.*FROM group_permissions").WithArgs(int64(12), int64(8), permission).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(n))
}

func TestOrganizationModeratorCannotAddElevatedMember(t *testing.T) {
	for _, role := range []string{"co_organizer", "moderator"} {
		t.Run(role, func(t *testing.T) {
			db, mock := orgTestDB(t)
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id, organizer_id, visibility, status FROM groups").WithArgs("college").WillReturnRows(sqlmock.NewRows([]string{"id", "organizer_id", "visibility", "status"}).AddRow(12, 7, "private", "published"))
			expectModeratorGrant(mock, permManageMembers, true)
			expectModeratorGrant(mock, permManageRoles, false)
			mock.ExpectRollback()
			err := db.AddMember(context.Background(), &pb.AddMemberReq{Slug: "college", AccountId: "moderator-id", TargetUsername: "other", Role: role})
			if status.Code(err) != codes.PermissionDenied {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestOrganizationModeratorCannotCreateElevatedInvite(t *testing.T) {
	for _, role := range []string{"co_organizer", "moderator"} {
		t.Run(role, func(t *testing.T) {
			db, mock := orgTestDB(t)
			mock.ExpectBegin()
			expectModeratorGrant(mock, permManageMembers, true)
			expectModeratorGrant(mock, permManageRoles, false)
			mock.ExpectRollback()
			inv, err := db.CreateInvite(context.Background(), &pb.CreateInviteReq{Slug: "college", AccountId: "moderator-id", Role: role})
			if status.Code(err) != codes.PermissionDenied || inv != nil {
				t.Fatalf("got %v %v", inv, err)
			}
		})
	}
}

func TestOrganizationModeratorCannotReadElevatedInviteTokens(t *testing.T) {
	db, mock := orgTestDB(t)
	expectModeratorGrant(mock, permManageMembers, true)
	expectModeratorGrant(mock, permManageRoles, false)
	mock.ExpectQuery("SELECT.*FROM group_invites.*WHERE i.group_id = .*AND i.role = 'member'").WithArgs(int64(12)).WillReturnRows(sqlmock.NewRows([]string{"id", "group_id", "token", "role", "max_uses", "uses", "expires_at", "created_by_username", "created_at", "revoked", "group_slug", "group_name", "group_visibility"}))
	inv, err := db.ListInvites(context.Background(), &pb.ListInvitesReq{Slug: "college", AccountId: "moderator-id"})
	if err != nil || len(inv) != 0 {
		t.Fatalf("got %v %v", inv, err)
	}
}
