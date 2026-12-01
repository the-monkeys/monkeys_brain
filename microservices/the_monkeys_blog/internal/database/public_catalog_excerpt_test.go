package database

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPublicCatalogFallbackExcerptPreservesIdentity(t *testing.T) {
	for _, tc := range []struct{ name, blocks, title, excerpt string }{
		{"native leaves catalog identity", `[{"type":"title","data":{"text":"Native title"}},{"type":"paragraph","data":{"text":"Existing paragraph"}}]`, "Existing paragraph", "Existing paragraph"},
		{"native only stays untitled", `[{"type":"title","data":{"text":"Native title"}}]`, "", ""},
		{"nested list", `[{"type":"header","data":{"text":"Original title","level":1}},{"type":"list","data":{"items":[{"content":"<b>Parent</b>","items":[{"content":"Child"}]}]}}]`, "Original title", "Parent Child"},
		{"table", `[{"type":"header","data":{"text":"Original title"}},{"type":"table","data":{"content":[["Column","Value"],["भारत","42"]]}}]`, "Original title", "Column Value भारत 42"},
		{"quote", `[{"type":"quote","data":{"text":"<b>Quoted prose</b>","caption":"Citation"}}]`, "", "Quoted prose"},
		{"markdown", `[{"type":"markdown","data":{"markdown":"## Finding\nRead [the guide](https://not-prose.invalid)"}}]`, "", "Read the guide"},
		{"paragraph has precedence", `[{"type":"quote","data":{"text":"Fallback"}},{"type":"paragraph","data":{"text":"<b>Authored paragraph</b>"}}]`, "<b>Authored paragraph</b>", "<b>Authored paragraph</b>"},
		{"blank paragraph", `[{"type":"paragraph","data":{"text":"  "}},{"type":"table","data":{"content":[["Usable prose"]]}}]`, "", "Usable prose"},
		{"empty markup", `[{"type":"paragraph","data":{"text":"<br>"}},{"type":"quote","data":{"text":"Usable prose"}}]`, "<br>", "Usable prose"},
		{"unknown block", `[{"type":"custom","data":{"text":"Not supported"}}]`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s map[string]interface{}
			raw := `{"blog_id":"post1","owner_account_id":"owner1","canonical_slug":"original-post1","rss_guid":"old-guid","published_time":"2020-01-01T00:00:00Z","content_modified_at":"2020-02-01T00:00:00Z","seo_description":"Author description","audience":"public","is_draft":false,"tags":["Exact Authored Tag"],"blog":{"blocks":` + tc.blocks + `}}`
			if e := json.Unmarshal([]byte(raw), &s); e != nil {
				t.Fatal(e)
			}
			before, _ := json.Marshal(s)
			g := publicCatalogMetadata(s)
			if g["title"] != tc.title || g["first_paragraph"] != tc.excerpt {
				t.Errorf("title=%q excerpt=%q want title=%q excerpt=%q", g["title"], g["first_paragraph"], tc.title, tc.excerpt)
			}
			for _, k := range []string{"blog_id", "owner_account_id", "tags", "canonical_slug", "rss_guid", "published_time", "content_modified_at", "seo_description"} {
				if !reflect.DeepEqual(g[k], s[k]) {
					t.Errorf("identity/editorial changed: %s", k)
				}
			}
			after, _ := json.Marshal(s)
			if string(before) != string(after) {
				t.Fatal("source changed")
			}
		})
	}
}
func TestPublicCatalogFallbackExcerptIsBounded(t *testing.T) {
	text := strings.Repeat("भारत ", 1000)
	s := map[string]interface{}{"blog": map[string]interface{}{"blocks": []interface{}{map[string]interface{}{"type": "quote", "data": map[string]interface{}{"text": text}}}}}
	g := publicCatalogMetadata(s)["first_paragraph"].(string)
	if g == "" || !utf8.ValidString(g) || utf8.RuneCountInString(g) > 301 {
		t.Fatalf("invalid bounded excerpt: %d runes", utf8.RuneCountInString(g))
	}
}

func TestPublicCatalogExcerptUsesExistingBlogDocument(t *testing.T) {
	source := map[string]interface{}{
		"blocks": []interface{}{map[string]interface{}{"type": "paragraph", "data": map[string]interface{}{"text": "Unrelated root blocks"}}},
		"blog":   map[string]interface{}{"blocks": []interface{}{map[string]interface{}{"type": "paragraph", "data": map[string]interface{}{"text": "Existing article paragraph"}}}},
	}
	if got := publicCatalogMetadata(source)["first_paragraph"]; got != "Existing article paragraph" {
		t.Fatalf("wrong document excerpt: %q", got)
	}
}
