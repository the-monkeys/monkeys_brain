package database

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	modpb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type catalogChecker = func(context.Context, *modpb.CheckRequest) (*modpb.CheckResponse, error)
type catalogReader interface {
	publicDiscussionIDs(context.Context, string, catalogChecker) ([]string, string, error)
}

func catalogDB(t *testing.T) (catalogReader, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	reader, ok := any(&discussionDB{db: sqlDB}).(catalogReader)
	if !ok {
		t.Fatal("anonymous ID-only catalogue reader is missing")
	}
	return reader, mock
}

const catalogSelectPattern = `(?s)SELECT p.public_id, p.id, p.created_at FROM discussion_posts p LEFT JOIN groups g ON g.id = p.group_id WHERE p.status = 'visible' AND \(\s*\(p.group_id IS NULL AND p.audience <> 'group_only'\)\s*OR \(g.visibility = 'public' AND g.status = 'published' AND p.audience = 'public'\)\s*\)`

func catalogRows(start, count int) *sqlmock.Rows {
	rows := sqlmock.NewRows([]string{"public_id", "id", "created_at"})
	for i := start; i < start+count; i++ {
		rows.AddRow(fmt.Sprintf("post%d", i), int64(20000-i), time.Unix(int64(20000-i), 0))
	}
	return rows
}
func allowCatalog(t *testing.T, denied map[string]bool) catalogChecker {
	return func(_ context.Context, req *modpb.CheckRequest) (*modpb.CheckResponse, error) {
		t.Helper()
		if req.AccountId != "" || len(req.Targets) > 100 {
			t.Fatalf("non-anonymous or unbounded policy request: %v", req)
		}
		out := &modpb.CheckResponse{}
		for _, target := range req.Targets {
			if target.Kind != "discussion" {
				t.Fatal(target)
			}
			item := &modpb.Access{Target: target, Revision: 1, ScanStatus: "unknown", IsNsfw: denied[target.Id]}
			if strings.HasPrefix(target.Id, "missing") {
				item.Reason = "not_found"
			}
			out.Items = append(out.Items, item)
		}
		return out, nil
	}
}
func TestPublicCatalogIDPagesAndApprovedLookahead(t *testing.T) {
	db, mock := catalogDB(t)
	mock.ExpectQuery(catalogSelectPattern + ` ORDER BY p.created_at DESC, p.id DESC LIMIT 1000`).WillReturnRows(catalogRows(0, 1000)).RowsWillBeClosed()
	mock.ExpectQuery(catalogSelectPattern+` AND \(p.created_at, p.id\) < \(\$1, \$2\) ORDER BY p.created_at DESC, p.id DESC LIMIT 1000`).WithArgs(time.Unix(19001, 0), int64(19001)).WillReturnRows(catalogRows(1000, 2)).RowsWillBeClosed()
	ids, next, err := db.publicDiscussionIDs(context.Background(), "", allowCatalog(t, map[string]bool{"post5": true}))
	if err != nil || len(ids) != 1000 || next != "post1000" || ids[5] != "post6" {
		t.Fatalf("len=%d next=%q err=%v", len(ids), next, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestPublicCatalogTerminalFiltersAllMasks(t *testing.T) {
	db, mock := catalogDB(t)
	rows := sqlmock.NewRows([]string{"public_id", "id", "created_at"}).AddRow("safe", 3, time.Unix(3, 0)).AddRow("nsfw", 2, time.Unix(2, 0)).AddRow("missing-private", 1, time.Unix(1, 0))
	mock.ExpectQuery(catalogSelectPattern).WillReturnRows(rows).RowsWillBeClosed()
	ids, next, err := db.publicDiscussionIDs(context.Background(), "", allowCatalog(t, map[string]bool{"nsfw": true}))
	if err != nil || strings.Join(ids, ",") != "safe" || next != "" {
		t.Fatalf("%v %q %v", ids, next, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestPublicCatalogRejectsMalformedAndInaccessibleCursors(t *testing.T) {
	for _, cursor := range []string{" bad", "bad/one", strings.Repeat("a", 256)} {
		t.Run(cursor[:3], func(t *testing.T) {
			db, mock := catalogDB(t)
			_, _, err := db.publicDiscussionIDs(context.Background(), cursor, allowCatalog(t, nil))
			if status.Code(err) != codes.InvalidArgument {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, hidden := range []bool{false, true} {
		t.Run(fmt.Sprint(hidden), func(t *testing.T) {
			db, mock := catalogDB(t)
			rows := sqlmock.NewRows([]string{"public_id", "id", "created_at"})
			if !hidden {
				rows.AddRow("nsfw", 1, time.Unix(1, 0))
			}
			mock.ExpectQuery(catalogSelectPattern + ` AND p.public_id = \$1`).WithArgs("nsfw").WillReturnRows(rows)
			_, _, err := db.publicDiscussionIDs(context.Background(), "nsfw", allowCatalog(t, map[string]bool{"nsfw": true}))
			if status.Code(err) != codes.InvalidArgument {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestPublicCatalogFailsClosedOnPolicyFailureAndScanBudget(t *testing.T) {
	for _, mode := range []string{"error", "missing", "wrong-target", "invalid-access", "budget"} {
		t.Run(mode, func(t *testing.T) {
			db, mock := catalogDB(t)
			batches := 1
			if mode == "budget" {
				batches = 10
			}
			for i := 0; i < batches; i++ {
				mock.ExpectQuery(catalogSelectPattern).WillReturnRows(catalogRows(i*1000, 1000)).RowsWillBeClosed()
			}
			check := func(_ context.Context, req *modpb.CheckRequest) (*modpb.CheckResponse, error) {
				if mode == "error" {
					return nil, fmt.Errorf("unavailable")
				}
				out := &modpb.CheckResponse{}
				for _, target := range req.Targets {
					item := &modpb.Access{Target: target, IsNsfw: true, Revision: 1, ScanStatus: "unknown"}
					if mode == "wrong-target" {
						item.Target = &modpb.Target{Kind: "blog", Id: target.Id}
					}
					if mode == "invalid-access" {
						item.Revision = 0
					}
					out.Items = append(out.Items, item)
				}
				if mode == "missing" {
					out.Items = nil
				}
				return out, nil
			}
			ids, next, err := db.publicDiscussionIDs(context.Background(), "", check)
			if status.Code(err) != codes.Unavailable || len(ids) != 0 || next != "" {
				t.Fatalf("%v %q %v", ids, next, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPublicCatalogUsesRealAnonymousModerationStore(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db := &discussionDB{db: sqlDB}
	mock.ExpectQuery(catalogSelectPattern).WillReturnRows(sqlmock.NewRows([]string{"public_id", "id", "created_at"}).AddRow("safe", 3, time.Unix(3, 0)).AddRow("labelled", 2, time.Unix(2, 0)).AddRow("scanner", 1, time.Unix(1, 0))).RowsWillBeClosed()
	mock.ExpectBegin()
	for _, id := range []string{"safe", "labelled", "scanner"} {
		mock.ExpectQuery("SELECT p.id,COALESCE").WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"id", "author", "account", "status", "group", "audience", "visibility", "group_status"}).AddRow(1, 2, "owner", "visible", 0, "public", "", "")).RowsWillBeClosed()
	}
	mock.ExpectQuery(`(?s)WITH wanted AS.*content_media_owners.*is_nsfw IS TRUE.*GROUP BY`).WithArgs(`{"discussion","discussion","discussion"}`, `{"safe","labelled","scanner"}`).WillReturnRows(sqlmock.NewRows([]string{"kind", "target_id"}).AddRow("discussion", "scanner")).RowsWillBeClosed()
	for _, id := range []string{"safe", "labelled", "scanner"} {
		mock.ExpectQuery("SELECT author_nsfw,staff_nsfw,scanner_nsfw").WithArgs("discussion", id).WillReturnRows(sqlmock.NewRows([]string{"author", "staff", "scanner", "revision", "status"}).AddRow(id == "labelled", false, false, 1, "unknown")).RowsWillBeClosed()
	}
	mock.ExpectCommit()
	ids, next, err := db.ListPublicDiscussionIDs(context.Background(), "")
	if err != nil || strings.Join(ids, ",") != "safe" || next != "" {
		t.Fatalf("%v %q %v", ids, next, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestPublicCatalogScopedCursorUsesTimestampAndIDTieBreak(t *testing.T) {
	db, mock := catalogDB(t)
	at := time.Unix(100, 0)
	mock.ExpectQuery(catalogSelectPattern + ` AND p.public_id = \$1`).WithArgs("cursor").WillReturnRows(sqlmock.NewRows([]string{"public_id", "id", "created_at"}).AddRow("cursor", 10, at))
	mock.ExpectQuery(catalogSelectPattern+` AND \(p.created_at, p.id\) < \(\$1, \$2\) ORDER BY p.created_at DESC, p.id DESC LIMIT 1000`).WithArgs(at, int64(10)).WillReturnRows(sqlmock.NewRows([]string{"public_id", "id", "created_at"}).AddRow("older-tie", 9, at)).RowsWillBeClosed()
	ids, next, err := db.publicDiscussionIDs(context.Background(), "cursor", allowCatalog(t, nil))
	if err != nil || strings.Join(ids, ",") != "older-tie" || next != "" {
		t.Fatalf("%v %q %v", ids, next, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestPublicCatalogExactPageAndEmptyAreTerminal(t *testing.T) {
	for _, n := range []int{0, 1000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			db, mock := catalogDB(t)
			mock.ExpectQuery(catalogSelectPattern).WillReturnRows(catalogRows(0, n)).RowsWillBeClosed()
			if n == 1000 {
				mock.ExpectQuery(catalogSelectPattern).WillReturnRows(catalogRows(1000, 0)).RowsWillBeClosed()
			}
			ids, next, err := db.publicDiscussionIDs(context.Background(), "", allowCatalog(t, nil))
			if err != nil || ids == nil || len(ids) != n || next != "" {
				t.Fatalf("%v %q %v", ids, next, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
