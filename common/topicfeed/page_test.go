package topicfeed

import (
	"encoding/json"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"strings"
	"testing"
)

func TestDirectorySearchMatchesTagsCategoriesAndCurrentMeanings(t *testing.T) {
	r := Request{Catalog: true, Search: "fashion", Tags: []string{"Runway"}}
	match := r.SearchMatcher()
	if !match([]string{"Fashion design"}, nil) || !match([]string{"runway"}, nil) || !match([]string{"Model"}, []topicsemantics.PublicSense{{Category: "Fashion"}}) {
		t.Fatal("global directory match missed")
	}
	if match([]string{"AI"}, []topicsemantics.PublicSense{{Label: "AI model", Category: "Technology"}}) {
		t.Fatal("unrelated candidate retained")
	}
}

func TestDirectorySearchIsBoundedAndCursorScoped(t *testing.T) {
	r := Request{Catalog: true, Search: "cyber security", Tags: []string{"Zero Trust"}}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	cursor, err := r.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"post"`)})
	if err != nil {
		t.Fatal(err)
	}
	r.Cursor = cursor
	r.Search = "fashion"
	if r.Validate() == nil {
		t.Fatal("search cursor crossed query scope")
	}
	for _, bad := range []Request{
		{Tags: []string{"Model"}, Search: "fashion"},
		{Catalog: true, Search: strings.Repeat("界", 101)},
		{Catalog: true, Search: "bad\nquery"},
		{Catalog: true, Search: "   "},
	} {
		if bad.Validate() == nil {
			t.Fatalf("invalid search accepted: %+v", bad)
		}
	}
}

func TestCursorIsScopedAndValidated(t *testing.T) {
	r := Request{Tags: []string{"Model"}, Sense: "ai-model"}
	cursor, err := r.Continue([]json.RawMessage{json.RawMessage(`1730000000000`), json.RawMessage(`"article"`)})
	if err != nil {
		t.Fatal(err)
	}
	r.Cursor = cursor
	if r.Validate() != nil {
		t.Fatal("valid cursor rejected")
	}
	r.Sense = "fashion-model"
	if r.Validate() == nil {
		t.Fatal("cursor crossed semantic scope")
	}
	r.Sense = "ai-model"
	r.Tags = []string{"C++"}
	if r.Validate() == nil {
		t.Fatal("cursor crossed tag scope")
	}
	for _, bad := range []Request{{}, {Tags: []string{""}}, {Tags: []string{"Go\n"}}, {Tags: []string{"Go"}, Sense: "../private"}, {Tags: []string{"Go"}, Cursor: "not-json"}} {
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid request %+v", bad)
		}
	}
}

func TestRequestAcceptsUnicodeTagsWithinCharacterLimit(t *testing.T) {
	for _, tag := range []string{strings.Repeat("界", 90), strings.Repeat("界", 256), strings.Repeat("x", 256)} {
		if err := (Request{Tags: []string{tag}}).Validate(); err != nil {
			t.Fatalf("valid character-length tag rejected: %v", err)
		}
	}
	for _, tag := range []string{strings.Repeat("界", 257), strings.Repeat("x", 257), string([]byte{0xff})} {
		if (Request{Tags: []string{tag}}).Validate() == nil {
			t.Fatal("invalid tag accepted")
		}
	}
}

func TestCatalogRequestHasSeparateContinuationScope(t *testing.T) {
	request := Request{}
	if err := json.Unmarshal([]byte(`{"catalog":true}`), &request); err != nil || request.Validate() != nil {
		t.Fatal("public catalog request rejected")
	}
	cursor, err := request.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"post1"`)})
	if err != nil {
		t.Fatal(err)
	}
	tagged := Request{Tags: []string{"Go"}, Cursor: cursor}
	if tagged.Validate() == nil {
		t.Fatal("catalog cursor crossed into topic scope")
	}
	for _, body := range []string{`{"catalog":true,"tags":["Go"]}`, `{"catalog":true,"sense":"go"}`, `{"catalog":true,"slug":"go"}`} {
		request = Request{}
		if json.Unmarshal([]byte(body), &request) != nil {
			t.Fatal("invalid fixture")
		}
		if request.Validate() == nil {
			t.Fatal("mixed catalog/topic scope accepted")
		}
	}
}

func TestLegacyTagIdentitySurvivesContinuation(t *testing.T) {
	r := Request{Tags: []string{"c"}, Slug: "c"}
	cursor, err := r.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"post1"`)}, "C++")
	if err != nil {
		t.Fatal(err)
	}
	r.Cursor = cursor
	if r.Validate() != nil || r.CursorTopic() != "C++" {
		t.Fatal("legacy identity lost")
	}
	for label, want := range map[string]string{"C++": "c", "Children's Health": "childrens-health", " Work--life balance ": "work-life-balance"} {
		if Slugify(label) != want {
			t.Fatalf("legacy slug changed for %s", label)
		}
	}
}

func TestUnicodeLegacyIdentityFitsContinuationCharacterBound(t *testing.T) {
	label := "topic" + strings.Repeat("界", 90)
	request := Request{Tags: []string{label}, Slug: "topic"}
	cursor, err := request.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"public"`)}, label)
	if err != nil {
		t.Fatal(err)
	}
	request.Cursor = cursor
	if request.Validate() != nil || request.CursorTopic() != label {
		t.Fatal("valid Unicode legacy label lost on continuation")
	}
}

func TestCategoryCursorAcceptsReorderedIdenticalMembership(t *testing.T) {
	r := Request{Tags: []string{"Tech", "Go", "C++"}}
	cursor, err := r.Continue([]json.RawMessage{json.RawMessage(`1`), json.RawMessage(`"article"`)})
	if err != nil {
		t.Fatal(err)
	}
	next := Request{Tags: []string{"C++", "Tech", "Go", "Go"}, Cursor: cursor}
	if err := next.Validate(); err != nil {
		t.Fatalf("SQL order changed a category's scope: %v", err)
	}
	next.Tags = []string{"C#", "Tech", "Go"}
	if next.Validate() == nil {
		t.Fatal("symbol-distinct membership crossed cursor scope")
	}
}
