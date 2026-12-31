package database

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"testing"
)

func TestMembershipScopeBeforeCountAndPage(t *testing.T) {
	for _, tc := range []struct {
		actor   string
		profile bool
		public  bool
		want    string
	}{{"", false, false, ""}, {"other", false, false, "other"}, {"owner", false, false, "owner"}, {"owner", false, true, ""},
		{"", true, false, ""}, {"member", true, false, "member"}, {"owner", true, false, "owner"}, {"owner", true, true, ""}} {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		mock.ExpectQuery("SELECT id FROM user_account WHERE username").WithArgs("person").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
		scope := "g.visibility = 'public' AND g.status = 'published'.*SELECT 1 FROM user_account WHERE id = .* AND account_id = NULLIF"
		if tc.profile {
			scope = "g.status = 'published'.*g.visibility = 'public' OR .*g.organizer_id = .* AND ua.account_id = NULLIF"
		}
		mock.ExpectQuery(scope).WithArgs(7, tc.want).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectQuery(scope+".*LIMIT").WithArgs(7, tc.want, sqlmock.AnyArg(), 0).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		if _, _, err := (&groupDB{db: db}).GetUserGroups(t.Context(), &pb.ListGroupsReq{Username: "person", AccountId: tc.actor, PublicOnly: tc.public, ProfileOnly: tc.profile}); err != nil {
			t.Fatal(err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
}
