package searchdoc

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func testDoc(t *testing.T, blocks string) map[string]interface{} {
	t.Helper()
	var d map[string]interface{}
	if e := json.Unmarshal([]byte(`{"blog_id":"post1","owner_account_id":"owner1","canonical_slug":"original-post1","rss_guid":"old-guid","published_time":"2020-01-01T00:00:00Z","content_modified_at":"2020-02-01T00:00:00Z","seo_description":"Author description","tags":["original"],"blog":{"blocks":`+blocks+`}}`), &d); e != nil {
		t.Fatal(e)
	}
	return d
}
func TestBuildNativeTitleAndLegacyOrder(t *testing.T) {
	for _, tc := range []struct{ name, blocks, want string }{
		{"native", `[{"type":"title","data":{"text":"Native heading"}},{"type":"header","data":{"text":"Section","level":2}}]`, "Native heading"},
		{"native Unicode", `[{"type":"title","data":{"text":"भारत में तकनीक"}}]`, "भारत में तकनीक"},
		{"blank native", `[{"type":"title","data":{"text":" "}},{"type":"header","data":{"text":"Legacy"}}]`, "Legacy"},
		{"legacy order", `[{"type":"header","data":{"text":"Existing section","level":2}},{"type":"header","data":{"text":"Later H1","level":1}}]`, "Existing section"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if g := Build(testDoc(t, tc.blocks)).Title; g != tc.want {
				t.Fatalf("title=%q want %q", g, tc.want)
			}
		})
	}
}
func TestBuildStructuredProse(t *testing.T) {
	for _, tc := range []struct{ name, blocks, want string }{
		{"nested list", `[{"type":"list","data":{"items":[{"content":"<b>Parent</b>","items":[{"content":"Child","items":["Grandchild"]}]},"Last"]}}]`, "Parent Child Grandchild Last"},
		{"legacy checklist", `[{"type":"checklist","data":{"items":[{"text":"First","checked":true},{"text":"Second","checked":false}]}}]`, "First Second"},
		{"table", `[{"type":"table","data":{"content":[["<b>Metric</b>","Value"],["भारत","42"],null,[false,{"url":"https://not-prose.invalid"}]]}}]`, "Metric Value भारत 42"},
		{"markdown", `[{"type":"markdown","data":{"markdown":"# Finding\n- Read [the guide](https://not-prose.invalid)\n[unused]: https://not-prose.invalid/reference"}}]`, "Finding\nRead the guide"},
		{"Markdown alias", `[{"type":"Markdown","data":{"content":"## Finding\nVisible prose"}}]`, "Finding\nVisible prose"},
		{"MarkdownBlock alias", `[{"type":"MarkdownBlock","data":{"text":"- Existing prose"}}]`, "Existing prose"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := Build(testDoc(t, tc.blocks))
			if g.Body != tc.want || g.Summary != tc.want {
				t.Fatalf("body=%q summary=%q want %q", g.Body, g.Summary, tc.want)
			}
		})
	}
}
func TestStructuredProseIsBounded(t *testing.T) {
	item := map[string]interface{}{"content": "outside"}
	for i := 0; i < 100; i++ {
		item = map[string]interface{}{"content": "visible", "items": []interface{}{item}}
	}
	d := map[string]interface{}{"blog": map[string]interface{}{"blocks": []interface{}{map[string]interface{}{"type": "list", "data": map[string]interface{}{"items": []interface{}{item}}}}}}
	if g := Build(d).Body; strings.Contains(g, "outside") || len(g) > 1000 {
		t.Fatal("depth bound missing")
	}
	cells := make([]interface{}, 10000)
	for i := range cells {
		cells[i] = "word"
	}
	cells[len(cells)-1] = "beyond-node-budget"
	d["blog"].(map[string]interface{})["blocks"] = []interface{}{map[string]interface{}{"type": "table", "data": map[string]interface{}{"content": []interface{}{cells}}}}
	if g := Build(d).Body; strings.Contains(g, "beyond-node-budget") {
		t.Fatal("node bound missing")
	}
}
func TestBuildAndApplyPreserveSourceDocument(t *testing.T) {
	d := testDoc(t, `[{"type":"title","data":{"text":"Native heading"}},{"type":"list","data":{"items":[{"content":"Parent","items":["Child"]}]}},{"type":"table","data":{"content":[["Cell"]]}}]`)
	before, _ := json.Marshal(d)
	_ = Build(d)
	a := Apply(d)
	after, _ := json.Marshal(d)
	if string(before) != string(after) {
		t.Fatal("source changed")
	}
	for _, k := range []string{"blog_id", "owner_account_id", "canonical_slug", "rss_guid", "published_time", "content_modified_at", "seo_description"} {
		if a[k] != d[k] {
			t.Fatalf("identity/editorial changed: %s", k)
		}
	}
	if a["title"] != "Native heading" {
		t.Fatalf("title=%v", a["title"])
	}
	if !utf8.ValidString(a["body"].(string)) {
		t.Fatal("invalid UTF-8")
	}
}

func TestNativeTitlePlainTextPreservesSearchFields(t *testing.T) {
	for _, tc := range []struct{ name, blocks, title, body string }{
		{"generic type", `[{"type":"title","data":{"text":"Using List<T> safely"}}]`, "Using List<T> safely", "Using List<T> safely"},
		{"comparison", `[{"type":"title","data":{"text":"A < B"}}]`, "A < B", "A < B"},
		{"native with legacy section", `[{"type":"title","data":{"text":"A < B"}},{"type":"header","data":{"text":"<b>Section</b>","level":2}}]`, "A < B", "A < B\nSection"},
		{"case-insensitive native", `[{"type":"TITLE","data":{"text":"Using List<T> safely"}}]`, "Using List<T> safely", "Using List<T> safely"},
		{"legacy header HTML", `[{"type":"header","data":{"text":"<b>Old</b> <i>heading</i>","level":1}}]`, "Old heading", "Old heading"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := testDoc(t, tc.blocks)
			before, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			fields := Build(doc)
			if fields.Title != tc.title || fields.Body != tc.body || fields.Summary != tc.body {
				t.Fatalf("title=%q body=%q summary=%q want title=%q body/summary=%q", fields.Title, fields.Body, fields.Summary, tc.title, tc.body)
			}
			applied := Apply(doc)
			if applied["title"] != tc.title || applied["body"] != tc.body || applied["summary"] != tc.body {
				t.Fatal("Apply changed the plain-text search fields")
			}
			for _, key := range []string{"canonical_slug", "rss_guid", "seo_description"} {
				if applied[key] != doc[key] {
					t.Fatalf("changed %s", key)
				}
			}
			after, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("source document changed")
			}
		})
	}
}
