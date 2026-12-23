package blog

import (
	"database/sql"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestOrbiterEditorRejectsNonOwnerBeforeAccess(t *testing.T) {
	for _, tc := range []struct{ viewer, editor string }{{"", ""}, {"user", "editor"}, {"editor", ""}} {
		for _, method := range []string{"GET", "PUT"} {
			w := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(w)
			ctx.Request = httptest.NewRequest(method, "/api/v2/orbiter/inbox", nil)
			ctx.Set("accountId", tc.viewer)
			desk := orbiterDesk{editor: tc.editor, tenant: "test"}
			desk.handle(ctx)
			ctx.Writer.WriteHeaderNow()
			if w.Code != http.StatusForbidden || w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("unexpected private response %d", w.Code)
			}
		}
	}
}

func TestOrbiterSelections(t *testing.T) {
	dsn := os.Getenv("ORBITER_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	schema := "desk_" + uuid.NewString()[:8]
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	migration, err := os.ReadFile("../../../../schema/000027_orbiter.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	must("CREATE SCHEMA " + schema + "; SET search_path=" + schema)
	defer db.Exec("DROP SCHEMA " + schema + " CASCADE")
	must(`CREATE TABLE user_account(id int,account_id text);
 CREATE TABLE groups(id int,visibility text);
 CREATE TABLE blog(blog_id varchar(255) PRIMARY KEY,user_id int,group_id int,status text,audience text);
 INSERT INTO user_account VALUES (1,'editor'),(2,'user');
 INSERT INTO groups VALUES(1,'private');
 INSERT INTO blog VALUES ('mine',1,NULL,'Published','public'),('other',2,NULL,'Published','public'),('secret',1,1,'Published','public'),('draft',1,NULL,'Draft','public');
 ` + string(migration) + `INSERT INTO orbiter_sync(tenant,checked_at,reconciled_at) VALUES ('local',now(),now())`)
	id := uuid.NewString()
	must("INSERT INTO orbiter_source(tenant,article_id,revision,title,source_url,scan_number,summary_only) VALUES('local',$1,2,'Private reference','https://example.com',1,false)", id)
	desk := orbiterDesk{db, "local", "editor"}
	call := func(method, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest(method, "/api/v2/orbiter/inbox", strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		ctx.Params = gin.Params{{Key: "id", Value: id}}
		ctx.Set("accountId", "editor")
		desk.handle(ctx)
		ctx.Writer.WriteHeaderNow()
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d", method, body, w.Code, want)
		}
		return w.Body.String()
	}
	if !strings.Contains(call("GET", "", 200), "Private reference") {
		t.Fatal("missing source")
	}
	put := func(blog string, want int) {
		t.Helper()
		call("PUT", fmt.Sprintf(`{"revision":2,"blog_id":%q}`, blog), want)
	}
	for _, v := range []string{"other", "secret", "draft", "unknown"} {
		put(v, 409)
	}
	call("PUT", `{"revision":1,"blog_id":"mine"}`, 409)
	call("PUT", `{"revision":2}`, 400)
	put("mine", 204)
	if !strings.Contains(call("GET", "", 200), `"blog_id":"mine"`) {
		t.Fatal("not linked")
	}
	put("", 204)
	must("UPDATE orbiter_source SET summary_only=true")
	put("mine", 409)
	must("UPDATE orbiter_source SET summary_only=false;UPDATE orbiter_sync SET checked_at=now()-interval '6 minutes'")
	put("mine", 409)
	if strings.Contains(call("GET", "", 200), "Private reference") {
		t.Fatal("stale source")
	}
	// A temporarily unavailable database must never leak an earlier result.
	must("ALTER TABLE orbiter_source RENAME TO offline_source")
	if body := call("GET", "", 503); body != "" {
		t.Fatal("database failure exposed a response body")
	}
	must("ALTER TABLE offline_source RENAME TO orbiter_source; UPDATE orbiter_sync SET checked_at=now()")
	if !strings.Contains(call("GET", "", 200), "Private reference") {
		t.Fatal("inbox did not recover")
	}
}
