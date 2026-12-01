package searchdoc

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMarkdownExcerptUsesVisibleProse(t *testing.T) {
	for _, tc := range []struct{ name, markdown, want string }{
		{"inline script", "Before <script>HIDDEN_SCRIPT</script>after prose.", "Before after prose."},
		{"standalone script", "<script>HIDDEN_SCRIPT</script>\n\nUseful prose.", "Useful prose."},
		{"inline style", "Before <style>HIDDEN_STYLE</style>after prose.", "Before after prose."},
		{"standalone style", "<STYLE type=\"text/css\">HIDDEN_STYLE</STYLE>\n\nUseful prose.", "Useful prose."},
		{"multiline hidden HTML", "<script>\nHIDDEN_SCRIPT\n</script>\n<style>\nHIDDEN_STYLE\n</style>\nUseful prose.", "Useful prose."},
		{"unclosed hidden HTML", "<script>HIDDEN_SCRIPT", ""},
		{"quoted code fence", "> ```js\n> SEARCHABLE_CODE\n> ```\n\nUseful prose.", "Useful prose."},
		{"code then prose", "```go\nSEARCHABLE_CODE\n```\nUseful prose.", "Useful prose."},
		{"long fence", "````go\nSEARCHABLE_CODE\n```\nstill code\n````\nUseful prose.", "Useful prose."},
		{"tilde fence", "~~~go\nSEARCHABLE_CODE\n~~~\nUseful prose.", "Useful prose."},
		{"unclosed fence", "```go\nSEARCHABLE_CODE", ""},
		{"script inside fenced code", "```html\n<script>SEARCHABLE_CODE\n```\nUseful prose.", "Useful prose."},
		{"Markdown heading", "# Heading to skip\nUseful prose.", "Useful prose."},
		{"setext heading", "Heading to skip\n===============\nUseful prose.", "Useful prose."},
		{"HTML heading", "<h2>Heading to skip</h2>\nUseful prose.", "Useful prose."},
		{"inline HTML heading", "<h2>Heading to skip</h2>Useful prose.", "Useful prose."},
		{"headings only", "# Heading to skip\n<h2>Another heading</h2>", ""},
		{"links and lists", "## Heading\n- Read [the guide](https://example.invalid).", "Read the guide."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := map[string]interface{}{"canonical_slug": "original-post1", "rss_guid": "original-guid", "seo_description": "Authored description", "tags": []interface{}{"Exact Tag"}, "blog": map[string]interface{}{"blocks": []interface{}{
				map[string]interface{}{"type": "header", "data": map[string]interface{}{"level": 1, "text": "Original title"}},
				map[string]interface{}{"type": "markdown", "data": map[string]interface{}{"markdown": tc.markdown}},
			}}}
			before, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			searchBefore := Build(doc)
			if got := Excerpt(doc); got != tc.want {
				t.Fatalf("excerpt=%q want %q", got, tc.want)
			}
			if strings.Contains(tc.markdown, "SEARCHABLE_CODE") && !strings.Contains(searchBefore.Body, "SEARCHABLE_CODE") {
				t.Fatal("visible code stopped being searchable")
			}
			if !reflect.DeepEqual(searchBefore, Build(doc)) {
				t.Fatal("excerpt changed derived search indexing")
			}
			after, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("excerpt mutated authored content or metadata")
			}
		})
	}
}

func TestMarkdownExcerptKeepsParagraphBytesAndMalformedFallbacks(t *testing.T) {
	raw := "  <b>Authored paragraph</b> &amp; exact bytes.  "
	doc := map[string]interface{}{"blog": map[string]interface{}{"blocks": []interface{}{
		map[string]interface{}{"type": "markdown", "data": map[string]interface{}{"markdown": "# Heading\n```go\nCode\n```"}},
		map[string]interface{}{"type": "paragraph", "data": map[string]interface{}{"text": raw}},
	}}}
	if got := Excerpt(doc); got != raw {
		t.Fatalf("paragraph bytes changed: %q", got)
	}
	for _, data := range []interface{}{nil, false, "invalid", map[string]interface{}{"markdown": 42}, map[string]interface{}{"markdown": []interface{}{"invalid"}}} {
		doc["blog"].(map[string]interface{})["blocks"] = []interface{}{map[string]interface{}{"type": "markdown", "data": data}}
		if got := Excerpt(doc); got != "" {
			t.Fatalf("malformed data produced excerpt %q", got)
		}
	}
	for _, alias := range []struct{ kind, key string }{{"Markdown", "content"}, {"MarkdownBlock", "text"}} {
		doc["blog"].(map[string]interface{})["blocks"] = []interface{}{map[string]interface{}{"type": alias.kind, "data": map[string]interface{}{alias.key: "## Heading\nUseful prose."}}}
		if got := Excerpt(doc); got != "Useful prose." {
			t.Fatalf("alias excerpt=%q", got)
		}
	}
}

func TestMarkdownExcerptBoundsNewParsing(t *testing.T) {
	doc := map[string]interface{}{"blog": map[string]interface{}{"blocks": []interface{}{map[string]interface{}{"type": "markdown", "data": map[string]interface{}{"markdown": strings.Repeat("# Heading to skip\n", 5000) + "Beyond input budget"}}}}}
	if got := Excerpt(doc); got != "" {
		t.Fatalf("input bound missing: %q", got)
	}
	doc["blog"].(map[string]interface{})["blocks"] = []interface{}{map[string]interface{}{"type": "markdown", "data": map[string]interface{}{"markdown": strings.Repeat("भारत ", 1000)}}}
	if got := Excerpt(doc); !utf8.ValidString(got) || utf8.RuneCountInString(got) > 301 {
		t.Fatal("invalid or unbounded excerpt")
	}
}
