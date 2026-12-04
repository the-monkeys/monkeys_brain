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

func TestDirectorySearchUsesGlobalLiteralCandidateQuery(t *testing.T) {
	es := topicStorage(t, func(req *http.Request) (*http.Response, error) {
		var query map[string]any
		if err := json.NewDecoder(req.Body).Decode(&query); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(query)
		if query["size"] != float64(25) || query["from"] != nil || !strings.Contains(string(body), `"wildcard"`) || !strings.Contains(string(body), `tags.keyword`) {
			t.Fatalf("search is not bounded/global: %s", body)
		}
		return scopeResponse(200, `{"hits":{"hits":[{"_source":{"blog_id":"legacy","tags":["Cyber Security"],"blog":{"blocks":[{"type":"header","data":{"level":1,"text":"Original"}}]}},"sort":[1,"legacy"]},{"_source":{"blog_id":"wrong","tags":["Fashion"],"blog":{"blocks":[{"type":"header","data":{"level":1,"text":"Other"}}]}},"sort":[1,"wrong"]}]}}`), nil
	})
	page, err := es.GetTopicPage(context.Background(), topicfeed.Request{Catalog: true, Search: "cyber"}, 24)
	if err != nil || len(page.Blogs) != 1 || page.Blogs[0]["blog_id"] != "legacy" {
		t.Fatalf("directory search lost membership: %+v %v", page, err)
	}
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
		return scopeResponse(200, `{"hits":{"hits":[{"_source":{"blog_id":"post1","tags":["Rock & Roll"],"blog":{"blocks":[{"type":"header","data":{"text":"Authored title","level":1}}]}},"sort":[1,"post1"]},{"_source":{"blog_id":"post2","tags":["Radio"],"blog":{"blocks":[{"type":"header","data":{"text":"Unrelated title","level":1}}]}},"sort":[1,"post2"]}]}}`), nil
	})
	page, err := es.GetTopicPage(context.Background(), topicfeed.Request{Tags: []string{"rock roll"}, Slug: "rock-roll"}, 24)
	if err != nil || len(page.Blogs) != 1 || page.Topic != "" {
		t.Fatalf("legacy topic lost: %+v %v", page, err)
	}
}

func TestTopicPageInitialLegacyCandidatesDoNotChooseLabel(t *testing.T) {
	body := `{"hits":{"hits":[{"_source":{"blog_id":"post1","tags":["C++"],"blog":{"blocks":[{"type":"header","data":{"text":"First","level":1}}]}},"sort":[1,"post1"]},{"_source":{"blog_id":"post2","tags":["C#"],"blog":{"blocks":[{"type":"header","data":{"text":"Second","level":1}}]}},"sort":[1,"post2"]}]}}`
	es := topicStorage(t, func(*http.Request) (*http.Response, error) { return scopeResponse(200, body), nil })
	request := topicfeed.Request{Tags: []string{"c"}, Slug: "c"}
	page, err := es.GetTopicPage(context.Background(), request, 24)
	if err != nil || len(page.Blogs) != 2 || page.Topic != "" {
		t.Fatalf("first candidate chose identity before visibility filtering: %+v %v", page, err)
	}
	request.Cursor, _ = request.Continue([]json.RawMessage{json.RawMessage(`2`), json.RawMessage(`"previous"`)}, "C#")
	page, err = es.GetTopicPage(context.Background(), request, 24)
	if err != nil || len(page.Blogs) != 1 || page.Blogs[0]["blog_id"] != "post2" || page.Topic != "C#" {
		t.Fatalf("approved legacy identity was lost: %+v %v", page, err)
	}
}

func TestTopicCatalogIncludesUntaggedPublicCandidates(t *testing.T) {
	es := topicStorage(t, func(req *http.Request) (*http.Response, error) {
		var query map[string]any
		if json.NewDecoder(req.Body).Decode(&query) != nil {
			t.Fatal("invalid search")
		}
		filters := query["query"].(map[string]any)["bool"].(map[string]any)["filter"].([]any)
		if len(filters) != 0 {
			t.Fatal("catalog was limited to tagged candidates")
		}
		return scopeResponse(200, `{"hits":{"hits":[{"_source":{"blog_id":"post1","blog":{"blocks":[{"type":"header","data":{"text":"Untagged title","level":1}}]}},"sort":[1,"post1"]},{"_source":{"blog_id":"post2","audience":"group_only","blog":{"blocks":[{"type":"header","data":{"text":"Private","level":1}}]}},"sort":[1,"post2"]}]}}`), nil
	})
	request := topicfeed.Request{}
	_ = json.Unmarshal([]byte(`{"catalog":true}`), &request)
	page, err := es.GetTopicPage(context.Background(), request, 24)
	if err != nil || len(page.Blogs) != 1 || page.Blogs[0]["blog_id"] != "post1" {
		t.Fatalf("catalog public boundary changed: %+v %v", page, err)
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
		if filters[0].(map[string]any)["exists"] == nil || query["size"] != float64(25) {
			t.Fatal("broad category still builds expensive automata")
		}
		return scopeResponse(200, `{"hits":{"hits":[{"_source":{"blog_id":"tail","tags":["Topic 1144"],"blog":{"blocks":[{"type":"header","data":{"text":"Tail article","level":1}}]}},"sort":[1,"tail"]},{"_source":{"blog_id":"unrelated","tags":["Other topic"],"blog":{"blocks":[{"type":"header","data":{"text":"Other article","level":1}}]}},"sort":[1,"unrelated"]}]}}`), nil
	})
	if page, err := es.GetTopicPage(context.Background(), topicfeed.Request{Tags: tags}, 24); err != nil || len(page.Blogs) != 1 || page.Blogs[0]["blog_id"] != "tail" {
		t.Fatalf("large category membership changed: %+v %v", page, err)
	}
}

func TestTopicPageCandidatePatternAcceptsUnicodeWhitespace(t *testing.T) {
	pattern := regexp.MustCompile("^(?:" + topicTagPattern(" Work life balance ") + ")$")
	for _, candidate := range []string{"\twork\tlife\tbalance\t", "\u00a0work\u00a0life\u00a0balance\u00a0", "work-\u2003life balance"} {
		if !pattern.MatchString(candidate) {
			t.Fatalf("normalized tag candidate excluded: %q", candidate)
		}
	}
	if pattern.MatchString("work life balances") {
		t.Fatal("unrelated identity became exact candidate")
	}
}

func TestTopicPageBoundsLongCategoryAndLegacyRegexps(t *testing.T) {
	for _, request := range []topicfeed.Request{
		{Tags: []string{strings.Repeat("long ", 50), strings.Repeat("界", 256), "C++", "C#"}},
		{Tags: []string{strings.Repeat("a", 256)}, Slug: strings.Repeat("a", 256)},
	} {
		es := topicStorage(t, func(req *http.Request) (*http.Response, error) {
			var query map[string]any
			if json.NewDecoder(req.Body).Decode(&query) != nil {
				t.Fatal("invalid search")
			}
			filters := query["query"].(map[string]any)["bool"].(map[string]any)["filter"].([]any)
			clauses := filters[0].(map[string]any)["bool"].(map[string]any)["should"].([]any)
			patterns := []*regexp.Regexp{}
			for _, clause := range clauses {
				pattern := clause.(map[string]any)["regexp"].(map[string]any)["tags.keyword"].(map[string]any)["value"].(string)
				if len(pattern) > 1000 {
					t.Fatalf("regexp exceeds Elasticsearch default limit: %d", len(pattern))
				}
				patterns = append(patterns, regexp.MustCompile("^(?:"+pattern+")$"))
			}
			for _, tag := range request.Tags {
				matched := false
				for _, pattern := range patterns {
					matched = matched || pattern.MatchString(strings.ToLower(tag))
				}
				if !matched {
					t.Fatal("bounded query lost category member")
				}
			}
			return scopeResponse(200, `{"hits":{"hits":[]}}`), nil
		})
		if _, err := es.GetTopicPage(context.Background(), request, 24); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLegacyCandidatesDoNotBuildPerLetterAutomata(t *testing.T) {
	pattern := legacyTopicPattern("new-developments-in-artificial-intelligence-research")
	candidate := regexp.MustCompile("^(?:" + pattern + ")$")
	if !candidate.MatchString("news") {
		t.Fatal("legacy candidate lookup did not use a coarse bounded bucket")
	}
	for _, label := range []string{"new developments in artificial intelligence research", "  new developments in artificial intelligence research", "n.e.w developments in artificial intelligence research"} {
		if !candidate.MatchString(label) {
			t.Fatalf("valid legacy spelling excluded: %s", label)
		}
	}
}

func TestTopicPageRejectsEquivalentUnadvancedSort(t *testing.T) {
	request := topicfeed.Request{Tags: []string{"Go"}}
	request.Cursor, _ = request.Continue([]json.RawMessage{json.RawMessage(`1.0`), json.RawMessage(`"post1"`)})
	es := topicStorage(t, func(*http.Request) (*http.Response, error) {
		return scopeResponse(200, `{"hits":{"hits":[{"_source":{"blog_id":"post1","tags":["Go"]},"sort":[1,"post1"]}]}}`), nil
	})
	if _, err := es.GetTopicPage(context.Background(), request, 24); err == nil || !strings.Contains(err.Error(), "did not advance") {
		t.Fatalf("equivalent sort did not stop traversal: %v", err)
	}
}

func TestTopicPageRetainsMalformedSortRejection(t *testing.T) {
	for _, sort := range []string{`[]`, `[1]`, `[1,""]`, `[true,"post1"]`, `[{},"post1"]`, `[[],"post1"]`, `[1,3]`, `[1,"different"]`, `[1e999,"post1"]`} {
		es := topicStorage(t, func(*http.Request) (*http.Response, error) {
			return scopeResponse(200, `{"hits":{"hits":[{"_source":{"blog_id":"post1","tags":["Go"],"blog":{"blocks":[{"type":"header","data":{"text":"Title","level":1}}]}},"sort":`+sort+`}]}}`), nil
		})
		if _, err := es.GetTopicPage(context.Background(), topicfeed.Request{Tags: []string{"Go"}}, 24); err == nil {
			t.Fatalf("malformed sort accepted: %s", sort)
		}
	}
}

func TestTopicPageBroadCategoryCandidatesRetainExactMembership(t *testing.T) {
	tags := make([]string, 513)
	for i := range tags {
		tags[i] = fmt.Sprintf("Member %03d ", i) + strings.Repeat("界", 200)
	}
	es := topicStorage(t, func(req *http.Request) (*http.Response, error) {
		var query map[string]any
		if json.NewDecoder(req.Body).Decode(&query) != nil {
			t.Fatal("invalid search")
		}
		filters := query["query"].(map[string]any)["bool"].(map[string]any)["filter"].([]any)
		if filters[0].(map[string]any)["exists"] == nil {
			t.Fatal("large category exceeded cheap candidate-query bound")
		}
		hits := []map[string]any{}
		for i, tag := range []string{"C++", tags[len(tags)-1]} {
			id := fmt.Sprintf("post%d", i)
			hits = append(hits, map[string]any{"_source": map[string]any{"blog_id": id, "tags": []string{tag}, "blog": map[string]any{"blocks": []any{map[string]any{"type": "header", "data": map[string]any{"text": "Title", "level": 1}}}}}, "sort": []any{1, id}})
		}
		body, _ := json.Marshal(map[string]any{"hits": map[string]any{"hits": hits}})
		return scopeResponse(200, string(body)), nil
	})
	page, err := es.GetTopicPage(context.Background(), topicfeed.Request{Tags: tags}, 24)
	if err != nil || len(page.Blogs) != 1 || page.Blogs[0]["blog_id"] != "post1" {
		t.Fatalf("broad candidate changed exact membership: %+v %v", page, err)
	}
}
