package blog

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestOrbiterPublicRoutes(t *testing.T) {
	started := make(chan struct{})
	var reads atomic.Int32
	reader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reads.Add(1) == 1 {
			close(started)
		}
		if r.URL.Path != "/v1/headlines" {
			t.Errorf("unexpected reader path %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"headlines":[{
			"headline":"New report","source_name":"News","source_url":"https://example.org/report",
			"source_published_at":"2025-01-01T00:00:00Z","category":"World","source_author":null,
			"paragraphs":[],"is_substantive":false,"review_status":"headline_only","reviewed_at":null,
			"image_url":null,"image_credit":null,"first_seen_at":null
		}]}`)
	}))
	defer reader.Close()
	t.Setenv("ORBITER_HEADLINES_URL", reader.URL+"/v1/headlines")
	t.Setenv("ORBITER_SEO_START_AT", "2024-12-31T00:00:00Z")
	router := gin.New()
	registerOrbiterFeed(router, func(c *gin.Context) { c.Next() })
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("configured feed did not start its initial read")
	}
	if len(router.Routes()) != 2 {
		t.Fatal("expected only the public list and story routes")
	}
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v2/orbiter/"+path, nil))
		return w
	}
	w := get("headlines")
	var page struct{ Headlines []headline }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Headlines) != 1 {
		t.Fatalf("missing public feed: %d %s", w.Code, w.Body)
	}
	row := page.Headlines[0]
	if row.Indexable || row.Status != "headline_only" || row.Intro != "" {
		t.Fatal("headline-only item promoted to a brief")
	}
	if story := get("stories/" + row.ID); story.Code != 200 || !strings.Contains(story.Body.String(), "New report") {
		t.Fatal("public story unavailable")
	}
	if got := get("inbox").Code; got != 404 {
		t.Fatalf("removed inbox route returned %d", got)
	}
	if reads.Load() != 1 {
		t.Fatal("startup, list and detail did not share one read")
	}
}

func TestHeadlineFiltersDoNotWaitForRefresh(t *testing.T) {
	for _, idle := range []time.Duration{10 * time.Second, 2 * time.Minute} {
		t.Run(idle.String(), func(t *testing.T) {
			testHeadlineRefresh(t, idle)
		})
	}
}

func testHeadlineRefresh(t *testing.T, idle time.Duration) {
	var calls atomic.Int32
	refresh := make(chan struct{})
	release := make(chan struct{})
	reader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(refresh)
		}
		<-release
		w.WriteHeader(http.StatusForbidden)
	}))
	defer reader.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	// Recheck after both a missed browser poll and an idle tab.
	last := time.Now().Add(-idle)
	f := &headlineFeed{endpoint: reader.URL, next: last.Add(refreshInterval), verified: last,
		items: []headline{{Title: "Recent", Publisher: "Daily", Published: time.Now()}}}
	router := gin.New()
	router.GET("/news", f.serve)
	filter := func() string {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/news?limit=12&publisher=Daily", nil))
		return w.Body.String()
	}
	results := make(chan string, 2)
	go func() { results <- filter() }()
	select {
	case <-refresh:
	case <-time.After(time.Second):
		t.Fatal("reader did not refresh")
	}
	go func() { results <- filter() }()
	for range 2 {
		select {
		case body := <-results:
			if !strings.Contains(body, "Recent") {
				t.Fatal("missing last public snapshot")
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("publisher filter waited for a full reader refresh")
		}
	}
	unblock()
	for deadline := time.Now().Add(time.Second); strings.Contains(filter(), "Recent"); {
		if time.Now().After(deadline) {
			t.Fatal("lost access did not purge the snapshot")
		}
		time.Sleep(time.Millisecond)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected a single shared refresh, got %d", calls.Load())
	}
}

func TestHeadlineUpdatesBeyondFirstHundred(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	batch := make([]headline, 0, 501)
	for i := 0; i < 501; i++ {
		batch = append(batch, headline{Title: fmt.Sprintf("Report %03d", i), Publisher: "Daily News", URL: fmt.Sprintf("https://example.org/%d", i), Published: now.Add(-time.Duration(i) * time.Minute)})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(gin.H{"headlines": batch})
	}))
	defer server.Close()
	feed := &headlineFeed{endpoint: server.URL}
	read := func(query, tag string, count, total int) string {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/orbiter/headlines"+query, nil)
		c.Request.Header.Set("If-None-Match", tag)
		feed.serve(c)
		c.Writer.WriteHeaderNow()
		if count == -1 {
			if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
				t.Fatal("unchanged feed was downloaded again")
			}
			return ""
		}
		var got struct {
			Headlines []headline
			Total     int
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Headlines) != count || got.Total != total {
			t.Fatalf("status %d, rows %d, total %d", w.Code, len(got.Headlines), got.Total)
		}
		return w.Header().Get("ETag")
	}
	tag := read("?limit=6", "", 6, 501)
	read("?limit=6", tag, -1, 0)
	read("?limit=501", "", 501, 501)
	read("?q=REPORT+500&limit=6", "", 1, 1)
	read("?q=daily&limit=30", "", 30, 501)
	read("?publisher=Daily+News&limit=12", "", 12, 501)
	read("?publisher=Daily", "", 0, 0)
	batch[0].Title = "Updated"
	feed.next = time.Time{}
	updated := read("?limit=6", tag, 6, 501)
	if updated == tag {
		t.Fatal("same URL revision did not refresh")
	}
	batch = batch[1:]
	feed.next = time.Time{}
	read("?limit=6", updated, 6, 500)
	read("?q=updated", "", 0, 0)
}

func TestHeadlineArchiveScan(t *testing.T) {
	var calls atomic.Int32
	reader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// The full local archive can take longer than the old 2.5-second deadline.
		select {
		case <-r.Context().Done():
			return
		case <-time.After(2600 * time.Millisecond):
			fmt.Fprint(w, `{"headlines":[]}`)
		}
	}))
	defer reader.Close()
	f := &headlineFeed{endpoint: reader.URL}
	router := gin.New()
	router.GET("/news", f.serve)
	for range 2 {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/news", nil))
		if w.Code != http.StatusOK || calls.Load() != 1 {
			t.Fatal(w.Code, calls.Load())
		}
	}
}

func TestHeadlineColdOutageIsNotAWithdrawal(t *testing.T) {
	reader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer reader.Close()
	feed := &headlineFeed{endpoint: reader.URL}
	router := gin.New()
	router.GET("/news", feed.serve)
	router.GET("/news/:id", feed.story)
	for _, path := range []string{"/news", "/news/123"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("temporary reader failure for %s returned %d", path, w.Code)
		}
	}
}

func TestPublicStoryReader(t *testing.T) {
	// An active story stays available regardless of publication age.
	now := time.Now().UTC().Add(-90 * 24 * time.Hour)
	story := headline{Title: "Offshore wind", Publisher: "News", URL: "https://example.org/one", Published: now, Category: "Energy", Substantive: true, Status: "editorial_brief", Reviewed: &now, Paragraphs: []string{"Opening.", "Second paragraph."}}
	second := story
	second.URL = "https://example.org/two"
	second.Status = "headline_only"
	second.Paragraphs = []string{"must never leak"}
	batch := []headline{story, second}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(gin.H{"headlines": batch})
	}))
	defer srv.Close()
	f := &headlineFeed{endpoint: srv.URL}
	r := gin.New()
	r.GET("/headlines", f.serve)
	r.GET("/stories/:id", f.story)
	get := func(path string, code int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != code || strings.Contains(w.Body.String(), "must never leak") {
			t.Fatalf("%s %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	body := get("/headlines", 200)
	if strings.Contains(body, "Second paragraph") || !strings.Contains(body, "Opening.") {
		t.Fatal(body)
	}
	id := f.items[0].ID
	if len(id) != 24 || id == f.items[1].ID {
		t.Fatal("ambiguous story keys")
	}
	detail := get("/stories/"+id, 200)
	if !strings.Contains(detail, "Second paragraph.") || !strings.Contains(detail, f.items[1].ID) {
		t.Fatal("missing story or related coverage")
	}
	if index := get("/headlines?index=1", 200); strings.Contains(index, "example.org/two") || !strings.Contains(index, id) {
		t.Fatal(index)
	}
	get("/stories/"+f.items[1].ID, 200)
	batch = []headline{second, story}
	f.next = time.Time{}
	if page := get("/headlines?limit=1", 200); !strings.Contains(page, `"has_briefs":true`) || strings.Contains(page, id) {
		t.Fatal("brief below the visible window was not counted correctly")
	}
	batch = []headline{story, second}
	batch[0].Title = "Updated"
	f.next = time.Time{}
	if !strings.Contains(get("/stories/"+id, 200), "Updated") {
		t.Fatal("unstable key")
	}
	batch = batch[1:]
	f.next = time.Time{}
	get("/stories/"+id, 404)
	if page := get("/headlines", 200); !strings.Contains(page, `"has_briefs":false`) {
		t.Fatal("withdrawn brief still advertised")
	}
}

func TestHeadlineLaunchBoundary(t *testing.T) {
	const cutoff = "2020-12-24T00:00:00+05:30"
	before := "2020-12-23T18:29:59Z"
	stamp := "2020-12-24T03:00:00Z"
	makeRow := func(name, published, first string) gin.H {
		row := gin.H{"headline": name, "source_url": "https://example.org/" + name, "source_name": "Daily",
			"source_published_at": published, "reviewed_at": stamp, "review_status": "editorial_brief",
			"paragraphs": []string{"First", "Second"}, "is_substantive": true, "seo_eligible": true}
		if first != "" {
			row["first_seen_at"] = first
		}
		return row
	}
	rows := []gin.H{makeRow("launch", cutoff, cutoff), makeRow("imported", before, stamp), makeRow("recapture", stamp, before), makeRow("unknown", stamp, "")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(gin.H{"headlines": rows}) }))
	defer srv.Close()
	for _, s := range []string{cutoff, "", "invalid"} {
		t.Setenv("ORBITER_SEO_START_AT", s)
		f := &headlineFeed{endpoint: srv.URL}
		router := gin.New()
		router.GET("/news", f.serve)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/news?index=1", nil))
		var got struct {
			Headlines []struct {
				SEO bool `json:"seo_eligible"`
			}
		}
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Headlines) != 4 {
			t.Fatal("archive missing", w.Body.String())
		}
		for i, h := range got.Headlines {
			if h.SEO != (s == cutoff && i == 0) {
				t.Fatalf("cutoff %q row %d indexable %v", s, i, h.SEO)
			}
		}
	}
}

func TestAutomaticBrief(t *testing.T) {
	now := time.Now().UTC().Add(-time.Hour)
	entry := headline{
		Publisher: "News", Title: "New article", URL: "https://example.org/brief", Published: now,
		Status: "automated_brief", Reviewed: &now, Substantive: true, Paragraphs: []string{"Verified opening.", "Independent context."},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(gin.H{"headlines": []headline{entry}})
	}))
	defer srv.Close()
	feed := &headlineFeed{endpoint: srv.URL}
	r := gin.New()
	r.GET("/stories", feed.serve)
	r.GET("/stories/:id", feed.story)
	get := func(path string) string {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Body.String()
	}
	body := get("/stories?index=1")
	if !strings.Contains(body, "automated_brief") || !strings.Contains(body, "generated_at") || strings.Contains(body, "reviewed_at") || strings.Contains(body, "Independent context.") {
		t.Fatal(body)
	}
	path := "/stories/" + feed.items[0].ID
	if !strings.Contains(get(path), "Independent context.") {
		t.Fatal("missing brief")
	}
	entry.Paragraphs[1] = "  "
	feed.next = time.Time{}
	if body := get(path); strings.Contains(body, "Verified opening.") || !strings.Contains(body, "headline_only") {
		t.Fatal(body)
	}
}

func TestClearedHeadlines(t *testing.T) {
	valid := fmt.Sprintf(`{"headline":"Public story","source_name":"Example","source_url":"https://example.org/news","source_published_at":%q,"body":"private text"}`, time.Now().UTC().Add(-time.Hour).Format(time.RFC3339))
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
			t.Error("forwarded visitor data")
		}
		switch calls {
		case 1:
			fmt.Fprintf(w, `{"headlines":[%s,%s,%s,%s]}`, valid, valid, strings.Replace(valid, "https://example.org/news", "javascript:alert(1)", 1), strings.Replace(valid, "https://example.org/news", "https://secret@example.org/path", 1))
		case 2:
			w.WriteHeader(503)
		case 3:
			fmt.Fprint(w, `{"headlines":[]}`)
		default:
			w.WriteHeader(403)
		}
	}))
	defer server.Close()
	feed := &headlineFeed{endpoint: server.URL}
	read := func() string {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v2/orbiter/headlines?private=1", nil)
		c.Request.Header.Set("Cookie", "session=example")
		c.Request.Header.Set("Authorization", "example")
		feed.serve(c)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	initial := read()
	if strings.Count(initial, "Public story") != 1 || strings.Contains(initial, "private") || read() != initial || calls != 1 {
		t.Fatal(initial, calls)
	}
	feed.next = time.Time{}
	if read() != initial || calls != 2 {
		t.Fatal("outage lost headlines")
	}
	feed.next = time.Time{}
	if read() != `{"headlines":[]}` {
		t.Fatal("withdrawal retained")
	}
	feed.next = time.Time{}
	feed.items = []headline{{Title: "withdrawn", Published: time.Now()}}
	if read() != `{"headlines":[]}` {
		t.Fatal("forbidden feed exposed")
	}
}

func TestStaleHeadlinePermissions(t *testing.T) {
	feed := &headlineFeed{endpoint: "http://unused", next: time.Now().Add(time.Second),
		verified: time.Now().Add(-8 * 24 * time.Hour), items: []headline{{Title: "unverified", Published: time.Now()}}}
	router := gin.New()
	router.GET("/news", feed.serve)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/news", nil))
	if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "unverified") {
		t.Fatal("continued to serve a snapshot without recent access verification")
	}
}
