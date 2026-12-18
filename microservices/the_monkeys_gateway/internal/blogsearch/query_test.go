package blogsearch

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSearchReturnsOnlyAnImageBelongingToTheResult(t *testing.T) {
	response := `{"hits":{"hits":[{"_id":"one","_source":{"blog":{"blocks":[
		{"type":"attaches","data":{"file":{"url":"/api/v2/storage/posts/one/private.pdf"}}},
		{"type":"image","data":{"file":{"url":"/api/v2/storage/posts/other/no.png"}}},
		{"type":"image","data":{"file":{"url":"https://monkeys.support/api/v1/files/post/one/photo%201.jpg?secret=discard"}}}
	]}}},{"_id":"two","_source":{"first_image":"/api/v2/storage/posts/two/cover.webp"}},
	{"_id":"three","_source":{"first_image":"https://example.com/pixel.png","blog":{"blocks":[null,
		{"type":"image","data":{"file":{"url":"/api/v2/storage/posts/three/%2e%2e%2fprivate"}}}
	]}}}]}}`
	result, err := decodeSearch(strings.NewReader(response), 3, nil)
	if err != nil || len(result.Hits) != 3 {
		t.Fatalf("decode: %v", err)
	}
	raw, _ := json.Marshal(result)
	if !strings.Contains(string(raw), `"first_image":"/api/v2/storage/posts/one/photo%201.jpg"`) ||
		!strings.Contains(string(raw), `"first_image":"/api/v2/storage/posts/two/cover.webp"`) ||
		strings.Count(string(raw), `"first_image"`) != 2 {
		t.Fatalf("unexpected search image projection: %s", raw)
	}
}

func TestBuildSearchBodyHidesGroupOnly(t *testing.T) {
	opts := SearchOpts{Query: "tea", Limit: 10}
	page, err := opts.page()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := buildSearchBody(opts, page, "blog_id")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(string(raw), `"group_only"`) {
		t.Fatalf("search must hide group_only: %s", raw)
	}
}

func TestBuildSuggestBodyHidesGroupOnly(t *testing.T) {
	raw, err := buildSuggestBody(SuggestOpts{Query: "tea", Limit: 5})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(string(raw), `"group_only"`) {
		t.Fatalf("suggest must hide group_only: %s", raw)
	}
}

func TestBuildSuggestBodyRejectsUnboundedLimits(t *testing.T) {
	for _, limit := range []int{-1, 0, suggestLimitMax + 1} {
		if _, err := buildSuggestBody(SuggestOpts{Query: "tea", Limit: limit}); err == nil {
			t.Errorf("invalid suggestion limit accepted: %d", limit)
		}
	}
}
