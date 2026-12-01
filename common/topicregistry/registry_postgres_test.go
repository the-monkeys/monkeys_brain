package topicregistry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

const registryTestEnv = "MONKEYS_TOPIC_REGISTRY_TEST_DSN"

type registryFixture struct {
	db    *sql.DB
	store *Store
	ctx   context.Context
}

func newRegistryFixture(t *testing.T) registryFixture {
	t.Helper()
	dsn := os.Getenv(registryTestEnv)
	if dsn == "" {
		t.Skip("set MONKEYS_TOPIC_REGISTRY_TEST_DSN to the authorized dedicated organization_test fixture")
	}
	address, err := url.Parse(dsn)
	if err != nil || address.Scheme != "postgres" || address.Hostname() != "127.0.0.1" || address.Port() != "15449" || address.Path != "/organization_test" || address.User == nil || address.User.Username() != "orgtest" {
		t.Fatal("only the authorized orgtest/organization_test fixture at loopback port 15449 is allowed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	t.Cleanup(cancel)
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal("could not open dedicated registry test fixture")
	}
	admin.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = admin.Close() })
	var database, user, owner string
	err = admin.QueryRowContext(ctx, `SELECT current_database(),current_user,pg_get_userbyid(datdba) FROM pg_database WHERE datname=current_database()`).Scan(&database, &user, &owner)
	if err != nil || database != "organization_test" || user != "orgtest" || owner != "orgtest" {
		t.Fatal("dedicated registry fixture identity/ownership check failed")
	}
	schema := "topicregistry_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal("could not create isolated registry schema")
	}
	t.Cleanup(func() {
		clean, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if _, err := admin.ExecContext(clean, `DROP SCHEMA `+schema+` CASCADE`); err != nil {
			t.Error("could not remove this test's isolated registry schema")
		}
	})
	params := address.Query()
	params.Set("search_path", schema+",pg_catalog")
	params.Set("application_name", schema)
	params.Set("default_transaction_isolation", "repeatable read")
	address.RawQuery = params.Encode()
	db, err := sql.Open("postgres", address.String())
	if err != nil {
		t.Fatal("could not open isolated registry pool")
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	t.Cleanup(func() { _ = db.Close() })
	f := registryFixture{db: db, store: NewStore(db), ctx: ctx}
	f.exec(t, `CREATE TABLE user_account(id BIGINT PRIMARY KEY);INSERT INTO user_account VALUES(7);`)
	initial, err := os.ReadFile(filepath.Join("..", "..", "schema", "000001_intital_relation_setup.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	begin := strings.Index(string(initial), "CREATE TABLE IF NOT EXISTS topics (")
	end := strings.Index(string(initial), "-- Blog Bookmarks")
	if begin < 0 || end <= begin {
		t.Fatal("legacy topic/follow table definition boundary changed")
	}
	// Actual legacy topics and user_interest definitions; no application schema/data.
	f.exec(t, string(initial[begin:end]))
	f.exec(t, `INSERT INTO topics(id,description,category,user_id) VALUES(41,'Legacy distributed systems','General',7),(42,'Legacy physics','Science',7);INSERT INTO user_interest(user_id,topics_id) VALUES(7,41),(7,42);`)
	f.migrate(t, "up")
	return f
}

func (f registryFixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(f.ctx, q, args...); err != nil {
		t.Fatal(err)
	}
}
func (f registryFixture) migrate(t *testing.T, direction string) {
	t.Helper()
	q, err := os.ReadFile(filepath.Join("..", "..", "schema", "000027_topic_senses."+direction+".sql"))
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, string(q))
}
func mustSense(t *testing.T, s Sense, err error) Sense {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRegistryPostgres(t *testing.T) {
	f := newRegistryFixture(t)
	t.Run("EmptyAndUnknownTopic", func(t *testing.T) {
		senses, err := f.store.ListActive(f.ctx, []int64{41, 42})
		if err != nil || senses == nil || len(senses) != 0 {
			t.Fatalf("empty registry: %v %v", senses, err)
		}
		d := sampleDefinition()
		d.TopicID = 99
		if _, err = f.store.Upsert(f.ctx, d, 0); !errors.Is(err, ErrNotFound) {
			t.Fatalf("orphan sense: %v", err)
		}
		if _, err = f.store.Get(f.ctx, uuid.NewString()); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing sense: %v", err)
		}
	})
	t.Run("CreateCASRetryAndRetirement", func(t *testing.T) {
		d := sampleDefinition()
		d.DisplayLabel = "  " + d.DisplayLabel + "  "
		a, err := f.store.Upsert(f.ctx, d, 0)
		a = mustSense(t, a, err)
		if _, err = uuid.Parse(a.ID); err != nil || a.DefinitionVersion != 1 || a.DisplayLabel != strings.TrimSpace(d.DisplayLabel) {
			t.Fatalf("invalid creation: %+v", a)
		}
		retry, err := f.store.Upsert(f.ctx, d, 0)
		if err != nil || retry != a {
			t.Fatalf("create retry changed identity/version: %+v %v", retry, err)
		}
		bad := d
		bad.Definition = "A different meaning with no expected version."
		if _, err = f.store.Upsert(f.ctx, bad, 0); !errors.Is(err, ErrConflict) {
			t.Fatalf("silent create overwrite: %v", err)
		}
		d.Definition = "कई मशीनों में वितरित संगणना।\nDistributed computation across multiple machines."
		d.TaxonomyVersion = "2026-12.v2"
		b, err := f.store.Upsert(f.ctx, d, 1)
		b = mustSense(t, b, err)
		if b.ID != a.ID || b.DefinitionVersion != 2 {
			t.Fatal("update replaced stable ID or lost version")
		}
		retry, err = f.store.Upsert(f.ctx, d, 1)
		if err != nil || retry != b {
			t.Fatalf("update retry was not idempotent: %v", err)
		}
		d.Active = false
		if _, err = f.store.Upsert(f.ctx, d, 1); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale revision overwrote definition: %v", err)
		}
		c, err := f.store.Upsert(f.ctx, d, 2)
		c = mustSense(t, c, err)
		if c.ID != a.ID || c.DefinitionVersion != 3 || c.Active {
			t.Fatal("retirement failed")
		}
		if _, err = f.store.Upsert(f.ctx, d, 1); !errors.Is(err, ErrConflict) {
			t.Fatalf("older matching version accepted: %v", err)
		}
		read, err := f.store.Get(f.ctx, a.ID)
		if err != nil || read != c {
			t.Fatalf("inactive sense unavailable to management: %v", err)
		}
		list, err := f.store.ListActive(f.ctx, []int64{41, 41, 42})
		if err != nil || len(list) != 0 {
			t.Fatalf("inactive definitions leaked: %v", err)
		}
		d.Active = true
		current, err := f.store.Upsert(f.ctx, d, 3)
		current = mustSense(t, current, err)
		noop, err := f.store.Upsert(f.ctx, d, current.DefinitionVersion)
		if err != nil || noop != current {
			t.Fatal("equal payload incremented version")
		}
	})
	t.Run("ConcurrentCreateAndUpdate", func(t *testing.T) {
		d := sampleDefinition()
		d.SenseSlug = "concurrency"
		var wg sync.WaitGroup
		type result struct {
			s   Sense
			err error
		}
		results := make(chan result, 6)
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); s, e := f.store.Upsert(f.ctx, d, 0); results <- result{s, e} }()
		}
		wg.Wait()
		close(results)
		id := ""
		for r := range results {
			if r.err != nil {
				t.Fatal(r.err)
			}
			if id == "" {
				id = r.s.ID
			}
			if r.s.ID != id || r.s.DefinitionVersion != 1 {
				t.Fatal("concurrent creation lost idempotence")
			}
		}
		results = make(chan result, 6)
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				candidate := d
				candidate.Definition = fmt.Sprintf("Distinct meaning for concurrent writer %d.", i)
				s, e := f.store.Upsert(f.ctx, candidate, 1)
				results <- result{s, e}
			}(i)
		}
		wg.Wait()
		close(results)
		winners := 0
		for r := range results {
			if r.err == nil {
				winners++
				if r.s.ID != id || r.s.DefinitionVersion != 2 {
					t.Fatal("concurrent update replaced identity")
				}
			} else if !errors.Is(r.err, ErrConflict) {
				t.Fatal(r.err)
			}
		}
		if winners != 1 {
			t.Fatalf("want exactly one CAS winner, got %d", winners)
		}
	})
	t.Run("CancelledLockedUpdateRollsBack", func(t *testing.T) {
		d := sampleDefinition()
		d.SenseSlug = "cancelled-update"
		original, err := f.store.Upsert(f.ctx, d, 0)
		if err != nil {
			t.Fatal(err)
		}
		blocker, err := f.db.BeginTx(f.ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Rollback()
		var locked string
		if err = blocker.QueryRowContext(f.ctx, `SELECT id::text FROM topic_senses WHERE id=$1 FOR UPDATE`, original.ID).Scan(&locked); err != nil {
			t.Fatal(err)
		}
		d.Definition = "This cancelled edit must never become a saved meaning."
		ctx, cancel := context.WithTimeout(f.ctx, 250*time.Millisecond)
		defer cancel()
		if _, err = f.store.Upsert(ctx, d, 1); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("blocked edit did not preserve its caller deadline: %v", err)
		}
		if err = blocker.Rollback(); err != nil {
			t.Fatal(err)
		}
		persisted, err := f.store.Get(f.ctx, original.ID)
		if err != nil || persisted != original {
			t.Fatalf("cancelled transaction changed the definition: %+v %v", persisted, err)
		}
	})
	t.Run("ActiveScopeOrderingAndLimits", func(t *testing.T) {
		d := sampleDefinition()
		d.TopicID = 42
		d.SenseSlug = "physics"
		d.DisplayLabel = "Physics topics"
		if _, err := f.store.Upsert(f.ctx, d, 0); err != nil {
			t.Fatal(err)
		}
		list, err := f.store.ListActive(f.ctx, []int64{42, 42})
		if err != nil || len(list) != 1 || list[0].TopicID != 42 {
			t.Fatalf("topic scope/deduplication: %v", err)
		}
		list, err = f.store.ListActive(f.ctx, []int64{42, 41})
		if err != nil || len(list) != 4 {
			t.Fatalf("active listing: %d %v", len(list), err)
		}
		for i := 1; i < len(list); i++ {
			if list[i-1].TopicID > list[i].TopicID || list[i-1].TopicID == list[i].TopicID && list[i-1].SenseSlug > list[i].SenseSlug {
				t.Fatal("unstable listing order")
			}
		}
		f.exec(t, `INSERT INTO topic_senses(id,topic_id,sense_slug,display_label,category,definition,taxonomy_version,active) SELECT md5('registry-limit-'||n)::uuid,42,'limit-'||n,'Bounded label','Science','A test definition.','v1',true FROM generate_series(1,$1::integer) n`, MaxListSenses)
		if _, err = f.store.ListActive(f.ctx, []int64{42}); !errors.Is(err, ErrLimit) {
			t.Fatalf("oversized list silently truncated: %v", err)
		}
		f.exec(t, `DELETE FROM topic_senses WHERE sense_slug LIKE 'limit-%'`)
	})
	t.Run("CancellationAndLegacyPreservation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(f.ctx)
		cancel()
		if _, err := f.store.ListActive(ctx, []int64{41}); !errors.Is(err, context.Canceled) {
			t.Fatalf("context cancellation lost: %v", err)
		}
		f.exec(t, `DELETE FROM topic_senses WHERE topic_id=42`)
		var topics, follows int
		if err := f.db.QueryRowContext(f.ctx, `SELECT (SELECT COUNT(*) FROM topics),(SELECT COUNT(*) FROM user_interest)`).Scan(&topics, &follows); err != nil || topics != 2 || follows != 2 {
			t.Fatal("deleting sense changed legacy topics/follows")
		}
		// The original author-created General topic flow needs no sense definition.
		f.exec(t, `INSERT INTO topics(id,description,category,user_id) VALUES(43,'New multiword author topic','General',7);INSERT INTO user_interest VALUES(7,43);`)
		f.migrate(t, "down")
		if _, err := f.store.ListActive(f.ctx, []int64{41}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("missing registry returned analytics-style zero: %v", err)
		}
		if _, err := f.store.Upsert(f.ctx, sampleDefinition(), 0); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("missing registry create: %v", err)
		}
		var description, category string
		if err := f.db.QueryRowContext(f.ctx, `SELECT description,category FROM topics WHERE id=41`).Scan(&description, &category); err != nil || description != "Legacy distributed systems" || category != "General" {
			t.Fatal("migration changed legacy topic data")
		}
		if err := f.db.QueryRowContext(f.ctx, `SELECT (SELECT COUNT(*) FROM topics),(SELECT COUNT(*) FROM user_interest)`).Scan(&topics, &follows); err != nil || topics != 3 || follows != 3 {
			t.Fatal("rollback changed legacy IDs/follows")
		}
		f.migrate(t, "up")
		list, err := f.store.ListActive(f.ctx, []int64{41, 42, 43})
		if err != nil || len(list) != 0 {
			t.Fatalf("reapplied registry: %v", err)
		}
		d := sampleDefinition()
		d.TopicID = 43
		if _, err = f.store.Upsert(f.ctx, d, 0); err != nil {
			t.Fatal(err)
		}
		f.exec(t, `DELETE FROM topics WHERE id=43`)
		var senses int
		if err = f.db.QueryRowContext(f.ctx, `SELECT COUNT(*) FROM topic_senses`).Scan(&senses); err != nil || senses != 0 {
			t.Fatal("legacy deletion left orphan senses")
		}
		if err = f.db.QueryRowContext(f.ctx, `SELECT COUNT(*) FROM topics WHERE id IN (41,42)`).Scan(&topics); err != nil || topics != 2 {
			t.Fatal("cascade deleted unrelated legacy topics")
		}
	})
}
