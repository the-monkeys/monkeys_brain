package topicfeed

import (
	"encoding/json"
	"testing"
)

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
