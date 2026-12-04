package database

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestPublicCatalogMetadataQueriesOnlyBoundedApprovedIDs(t *testing.T) {
	calls := 0
	es := topicStorage(t, func(req *http.Request) (*http.Response, error) {
		calls++
		var query map[string]any
		if json.NewDecoder(req.Body).Decode(&query) != nil {
			t.Fatal("invalid query")
		}
		raw, _ := json.Marshal(query)
		if query["size"] != float64(2) || query["from"] != nil || query["track_total_hits"] != false || !strings.Contains(string(raw), `"terms":{"blog_id.keyword":["one","two"]}`) || !strings.Contains(string(raw), "is_scheduled") || !strings.Contains(string(raw), "audience") {
			t.Fatal("unbounded or private query", string(raw))
		}
		return scopeResponse(200, `{"hits":{"hits":[{"_source":{"blog_id":"one","audience":"public","published_time":"2020-01-01T00:00:00Z","canonical_slug":"original-one","blog":{"blocks":[{"type":"header","data":{"level":1,"text":"Headline"}}]}}}]}}`), nil
	})
	rows, err := es.GetPublicCatalogMetadata(context.Background(), []string{"one", "two"})
	if err != nil || calls != 1 || len(rows) != 1 || rows[0]["title"] != "Headline" || rows[0]["canonical_slug"] != "original-one" {
		t.Fatal(rows, err, calls)
	}
	if rows[0]["blog"] != nil {
		t.Fatal("full body escaped metadata projection")
	}
}

func TestPublicCatalogMetadataRejectsPartialAndForeignResults(t *testing.T) {
	for _, raw := range []string{`{"timed_out":true,"hits":{"hits":[]}}`, `{"_shards":{"failed":1},"hits":{"hits":[]}}`, `{}`, `{"hits":{"hits":[{"_source":{"blog_id":"foreign"}}]}}`, `{"hits":{"hits":[{"_source":{"blog_id":"one"}},{"_source":{"blog_id":"one"}}]}}`} {
		es := topicStorage(t, func(*http.Request) (*http.Response, error) { return scopeResponse(200, raw), nil })
		if _, err := es.GetPublicCatalogMetadata(context.Background(), []string{"one"}); err == nil {
			t.Fatal("accepted partial/foreign result", raw)
		}
	}
}

func TestPublicCatalogMetadataRejectsOverLimitBeforeNetwork(t *testing.T) {
	es := topicStorage(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("over-limit query reached network")
		return nil, nil
	})
	ids := make([]string, 501)
	for i := range ids {
		ids[i] = "one"
	}
	if _, err := es.GetPublicCatalogMetadata(context.Background(), ids); err == nil {
		t.Fatal("accepted unbounded IDs")
	}
}

func TestPublicCatalogMetadataDropsSourceRestrictionsAfterSQLSelection(t *testing.T) {
	raw := `{"hits":{"hits":[{"_source":{"blog_id":"scheduled","is_scheduled":true}},{"_source":{"blog_id":"private","audience":"group_only"}},{"_source":{"blog_id":"future","published_time":"2099-01-01T00:00:00Z"}},{"_source":{"blog_id":"malformed","is_archived":"false"}}]}}`
	es := topicStorage(t, func(*http.Request) (*http.Response, error) { return scopeResponse(200, raw), nil })
	rows, err := es.GetPublicCatalogMetadata(context.Background(), []string{"scheduled", "private", "future", "malformed"})
	if err != nil || rows == nil || len(rows) != 0 {
		t.Fatal("source restriction escaped SQL candidate stage", rows, err)
	}
}
