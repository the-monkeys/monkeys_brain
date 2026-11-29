package database

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func orgTestDB(t *testing.T) (*groupDB, sqlmock.Sqlmock) {
	t.Helper()
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
		conn.Close()
	})
	return &groupDB{db: conn}, mock
}

func orgGroupRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "slug", "name", "description", "visibility", "status", "city", "region", "country", "timezone", "latitude", "longitude", "cover_image", "logo_image", "account_id", "username", "member_count", "created_at", "updated_at"}).AddRow(12, "college-abc", "College", nil, "private", "draft", nil, nil, nil, "UTC", nil, nil, nil, nil, "owner-id", "owner", 1, time.Now(), time.Now())
}

func expectOrgHydration(mock sqlmock.Sqlmock) {
	mock.ExpectQuery("SELECT.*g.id.*FROM groups g JOIN user_account").WithArgs(int64(12)).WillReturnRows(orgGroupRows())
	mock.ExpectQuery("SELECT topic_name FROM group_topics").WithArgs(int64(12)).WillReturnRows(sqlmock.NewRows([]string{"topic_name"}))
	mock.ExpectQuery("SELECT.*FROM group_rules").WithArgs(int64(12)).WillReturnRows(sqlmock.NewRows([]string{"id", "group_id", "title", "body", "sort_order", "created_at", "updated_at"}))
	mock.ExpectQuery("WITH viewer AS").WithArgs(int64(12), "owner-id").WillReturnRows(sqlmock.NewRows([]string{"owner", "role", "standing"}).AddRow(true, "organizer", "active"))
}

func expectOrgCreation(mock sqlmock.Sqlmock) {
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id FROM user_account").WithArgs("owner-id").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectQuery("INSERT INTO groups").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(12))
	mock.ExpectExec("INSERT INTO group_members").WithArgs(int64(12), int64(7), "organizer", "active").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("DELETE FROM group_topics").WithArgs(int64(12)).WillReturnResult(sqlmock.NewResult(0, 0))
}

func TestCreateOrganizationAtomic(t *testing.T) {
	db, mock := orgTestDB(t)
	expectOrgCreation(mock)
	mock.ExpectExec("INSERT INTO organizations").WithArgs(int64(12)).WillReturnResult(sqlmock.NewResult(1, 1))
	expectOrgHydration(mock)
	mock.ExpectCommit()
	g, err := db.CreateOrganization(context.Background(), &pb.CreateGroupReq{AccountId: "owner-id", Name: "College", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if g.Slug != "college-abc" || g.OrganizerAccountId != "owner-id" || g.Status != "draft" || g.ViewerMemberStatus != "active" {
		t.Fatalf("wrong organization: %v", g)
	}
}

func TestOrganizationMarkerFailureRollsBackCreation(t *testing.T) {
	db, mock := orgTestDB(t)
	expectOrgCreation(mock)
	mock.ExpectExec("INSERT INTO organizations").WithArgs(int64(12)).WillReturnError(errors.New("marker unavailable"))
	mock.ExpectRollback()
	g, err := db.CreateOrganization(context.Background(), &pb.CreateGroupReq{AccountId: "owner-id", Name: "College", Visibility: "private"})
	if g != nil || status.Code(err) != codes.Internal {
		t.Fatalf("got %v, %v", g, err)
	}
	if strings.Contains(err.Error(), "marker unavailable") {
		t.Fatal("database details leaked")
	}
}

func TestOrdinaryCreationDoesNotClassifyOrganization(t *testing.T) {
	db, mock := orgTestDB(t)
	expectOrgCreation(mock)
	expectOrgHydration(mock)
	mock.ExpectCommit()
	if _, err := db.CreateGroup(context.Background(), &pb.CreateGroupReq{AccountId: "owner-id", Name: "College", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
}

func TestCreateOrganizationRejectsInvalidInputBeforeTransaction(t *testing.T) {
	for _, req := range []*pb.CreateGroupReq{nil, {}, {AccountId: "owner-id", Name: "College"}, {AccountId: "owner-id", Name: "College", Visibility: "bad"}, {AccountId: "owner-id", Name: "   ", Visibility: "private"}} {
		db, _ := orgTestDB(t)
		if _, err := db.CreateOrganization(context.Background(), req); status.Code(err) != codes.InvalidArgument && status.Code(err) != codes.Unauthenticated {
			t.Fatalf("expected validation error, got %v", err)
		}
	}
}

func TestOrganizationDetailDoesNotTreatOrdinaryGroupAsOrganization(t *testing.T) {
	db, mock := orgTestDB(t)
	mock.ExpectQuery("SELECT g.id FROM groups g JOIN organizations").WithArgs("ordinary").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	if _, err := db.GetOrganization(context.Background(), &pb.GetGroupReq{Slug: "ordinary"}); status.Code(err) != codes.NotFound {
		t.Fatalf("got %v", err)
	}
}

func TestPublicOrganizationsIgnoreDraftStatusAndKeepCountScoped(t *testing.T) {
	db, mock := orgTestDB(t)
	filter := `g.visibility = 'public' AND g.status = $1 AND EXISTS (SELECT 1 FROM organizations o WHERE o.group_id = g.id)`
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(1)") + ".*" + regexp.QuoteMeta(filter)).WithArgs("published").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("SELECT.*"+regexp.QuoteMeta(filter)+".*LIMIT").WithArgs("published", int32(20), int32(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "description", "visibility", "status", "city", "region", "country", "timezone", "latitude", "longitude", "cover_image", "logo_image", "account_id", "username", "member_count", "created_at", "updated_at", "topics"}))
	req := &pb.ListGroupsReq{Status: "draft", Offset: -5}
	groups, total, err := db.ListOrganizations(context.Background(), req)
	if err != nil || len(groups) != 0 || total != 0 {
		t.Fatalf("got %v %v %v", groups, total, err)
	}
	if req.Status != "draft" || req.Offset != -5 {
		t.Fatal("request mutated")
	}
}

func TestMineOrganizationsRejectOtherIdentity(t *testing.T) {
	for _, req := range []*pb.ListGroupsReq{nil, {}, {AccountId: "member-id", Username: "someone-else"}} {
		db, _ := orgTestDB(t)
		if _, _, err := db.GetUserOrganizations(context.Background(), req); status.Code(err) != codes.Unauthenticated && status.Code(err) != codes.InvalidArgument {
			t.Fatalf("got %v", err)
		}
	}
}

func TestMineOrganizationsUsesActiveMembershipAndOrganizationMarker(t *testing.T) {
	db, mock := orgTestDB(t)
	mock.ExpectQuery("SELECT id FROM user_account").WithArgs("member-id").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(9))
	filter := `AND gm.status = 'active' AND EXISTS (SELECT 1 FROM organizations o WHERE o.group_id = g.id)`
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(1)") + ".*" + regexp.QuoteMeta(filter)).WithArgs(int64(9)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("SELECT.*"+regexp.QuoteMeta(filter)+".*LIMIT").WithArgs(int64(9), int32(20), int32(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "description", "visibility", "status", "city", "region", "country", "timezone", "latitude", "longitude", "cover_image", "logo_image", "account_id", "username", "member_count", "created_at", "updated_at", "topics", "role"}))
	if _, _, err := db.GetUserOrganizations(context.Background(), &pb.ListGroupsReq{AccountId: "member-id"}); err != nil {
		t.Fatal(err)
	}
}

func TestMinePublicOnlyCannotLoseOrganizationFilter(t *testing.T) {
	db, mock := orgTestDB(t)
	mock.ExpectQuery("SELECT id FROM user_account").WithArgs("member-id").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(9))
	filter := regexp.QuoteMeta(organizationOnlyFilter) + ".*g.visibility = 'public' AND g.status = 'published'"
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(1)") + ".*" + filter).WithArgs(int64(9)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("SELECT.*"+filter+".*LIMIT").WithArgs(int64(9), int32(20), int32(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "description", "visibility", "status", "city", "region", "country", "timezone", "latitude", "longitude", "cover_image", "logo_image", "account_id", "username", "member_count", "created_at", "updated_at", "topics", "role"}))
	if _, _, err := db.GetUserOrganizations(context.Background(), &pb.ListGroupsReq{AccountId: "member-id", PublicOnly: true}); err != nil {
		t.Fatal(err)
	}
}

func TestPublicGroupProfileCannotExposePrivateOrganizations(t *testing.T) {
	db, mock := orgTestDB(t)
	mock.ExpectQuery("SELECT id FROM user_account WHERE username").WithArgs("owner").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(9))
	filter := regexp.QuoteMeta(" AND g.visibility = 'public' AND g.status = 'published'")
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(1)") + ".*" + filter).WithArgs(int64(9)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("SELECT.*"+filter+".*LIMIT").WithArgs(int64(9), int32(20), int32(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "description", "visibility", "status", "city", "region", "country", "timezone", "latitude", "longitude", "cover_image", "logo_image", "account_id", "username", "member_count", "created_at", "updated_at", "topics", "role"}))
	_, total, err := db.GetUserGroups(context.Background(), &pb.ListGroupsReq{Username: "owner"})
	if err != nil || total != 0 {
		t.Fatalf("public profile leaked: %d %v", total, err)
	}
}

func TestLegacyGroupDirectoryCannotListDraftOrganizations(t *testing.T) {
	db, mock := orgTestDB(t)
	filter := regexp.QuoteMeta("g.visibility = 'public' AND g.status = $1")
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(1)") + ".*" + filter).WithArgs("published").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("SELECT.*"+filter+".*LIMIT").WithArgs("published", int32(20), int32(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "description", "visibility", "status", "city", "region", "country", "timezone", "latitude", "longitude", "cover_image", "logo_image", "account_id", "username", "member_count", "created_at", "updated_at", "topics"}))
	if _, _, err := db.ListGroups(context.Background(), &pb.ListGroupsReq{Status: "draft"}); err != nil {
		t.Fatal(err)
	}
}
