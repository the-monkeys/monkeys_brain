package topicenrichment

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/the-monkeys/the_monkeys/common/publiccatalog"
	"github.com/the-monkeys/the_monkeys/config"
)

func TestOrbiterOutageKeepsOnlyApprovedPublicStories(t *testing.T) {
	dsn := os.Getenv("ORBITER_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set ORBITER_TEST_DATABASE_URL to a disposable database")
	}
	t.Setenv("ORBITER_TENANT_ID", "local")
	t.Setenv("ORBITER_EDITOR_ACCOUNT_ID", "editor")
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
CREATE TEMP TABLE user_account AS SELECT 1 id, 'editor' account_id;
CREATE TEMP TABLE groups(id int, visibility text);
CREATE TEMP TABLE blog AS SELECT 1 id, 1 user_id, NULL::int group_id, 'Published' status,
    name blog_id, CASE WHEN name='private' THEN 'private' ELSE 'public' END audience
    FROM unnest(ARRAY['approved','withdrawn','private','summary','unlinked','other']) name;
CREATE TEMP TABLE orbiter_sync AS SELECT tenant, now()-interval '1 day' checked_at,
    now()-interval '1 day' reconciled_at FROM unnest(ARRAY['local','other']) tenant;
CREATE TEMP TABLE orbiter_source AS SELECT CASE WHEN blog_id='other' THEN 'other' ELSE 'local' END tenant,
    blog_id, blog_id<>'withdrawn' available, blog_id='summary' summary_only FROM blog WHERE blog_id<>'unlinked'`); err != nil {
		t.Fatal(err)
	}
	registry, err := NewSQLRegistry(db)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := registry.PublicCatalogIDs(context.Background(), publiccatalog.Request{Orbiter: true})
	if err != nil || len(ids) != 1 || ids[0] != "approved" {
		t.Fatalf("expected only the previously approved story during an outage, got %v, err %v", ids, err)
	}
}

func TestPublicCatalogPoolPreservesPrimaryTLSCompatibility(t *testing.T) {
	for _, tc := range []struct {
		enabled    bool
		mode, want string
	}{{false, "", "disable"}, {true, "", "require"}, {false, "require", "require"}, {false, "verify-full", "verify-full"}, {true, "disable", "disable"}} {
		cfg := &config.Config{Postgresql: config.Postgresql{PrimaryDB: config.Database{DBHost: "127.0.0.1", DBPort: 1, DBName: "monkeys", DBUsername: "catalog-reader"}}}
		cfg.TopicSemantics.Enabled = tc.enabled
		cfg.TopicSemantics.DBSSLMode = tc.mode
		selected := publicCatalogRegistryConfig(cfg)
		dsn, err := PostgresDSN(selected.Postgresql.PrimaryDB, selected.TopicSemantics.DBSSLMode)
		if err != nil {
			t.Fatal(err)
		}
		endpoint, _ := url.Parse(dsn)
		if endpoint.Query().Get("sslmode") != tc.want || cfg.TopicSemantics.DBSSLMode != tc.mode {
			t.Fatal("primary TLS compatibility or caller configuration changed")
		}
		registry, err := OpenPublicCatalogRegistry(cfg)
		if err != nil || registry == nil {
			t.Fatal("lazy pool required inference or a live connection", err)
		}
		if registry.db.Stats().OpenConnections != 0 {
			t.Fatal("pool opened eagerly")
		}
		registry.Close()
	}
}

func TestPublicCatalogSQLUsesPublishedPublicOwnerAndGroupACL(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	registry, _ := NewSQLRegistry(db)
	query := `(?s)SELECT b.blog_id FROM blog b JOIN user_account u ON u.id=b.user_id LEFT JOIN groups g ON g.id=b.group_id WHERE b.status=\$1 AND b.audience='public' AND COALESCE\(g.visibility,''\) NOT IN \('private','unlisted'\) AND b.id>\$2 AND b.id<=\$3 ORDER BY b.id LIMIT 500`
	mock.ExpectQuery(query).WithArgs("Published", int64(0), int64(500)).WillReturnRows(sqlmock.NewRows([]string{"blog_id"}).AddRow("eligible"))
	ids, err := registry.PublicCatalogIDs(context.Background(), publiccatalog.Request{Partition: "0"})
	if err != nil || len(ids) != 1 || ids[0] != "eligible" {
		t.Fatalf("%v %v", ids, err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPublicCatalogSQLManifestContinuesAfterFiveThousandPartitions(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	registry, _ := NewSQLRegistry(db)
	rows := sqlmock.NewRows([]string{"partition"})
	for i := 1; i <= 5001; i++ {
		rows.AddRow(int64(i))
	}
	mock.ExpectQuery(`(?s)SELECT DISTINCT .*JOIN user_account.*LEFT JOIN groups.*b.status=\$1.*b.audience='public'.*NOT IN.*>\$2.*ORDER BY.*LIMIT 5001`).WithArgs("Published", int64(0)).WillReturnRows(rows)
	result, err := registry.PublicCatalogPartitions(context.Background(), "0")
	if err != nil || len(result.Partitions) != 5000 || result.Partitions[0] != "1" || result.Partitions[4999] != "5000" || result.NextPartition != "5000" {
		t.Fatalf("length=%d next=%s err=%v", len(result.Partitions), result.NextPartition, err)
	}
	mock.ExpectQuery(`(?s)SELECT DISTINCT .*LIMIT 5001`).WithArgs("Published", int64(5000)).WillReturnRows(sqlmock.NewRows([]string{"partition"}).AddRow(int64(5001)))
	result, err = registry.PublicCatalogPartitions(context.Background(), result.NextPartition)
	if err != nil || fmt.Sprint(result.Partitions) != "[5001]" || result.NextPartition != "" {
		t.Fatal(result, err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPublicCatalogSQLFailuresAreNotSuccessfulEmptyPages(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	registry, _ := NewSQLRegistry(db)
	mock.ExpectQuery(`SELECT DISTINCT`).WillReturnError(errors.New("offline"))
	if _, err := registry.PublicCatalogPartitions(context.Background(), ""); err == nil {
		t.Fatal("SQL outage became empty manifest")
	}
	mock.ExpectQuery(`SELECT b.blog_id`).WillReturnError(errors.New("offline"))
	if _, err := registry.PublicCatalogIDs(context.Background(), publiccatalog.Request{BlogID: "removed"}); err == nil {
		t.Fatal("SQL outage became absent article")
	}
}
