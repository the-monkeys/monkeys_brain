package database

import (
	"context"
	"database/sql"
	"testing"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestModeratorCanBanFormerCoOrganizer(t *testing.T) {
	for _, memberStatus := range []string{memberStatusLeft, memberStatusRemoved, memberStatusBanned, memberStatusPending, ""} {
		t.Run(memberStatus, func(t *testing.T) {
			state := &moderationDBState{actorRole: roleModerator, targetRole: roleCoOrganizer, targetStatus: memberStatus}
			db := sql.OpenDB(moderationConnector{state})
			t.Cleanup(func() { db.Close() })
			err := (&groupDB{db: db}).BanMember(context.Background(), &pb.UpdateMemberRoleReq{Slug: "fixture", AccountId: "actor", TargetUsername: "target"})
			if err != nil || !state.committed {
				t.Fatalf("former/nonmember co-organizer must remain bannable: %v", err)
			}
		})
	}
}

func TestMemberEnrollmentRequiresRoleAuthority(t *testing.T) {
	for _, action := range []string{"add", "invite"} {
		for _, actor := range []string{roleModerator, roleCoOrganizer, roleOrganizer} {
			for _, role := range []string{roleMember, roleModerator, roleCoOrganizer} {
				t.Run(action+"/"+actor+"/"+role, func(t *testing.T) {
					state := &moderationDBState{actorRole: actor, targetRole: roleMember}
					db := sql.OpenDB(moderationConnector{state})
					t.Cleanup(func() { db.Close() })
					groups := &groupDB{db: db}
					var err error
					if action == "add" {
						err = groups.AddMember(context.Background(), &pb.AddMemberReq{Slug: "fixture", AccountId: "actor", TargetUsername: "target", Role: role})
					} else {
						_, err = groups.CreateInvite(context.Background(), &pb.CreateInviteReq{Slug: "fixture", AccountId: "actor", Role: role})
					}
					want := codes.OK
					if actor == roleModerator && role != roleMember {
						want = codes.PermissionDenied
					}
					if status.Code(err) != want {
						t.Fatalf("got %v, want %v", err, want)
					}
					if want != codes.OK && (state.writes != 0 || state.committed) {
						t.Fatal("denied role assignment wrote data")
					}
					if want == codes.OK && !state.committed {
						t.Fatal("permitted role assignment did not commit")
					}
				})
			}
		}
	}
}

func TestListInvitesWithholdsPrivilegedTokensFromModerators(t *testing.T) {
	for _, actor := range []string{roleModerator, roleCoOrganizer, roleOrganizer} {
		t.Run(actor, func(t *testing.T) {
			state := &moderationDBState{actorRole: actor}
			db := sql.OpenDB(moderationConnector{state})
			t.Cleanup(func() { db.Close() })
			invites, err := (&groupDB{db: db}).ListInvites(context.Background(), &pb.ListInvitesReq{Slug: "fixture", AccountId: "actor"})
			if err != nil {
				t.Fatal(err)
			}
			if len(invites) != 1 {
				t.Fatal("expected one visible fixture invite")
			}
			if actor == roleModerator && invites[0].Role != roleMember {
				t.Fatal("moderator can read privileged invitation token")
			}
			if actor != roleModerator && invites[0].Role != roleCoOrganizer {
				t.Fatal("role manager lost privileged invitation visibility")
			}
		})
	}
}
