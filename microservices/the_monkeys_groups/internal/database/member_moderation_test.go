package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_group/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Exercise the real transaction paths without requiring a shared database.
// In particular, a rejection must happen before permissions, bans or counts change.
func TestMemberModerationProtectsCoOrganizers(t *testing.T) {
	for _, action := range []string{"remove", "ban"} {
		for _, tc := range []struct {
			name, actor, target string
			want                codes.Code
		}{
			{"moderator cannot moderate co-organizer", roleModerator, roleCoOrganizer, codes.PermissionDenied},
			{"moderator can moderate member", roleModerator, roleMember, codes.OK},
			{"co-organizer can manage co-organizer", roleCoOrganizer, roleCoOrganizer, codes.OK},
			{"organizer can manage co-organizer", roleOrganizer, roleCoOrganizer, codes.OK},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				state := &moderationDBState{actorRole: tc.actor, targetRole: tc.target, targetStatus: memberStatusActive}
				db := sql.OpenDB(moderationConnector{state})
				t.Cleanup(func() { db.Close() })
				groups := &groupDB{db: db}
				req := &pb.UpdateMemberRoleReq{Slug: "fixture", AccountId: "actor", TargetUsername: "target"}
				var err error
				if action == "remove" {
					err = groups.RemoveMember(context.Background(), req)
				} else {
					err = groups.BanMember(context.Background(), req)
				}
				if got := status.Code(err); got != tc.want {
					t.Fatalf("got %v (%v), want %v; writes=%d committed=%v", got, err, tc.want, state.writes, state.committed)
				}
				if tc.want != codes.OK && (state.writes != 0 || state.committed) {
					t.Fatalf("denied moderation changed state: writes=%d committed=%v", state.writes, state.committed)
				}
				if tc.want == codes.OK && (state.writes == 0 || !state.committed) {
					t.Fatal("permitted moderation did not commit")
				}
			})
		}
	}
}

type moderationDBState struct {
	actorRole, targetRole, targetStatus string
	writes                              int
	committed                           bool
}
type moderationConnector struct{ state *moderationDBState }

func (c moderationConnector) Connect(context.Context) (driver.Conn, error) {
	return &moderationConn{c.state}, nil
}
func (c moderationConnector) Driver() driver.Driver { return moderationDriver{} }

type moderationDriver struct{}

func (moderationDriver) Open(string) (driver.Conn, error) { return nil, fmt.Errorf("use connector") }

type moderationConn struct{ state *moderationDBState }

func (c *moderationConn) Prepare(string) (driver.Stmt, error) {
	return nil, fmt.Errorf("unexpected prepare")
}
func (c *moderationConn) Close() error              { return nil }
func (c *moderationConn) Begin() (driver.Tx, error) { return &moderationTx{c.state}, nil }
func (c *moderationConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	c.state.writes++
	return driver.RowsAffected(1), nil
}
func (c *moderationConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	q := strings.Join(strings.Fields(query), " ")
	actorID := int64(2)
	if c.state.actorRole == roleOrganizer {
		actorID = 1
	}
	var values []driver.Value
	switch {
	case strings.HasPrefix(q, "SELECT id, organizer_id, visibility, status FROM groups"):
		values = []driver.Value{int64(10), int64(1), "public", "published"}
	case strings.HasPrefix(q, "SELECT id FROM user_account WHERE account_id"):
		values = []driver.Value{actorID}
	case strings.HasPrefix(q, "SELECT id, organizer_id FROM groups"):
		values = []driver.Value{int64(10), int64(1)}
	case strings.HasPrefix(q, "SELECT COUNT(1) FROM group_permissions"):
		allowed := int64(1)
		if args[2].Value == permManageRoles && c.state.actorRole == roleModerator {
			allowed = 0
		}
		values = []driver.Value{allowed}
	case strings.HasPrefix(q, "SELECT id FROM user_account WHERE username"):
		values = []driver.Value{int64(3)}
	case strings.HasPrefix(q, "SELECT organizer_id FROM groups"):
		values = []driver.Value{int64(1)}
	case strings.HasPrefix(q, "SELECT status FROM group_members"):
		if c.state.targetStatus == "" {
			return &moderationRows{values: []driver.Value{nil}, done: true}, nil
		}
		values = []driver.Value{c.state.targetStatus}
	case strings.HasPrefix(q, "SELECT role, status FROM group_members"):
		if c.state.targetStatus == "" {
			return &moderationRows{values: []driver.Value{nil, nil}, done: true}, nil
		}
		values = []driver.Value{c.state.targetRole, c.state.targetStatus}
	case strings.HasPrefix(q, "SELECT role FROM group_members"):
		values = []driver.Value{c.state.targetRole}
	case strings.HasPrefix(q, "SELECT EXISTS (SELECT 1 FROM group_bans"):
		values = []driver.Value{false}
	case strings.HasPrefix(q, "INSERT INTO group_invites"):
		c.state.writes++
		values = []driver.Value{int64(20)}
	case strings.HasPrefix(q, "SELECT i.id, i.group_id, i.token"):
		role := roleCoOrganizer
		if strings.Contains(q, "i.role = 'member'") {
			role = roleMember
		}
		values = []driver.Value{int64(20), int64(10), "synthetic-token", role, int64(0), int64(0), nil, "actor", nil, false, "fixture", "Fixture", "public"}
	default:
		return nil, fmt.Errorf("unexpected query: %s", q)
	}
	return &moderationRows{values: values}, nil
}

type moderationTx struct{ state *moderationDBState }

func (tx *moderationTx) Commit() error   { tx.state.committed = true; return nil }
func (tx *moderationTx) Rollback() error { return nil }

type moderationRows struct {
	values []driver.Value
	done   bool
}

func (r *moderationRows) Columns() []string { return make([]string, len(r.values)) }
func (r *moderationRows) Close() error      { return nil }
func (r *moderationRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	copy(dest, r.values)
	r.done = true
	return nil
}
