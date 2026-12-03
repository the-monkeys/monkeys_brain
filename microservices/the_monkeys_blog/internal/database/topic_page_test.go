package database

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/the-monkeys/the_monkeys/common/topicfeed"
)

func topicStorage(t *testing.T, handler func(*http.Request) (*http.Response, error)) *elasticsearchStorage {
	return scopeStorage(t, func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/_field_caps") {
			return scopeResponse(200, `{"fields":{"blog_id.keyword":{"keyword":{"aggregatable":true,"searchable":true}},"tags.keyword":{"keyword":{"aggregatable":true,"searchable":true}}}}`), nil
		}
		return handler(req)
	})
}

func TestTopicPageUsesBoundedSearchAfter(t *testing.T) {
	request := topicfeed.Request{Tags: []string{"C++"}}
	cursor, err := request.Continue([]json.RawMessage{json.RawMessage(`1730000000000`), json.RawMessage(`"post-before"`)})
	if err != nil {
		t.Fatal(err)
	}
	request.Cursor = cursor
	calls := 0
	es := topicStorage(t, func(req *http.Request) (*http.Response, error) {
		calls++
		var query map[string]any
		if err := json.NewDecoder(req.Body).Decode(&query); err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(query)
		if query["size"] != float64(25) || query["from"] != nil || query["search_after"] == nil || query["track_total_hits"] != false {
			t.Fatalf("unbounded query: %s", encoded)
		}
		if !strings.Contains(string(encoded), `tags.keyword`) || !strings.Contains(string(encoded), `is_scheduled`) || !strings.Contains(string(encoded), `audience`) {
			t.Fatalf("missing exact/public filters: %s", encoded)
		}
		return scopeResponse(200, `{"hits":{"hits":[{"_source":{"blog_id":"post1","tags":["C++"],"blog":{"blocks":[{"type":"header","data":{"level":1,"text":"Authored title"}}]}},"sort":[1730000000000,"post1"]}]}}`), nil
	})
	page, err := es.GetTopicPage(context.Background(), request, 24)
	if err != nil || len(page.Blogs) != 1 || page.Blogs[0]["title"] != "Authored title" || page.NextCursor != "" || calls != 1 {
		t.Fatalf("page=%+v err=%v calls=%d", page, err, calls)
	}
}

func TestTopicPagesDoNotSkipOrRepeatAtEqualPublicationTimes(t *testing.T) {
	calls := 0
	es := topicStorage(t, func(req *http.Request) (*http.Response, error) {
		calls++
		var query struct {
			Size  int               `json:"size"`
			After []json.RawMessage `json:"search_after"`
		}
		if json.NewDecoder(req.Body).Decode(&query) != nil || query.Size != 25 {
			t.Fatal("unbounded topic query")
		}
		start := 0
		if len(query.After) > 0 {
			var id string
			json.Unmarshal(query.After[1], &id)
			fmt.Sscanf(id, "post%03d", &start)
		}
		hits := []map[string]any{}
		for i := start + 1; i <= 50 && len(hits) < query.Size; i++ {
			id := fmt.Sprintf("post%03d", i)
			hits = append(hits, map[string]any{"_source": map[string]any{"blog_id": id, "tags": []string{"Go"}, "blog": map[string]any{"blocks": []any{map[string]any{"type": "header", "data": map[string]any{"text": id, "level": 1}}}}}, "sort": []any{1730000000000, id}})
		}
		body, _ := json.Marshal(map[string]any{"hits": map[string]any{"hits": hits}})
		return scopeResponse(200, string(body)), nil
	})
	r := topicfeed.Request{Tags: []string{"Go"}}
	ids := map[string]bool{}
	for page := 0; page < 3; page++ {
		result, err := es.GetTopicPage(context.Background(), r, 24)
		if err != nil {
			t.Fatal(err)
		}
		want := 24
		if page == 2 {
			want = 2
		}
		if len(result.Blogs) != want {
			t.Fatalf("page %d returned %d rows", page, len(result.Blogs))
		}
		for _, row := range result.Blogs {
			id := row["blog_id"].(string)
			if ids[id] {
				t.Fatal("article repeated")
			}
			ids[id] = true
		}
		r.Cursor = result.NextCursor
	}
	if len(ids) != 50 || calls != 3 || r.Cursor != "" {
		t.Fatalf("lost articles or unnecessary catalogue traversal: ids=%d calls=%d", len(ids), calls)
	}
}

func TestTopicPageRejectsPrivateAndSymbolDistinctCandidates(t *testing.T) {
	hits := []map[string]any{}
	for i, flags := range []map[string]any{{"tags": []string{"C#"}}, {"audience": "group_only"}, {"is_draft": true}, {"is_scheduled": true}, {"is_nsfw": true}, {"content_unavailable": true}, {}} {
		id := fmt.Sprintf("post%d", i)
		source := map[string]any{"blog_id": id, "tags": []string{"C++"}, "blog": map[string]any{"blocks": []any{map[string]any{"type": "header", "data": map[string]any{"text": "Original title", "level": 1}}}}}
		for key, value := range flags {
			source[key] = value
		}
		hits = append(hits, map[string]any{"_source": source, "sort": []any{1730000000000, id}})
	}
	body, _ := json.Marshal(map[string]any{"hits": map[string]any{"hits": hits}})
	es := topicStorage(t, func(*http.Request) (*http.Response, error) { return scopeResponse(200, string(body)), nil })
	page, err := es.GetTopicPage(context.Background(), topicfeed.Request{Tags: []string{"C++"}}, 24)
	if err != nil || len(page.Blogs) != 1 || page.Blogs[0]["blog_id"] != "post6" {
		t.Fatalf("protected content or colliding tag leaked: %+v %v", page, err)
	}
}

func TestTopicPageUsesOnlyVerifiedCurrentMeanings(t *testing.T) {
	t.Setenv(topicSemanticSigningEnv, semanticFixtureSigningKey)
	source := semanticFixtureSource()
	revision, ok := topicSemanticRevision(source)
	if !ok {
		t.Fatal("invalid semantic fixture")
	}
	projection := semanticProjection(revision)
	projection.Senses[0].TopicLabel = "go"
	projection = signedSemanticFixture(projection)
	for _, valid := range []bool{true, false} {
		source["topic_semantics"] = projection
		if !valid {
			source["is_archived"] = true
		}
		body, _ := json.Marshal(map[string]any{"hits": map[string]any{"hits": []any{map[string]any{"_source": source, "sort": []any{1, "post1"}}}}})
		es := topicStorage(t, func(*http.Request) (*http.Response, error) { return scopeResponse(200, string(body)), nil })
		page, err := es.GetTopicPage(context.Background(), topicfeed.Request{Tags: []string{"Go"}, Sense: "graph-theory"}, 24)
		want := 0
		if valid {
			want = 1
		}
		if err != nil || len(page.Blogs) != want {
			t.Fatalf("verified membership changed: rows=%d err=%v", len(page.Blogs), err)
		}
	}
}

func TestTopicPageSupportsCurrentKeywordRootMapping(t *testing.T) {
	calls := 0
	es := scopeStorage(t, func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/_field_caps") {
			return scopeResponse(200, `{"fields":{"blog_id":{"keyword":{"aggregatable":true,"searchable":true}},"tags":{"keyword":{"aggregatable":true,"searchable":true}}}}`), nil
		}
		calls++
		body, _ := io.ReadAll(req.Body)
		if strings.Contains(string(body), "blog_id.keyword") || strings.Contains(string(body), "tags.keyword") || !strings.Contains(string(body), `"blog_id":{"order":"asc"}`) {
			t.Fatalf("old mapping assumed: %s", body)
		}
		return scopeResponse(200, `{"hits":{"hits":[]}}`), nil
	})
	page, err := es.GetTopicPage(context.Background(), topicfeed.Request{Tags: []string{"Go"}}, 24)
	if err != nil || len(page.Blogs) != 0 || calls != 1 {
		t.Fatalf("v3 mapping failed: %+v %v", page, err)
	}
}

func TestTopicPageRecoversPunctuationAroundLegacyWordSeparators(t *testing.T) {
	es := topicStorage(t, func(req *http.Request) (*http.Response, error) {
		var query map[string]any
		if json.NewDecoder(req.Body).Decode(&query) != nil {
			t.Fatal("invalid search")
		}
		filters := query["query"].(map[string]any)["bool"].(map[string]any)["filter"].([]any)
		clauses := filters[0].(map[string]any)["bool"].(map[string]any)["should"].([]any)
		pattern := clauses[0].(map[string]any)["regexp"].(map[string]any)["tags.keyword"].(map[string]any)["value"].(string)
		if !regexp.MustCompile("^" + pattern + "$").MatchString("rock & roll") {
			t.Fatalf("legacy tag cannot reach source validation: %s", pattern)
		}
		return scopeResponse(200, `{"hits":{"hits":[{"_source":{"blog_id":"post1","tags":["Rock & Roll"],"blog":{"blocks":[{"type":"header","data":{"text":"Authored title","level":1}}]}},"sort":[1,"post1"]}]}}`), nil
	})
	page, err := es.GetTopicPage(context.Background(), topicfeed.Request{Tags: []string{"rock roll"}, Slug: "rock-roll"}, 24)
	if err != nil || len(page.Blogs) != 1 || page.Topic != "Rock & Roll" {
		t.Fatalf("legacy topic lost: %+v %v", page, err)
	}
}

func TestTopicPageKeepsAllLargeCategoryMembersWithinClauseBounds(t *testing.T) {
	tags := make([]string, 1145)
	for i := range tags {
		tags[i] = fmt.Sprintf("Topic %d", i)
	}
	es := topicStorage(t, func(req *http.Request) (*http.Response, error) {
		var query map[string]any
		if json.NewDecoder(req.Body).Decode(&query) != nil {
			t.Fatal("invalid search")
		}
		filters := query["query"].(map[string]any)["bool"].(map[string]any)["filter"].([]any)
		clauses := filters[0].(map[string]any)["bool"].(map[string]any)["should"].([]any)
		if len(clauses) != 72 || query["size"] != float64(25) {
			t.Fatal("large category exceeded query bounds")
		}
		last := clauses[len(clauses)-1].(map[string]any)["regexp"].(map[string]any)["tags.keyword"].(map[string]any)["value"].(string)
		if !regexp.MustCompile("^" + last + "$").MatchString("topic 1144") {
			t.Fatal("category tail was truncated")
		}
		return scopeResponse(200, `{"hits":{"hits":[]}}`), nil
	})
	if _, err := es.GetTopicPage(context.Background(), topicfeed.Request{Tags: tags}, 24); err != nil {
		t.Fatal(err)
	}
}
