package orbiter

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("ORBITER_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set ORBITER_TEST_DATABASE_URL to a disposable database")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	schema := "test_" + uuid.NewString()[:8]
	t.Cleanup(func() { db.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE"); db.Close() })
	data, e := os.ReadFile("../../../../schema/000027_orbiter.up.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("CREATE SCHEMA " + schema + "; SET search_path TO " + schema + "; CREATE TABLE blog(blog_id VARCHAR(255) PRIMARY KEY);" + string(data)); e != nil {
		t.Fatal(e)
	}
	return db
}

func TestSyncProtectsPrivateRevisions(t *testing.T) {
	db := testDB(t)
	var phase atomic.Int32
	id := uuid.NewString()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "ApiKey demo" {
			w.WriteHeader(401)
			return
		}
		cursor := r.URL.Query().Get("cursor")
		p := phase.Load()
		switch r.URL.Path {
		case "/v1/articles":
			if r.URL.Query().Get("visible_only") != "true" {
				t.Error("unfiltered list")
			}
			fmt.Fprintf(w, `{"items":[{"id":%q,"revision":1,"title":"Private draft","source_url":"https://example.com/story","text":"never imported"}]}`, id)
		case "/v1/changes":
			if p == 1 {
				w.WriteHeader(503)
				return
			}
			fmt.Fprint(w, `{"items":[],"next_cursor":"data"}`)
		case "/v1/article-visibility":
			if p >= 2 && cursor == "v1" {
				fmt.Fprintf(w, `{"items":[{"article_id":%q,"revision":1,"type":"article.invalidated"}],"next_cursor":"v2"}`, id)
				return
			}
			if p == 3 && cursor == "v2" {
				fmt.Fprintf(w, `{"items":[{"article_id":%q,"revision":1,"type":"article.restored"}],"next_cursor":"v3"}`, id)
				return
			}
			if cursor == "" {
				cursor = "v1"
			}
			fmt.Fprintf(w, `{"items":[],"next_cursor":%q}`, cursor)
		case "/v1/articles/" + id:
			if r.URL.Query().Get("visible_only") != "true" {
				t.Error("unfiltered detail")
			}
			fmt.Fprintf(w, `{"id":%q,"revision":1,"title":"Private draft","source_url":"https://example.com/story"}`, id)
		default:
			t.Error("unexpected path")
			w.WriteHeader(400)
		}
	}))
	defer api.Close()
	client, _ := newClient(api.URL, "demo")
	run := func(wantErr bool, available, linked bool) {
		t.Helper()
		_, e := client.sync(context.Background(), db, "local")
		if (e != nil) != wantErr {
			t.Fatalf("sync: %v", e)
		}
		var active, approved bool
		e = db.QueryRow("SELECT available,blog_id IS NOT NULL FROM orbiter_source WHERE article_id=$1", id).Scan(&active, &approved)
		if e != nil || active != available || approved != linked {
			t.Fatalf("state %v %v: %v", active, approved, e)
		}
	}
	run(false, true, false)
	if _, err := db.Exec("INSERT INTO blog VALUES ('published'); UPDATE orbiter_source SET blog_id='published'"); err != nil {
		t.Fatal(err)
	}
	phase.Store(1)
	run(true, true, true)
	phase.Store(2)
	run(false, false, false)
	phase.Store(3)
	run(false, true, false)
	run(false, true, false)
}

// Optional coordinated smoke test. Only the local harness sets the handoff directory.
func TestLocalOrbiter(t *testing.T) {
	dir := os.Getenv("ORBITER_TEST_HANDOFF")
	if dir == "" {
		t.Skip("local handoff only")
	}
	db := testDB(t)
	data, err := os.ReadFile(dir + "/connection.json")
	if err != nil {
		t.Fatal(err)
	}
	var conn struct {
		URL string
		Key string `json:"api_key"`
	}
	if json.Unmarshal(data, &conn) != nil {
		t.Fatal("invalid connection file")
	}
	c, err := newClient(conn.URL, conn.Key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	for i, phase := range []string{"imported", "invalidated", "restored"} {
		for {
			_, err = c.sync(ctx, db, "local")
			if err != nil {
				t.Fatal(err)
			}
			var total, visible, published int
			if err := db.QueryRow("SELECT count(*), count(*) FILTER(WHERE available), count(blog_id) FROM orbiter_source").Scan(&total, &visible, &published); err != nil {
				t.Fatal(err)
			}
			if total > 1 || published != 0 {
				t.Fatal("unexpected visibility or publication")
			}
			if total == 1 && visible == 1-i%2 {
				break
			}
			time.Sleep(time.Second)
		}
		if e := os.WriteFile(dir+"/phase.txt", []byte(phase), 0600); e != nil {
			t.Fatal(e)
		}
		t.Log(phase)
	}
}
