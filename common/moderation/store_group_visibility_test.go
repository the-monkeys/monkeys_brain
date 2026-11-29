package moderation

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
)

func TestOrganizationBackingGroupPolicyMatchesVisibility(t *testing.T) {
	for _, tc := range []struct {
		name, status, visibility, role string
		actor                          int64
		member, staff, want            bool
	}{
		{"public stranger", "published", "public", "", 0, false, false, true},
		{"unlisted link", "published", "unlisted", "", 0, false, false, true},
		{"private stranger", "published", "private", "", 0, false, false, false},
		{"private active member", "published", "private", "member", 3, true, false, true},
		{"draft co-organizer", "draft", "private", "co_organizer", 3, true, true, true},
		{"draft moderator", "draft", "private", "moderator", 3, true, true, true},
		{"draft ordinary member", "draft", "private", "member", 3, true, false, false},
		{"removed draft staff", "draft", "private", "co_organizer", 3, false, false, false},
		{"draft owner", "draft", "private", "organizer", 2, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			mock.ExpectQuery("SELECT g.id,g.organizer_id").WithArgs("college").WillReturnRows(sqlmock.NewRows([]string{"id", "organizer_id", "account", "status", "visibility"}).AddRow(1, 2, "owner", tc.status, tc.visibility))
			if tc.actor != 0 {
				mock.ExpectQuery("SELECT EXISTS.*FROM group_members").WithArgs(int64(1), tc.actor).WillReturnRows(sqlmock.NewRows([]string{"active"}).AddRow(tc.member))
			}
			if tc.member && tc.status != "published" && tc.actor != 2 {
				mock.ExpectQuery("SELECT EXISTS.*role IN").WithArgs(int64(1), tc.actor).WillReturnRows(sqlmock.NewRows([]string{"staff"}).AddRow(tc.staff))
			}
			_, allowed, err := loadStoreContent(context.Background(), conn, storeActor{id: tc.actor}, &pb.Target{Kind: "group", Id: "college"})
			if err != nil || allowed != tc.want {
				t.Fatalf("allowed=%v want=%v error=%v", allowed, tc.want, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestStoreOrganizationGroupVisibilityParity(t *testing.T) {
	s, db := storeFixture(t)
	execStore(t, db, `UPDATE groups SET visibility='unlisted',status='published'`)
	if got := checkStore(t, s, "", "group"); got.Reason == "not_found" {
		t.Fatalf("unlisted link hidden: %v", got)
	}
	execStore(t, db, `UPDATE groups SET visibility='private',status='draft';
 INSERT INTO group_members(group_id,user_id,status,role) SELECT g.id,u.id,'active','co_organizer' FROM groups g,user_account u WHERE u.account_id='adult';`)
	for _, role := range []string{"co_organizer", "moderator"} {
		execStore(t, db, `UPDATE group_members SET role=$1`, role)
		if got := checkStore(t, s, "adult", "group"); got.Reason == "not_found" {
			t.Fatalf("active draft %s hidden: %v", role, got)
		}
	}
	execStore(t, db, `UPDATE group_members SET role='member'`)
	if got := checkStore(t, s, "adult", "group"); got.Reason != "not_found" {
		t.Fatalf("ordinary member read draft: %v", got)
	}
	execStore(t, db, `UPDATE group_members SET role='co_organizer',status='removed'`)
	if got := checkStore(t, s, "adult", "group"); got.Reason != "not_found" {
		t.Fatalf("removed staff read draft: %v", got)
	}
	execStore(t, db, `UPDATE groups SET status='published'; UPDATE group_members SET role='member',status='active'`)
	if got := checkStore(t, s, "adult", "group"); got.Reason == "not_found" {
		t.Fatalf("active private member hidden: %v", got)
	}
}
