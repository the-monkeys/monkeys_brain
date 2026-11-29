package database

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Opt-in only. The test runner uses an isolated network-less disposable
// PostgreSQL container, never an application's existing database or volumes.
func TestOrganizationPostgresIntegration(t *testing.T) {
	dsn := os.Getenv("MONKEYS_ORG_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated organization_test PostgreSQL")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Path != "/organization_test" {
		t.Fatal("only the dedicated loopback organization_test database is allowed")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = admin.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("org_it_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	if _, err = admin.ExecContext(ctx, "CREATE EXTENSION IF NOT EXISTS pg_trgm"); err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()
	conn, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	db := &groupDB{db: conn}
	exec := func(query string) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE user_account(id BIGINT PRIMARY KEY, account_id TEXT UNIQUE NOT NULL, username TEXT UNIQUE NOT NULL);
 INSERT INTO user_account VALUES (1,'owner','owner'),(2,'manager','manager'),(3,'moderator','moderator'),(4,'stranger','stranger');`)
	root := filepath.Join("..", "..", "..", "..", "schema")
	base, err := os.ReadFile(filepath.Join(root, "000011_meetup_communities.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	end := strings.Index(string(base), "CREATE TABLE IF NOT EXISTS venues")
	if end < 0 {
		t.Fatal("group migration section not found")
	}
	exec(string(base[:end]))
	// Minimal event tables support the unchanged group deletion payment guard.
	exec(`CREATE TABLE events(id BIGINT PRIMARY KEY,group_id BIGINT REFERENCES groups(id));
 CREATE TABLE event_payments(event_id BIGINT REFERENCES events(id));
 CREATE TABLE event_attendees(event_id BIGINT REFERENCES events(id),status TEXT,payment_id TEXT,amount_captured_paise BIGINT,amount_paid BIGINT);`)
	invites, err := os.ReadFile(filepath.Join(root, "000012_group_invites.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	exec(string(invites))
	up, err := os.ReadFile(filepath.Join(root, "000026_organization_profiles.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	exec(string(up))
	down, err := os.ReadFile(filepath.Join(root, "000026_organization_profiles.down.sql"))
	if err != nil {
		t.Fatal(err)
	}
	create := func(name, visibility string, org bool) *pb.Group {
		t.Helper()
		req := &pb.CreateGroupReq{AccountId: "owner", Name: name, Visibility: visibility}
		var g *pb.Group
		var e error
		if org {
			g, e = db.CreateOrganization(ctx, req)
		} else {
			g, e = db.CreateGroup(ctx, req)
		}
		if e != nil {
			t.Fatal(e)
		}
		return g
	}
	private := create("Private college", "private", true)
	public := create("Public company", "public", true)
	ordinary := create("Ordinary community", "public", false)
	draftOnly := create("Unpublished institution", "public", true)
	for _, g := range []*pb.Group{private, public, ordinary} {
		if _, err = db.SetGroupStatus(ctx, g.Slug, "owner", "published"); err != nil {
			t.Fatal(err)
		}
	}
	groups, total, err := db.ListOrganizations(ctx, &pb.ListGroupsReq{Status: "draft"})
	if err != nil || total != 1 || len(groups) != 1 || groups[0].Slug != public.Slug {
		t.Fatalf("public isolation: %v %v %v", groups, total, err)
	}
	_, total, err = db.ListOrganizations(ctx, &pb.ListGroupsReq{Query: "Private college"})
	if err != nil || total != 0 {
		t.Fatalf("private count leak: %d %v", total, err)
	}
	groups, total, err = db.GetUserOrganizations(ctx, &pb.ListGroupsReq{AccountId: "owner"})
	if err != nil || total != 3 || len(groups) != 3 {
		t.Fatalf("owner memberships: %d %v", total, err)
	}
	_, total, err = db.GetUserOrganizations(ctx, &pb.ListGroupsReq{AccountId: "stranger"})
	if err != nil || total != 0 {
		t.Fatalf("stranger memberships: %d %v", total, err)
	}
	for _, actor := range []string{"", "stranger"} {
		visible, count, e := db.GetUserGroups(ctx, &pb.ListGroupsReq{Username: "owner", AccountId: actor})
		if e != nil || count != 2 || len(visible) != 2 {
			t.Fatalf("legacy public profile: %d %v", count, e)
		}
		for _, g := range visible {
			if g.Visibility != "public" || g.Status != "published" || g.ViewerRole != "" || g.ViewerMemberStatus != "" {
				t.Fatalf("profile leaked private/viewer data: %v", g)
			}
		}
	}
	own, count, e := db.GetUserGroups(ctx, &pb.ListGroupsReq{Username: "owner", AccountId: "owner"})
	if e != nil || count != 4 || len(own) != 4 {
		t.Fatalf("self group access regressed: %d %v", count, e)
	}
	visible, count, e := db.ListGroups(ctx, &pb.ListGroupsReq{Status: "draft"})
	if e != nil || count != 2 || len(visible) != 2 {
		t.Fatalf("legacy draft discovery: %d %v", count, e)
	}
	if _, err = db.GetOrganization(ctx, &pb.GetGroupReq{Slug: ordinary.Slug}); status.Code(err) != codes.NotFound {
		t.Fatalf("ordinary group classified: %v", err)
	}
	for _, entry := range []struct{ username, role string }{{"manager", "co_organizer"}, {"moderator", "moderator"}} {
		if err = db.AddMember(ctx, &pb.AddMemberReq{Slug: private.Slug, AccountId: "owner", TargetUsername: entry.username, Role: entry.role}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.CreateInvite(ctx, &pb.CreateInviteReq{Slug: private.Slug, AccountId: "moderator", Role: "co_organizer"})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("moderator elevated invite: %v", err)
	}
	err = db.AddMember(ctx, &pb.AddMemberReq{Slug: private.Slug, AccountId: "moderator", TargetUsername: "stranger", Role: "co_organizer"})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("moderator elevated member: %v", err)
	}
	elevated, err := db.CreateInvite(ctx, &pb.CreateInviteReq{Slug: private.Slug, AccountId: "owner", Role: "co_organizer"})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := db.CreateInvite(ctx, &pb.CreateInviteReq{Slug: private.Slug, AccountId: "moderator", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := db.ListInvites(ctx, &pb.ListInvitesReq{Slug: private.Slug, AccountId: "moderator"})
	if err != nil || len(listed) != 1 || listed[0].Token != plain.Token || listed[0].Token == elevated.Token {
		t.Fatalf("elevated token disclosure: %v %v", listed, err)
	}
	listed, err = db.ListInvites(ctx, &pb.ListInvitesReq{Slug: private.Slug, AccountId: "owner"})
	if err != nil || len(listed) != 2 {
		t.Fatalf("owner invitations: %v %v", listed, err)
	}
	if err = db.RemoveMember(ctx, &pb.UpdateMemberRoleReq{Slug: private.Slug, AccountId: "owner", TargetUsername: "manager"}); err != nil {
		t.Fatal(err)
	}
	_, total, err = db.GetUserOrganizations(ctx, &pb.ListGroupsReq{AccountId: "manager"})
	if err != nil || total != 0 {
		t.Fatalf("removed manager membership: %d %v", total, err)
	}
	removed, err := db.GetOrganization(ctx, &pb.GetGroupReq{Slug: private.Slug, AccountId: "manager"})
	if err != nil || removed.ViewerMemberStatus != "removed" {
		t.Fatalf("removed standing missing: %v %v", removed, err)
	}
	// A failed marker write cannot leave a group or organizer membership behind.
	exec(`CREATE FUNCTION fail_org_marker() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test marker failure'; END $$;
 CREATE TRIGGER fail_org_marker BEFORE INSERT ON organizations FOR EACH ROW EXECUTE FUNCTION fail_org_marker();`)
	var before, after int
	if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM groups").Scan(&before); err != nil {
		t.Fatal(err)
	}
	_, err = db.CreateOrganization(ctx, &pb.CreateGroupReq{AccountId: "owner", Name: "Must roll back", Visibility: "private"})
	if status.Code(err) != codes.Internal {
		t.Fatalf("marker failure: %v", err)
	}
	if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM groups").Scan(&after); err != nil || before != after {
		t.Fatalf("orphan group left: %d %d %v", before, after, err)
	}
	exec("DROP TRIGGER fail_org_marker ON organizations; DROP FUNCTION fail_org_marker();")
	if _, err = conn.ExecContext(ctx, string(down)); err == nil {
		t.Fatal("down migration discarded existing profiles")
	}
	if _, err = db.GetOrganization(ctx, &pb.GetGroupReq{Slug: private.Slug, AccountId: "owner"}); err != nil {
		t.Fatal(err)
	}
	for _, g := range []*pb.Group{private, public, draftOnly} {
		if err = db.DeleteGroup(ctx, &pb.GroupActionReq{Slug: g.Slug, AccountId: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	exec(string(down))
	// Old group reads remain usable with no organization table after rollback.
	if _, err = db.GetGroup(ctx, &pb.GetGroupReq{Slug: ordinary.Slug}); err != nil {
		t.Fatal(err)
	}
}
