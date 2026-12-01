package searchdoc

import (
	"html"
	"regexp"
	"strings"
)

// Match the existing editor's Markdown/MarkdownBlock text fields. This is a
// plain-text projection only: links are not fetched and markup is never executed.
var markdownDefinition = regexp.MustCompile(`(?m)^ {0,3}\[[^\]]+\]:.*$`)
var markdownLink = regexp.MustCompile(`!?\[([^\]]*)\]\([^\n)]*\)`)
var markdownReference = regexp.MustCompile(`\[([^\]]+)\]\[[^\]]*\]`)
var markdownPrefix = regexp.MustCompile(`(?m)^\s*(?:#{1,6}\s+|[-*+]\s+|\d+[.)]\s+|>\s*)`)

func textForBlock(kind string, data map[string]interface{}) string {
	if strings.EqualFold(kind, "title") {
		// Native titles save innerText; angle brackets are authored text, not HTML.
		text, _ := data["text"].(string)
		return strings.TrimSpace(text)
	}
	switch kind {
	case "markdown", "Markdown", "MarkdownBlock":
		for _, key := range []string{"markdown", "content", "text"} {
			if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
				// Bound newly supported Markdown before applying text transforms.
				value = truncateRunes(value, bodyMaxRunes)
				value = markdownDefinition.ReplaceAllString(value, "")
				value = markdownLink.ReplaceAllString(value, "$1")
				value = markdownReference.ReplaceAllString(value, "$1")
				value = markdownPrefix.ReplaceAllString(value, "")
				return strings.TrimSpace(stripHTMLLite(value))
			}
		}
		return ""
	case "table":
		if _, ok := data["content"].([]interface{}); ok {
			return structuredText(data["content"])
		}
	}
	return blockText(data)
}

// A shared budget bounds breadth, nesting and output even for malformed/cyclic
// in-memory fixtures. Only authored text/content/items are visited, never URLs.
func structuredText(value interface{}) string {
	var out strings.Builder
	nodes, remaining := 4096, bodyMaxRunes
	var walk func(interface{}, int)
	appendText := func(text string) {
		text = strings.TrimSpace(stripHTMLLite(truncateRunes(text, remaining)))
		if text == "" {
			return
		}
		if out.Len() > 0 && remaining > 0 {
			out.WriteByte(' ')
			remaining--
		}
		text = truncateRunes(text, remaining)
		out.WriteString(text)
		for range text {
			remaining--
		}
	}
	walk = func(value interface{}, depth int) {
		if depth > 16 || nodes <= 0 || remaining <= 0 {
			return
		}
		nodes--
		switch v := value.(type) {
		case string:
			appendText(v)
		case []interface{}:
			for _, item := range v {
				if nodes <= 0 || remaining <= 0 {
					break
				}
				walk(item, depth+1)
			}
		case []string:
			for _, item := range v {
				if nodes <= 0 || remaining <= 0 {
					break
				}
				walk(item, depth+1)
			}
		case map[string]interface{}:
			if text, ok := v["text"].(string); ok {
				appendText(text)
			} else if text, ok := v["content"].(string); ok {
				appendText(text)
			}
			walk(v["items"], depth+1)
		}
	}
	walk(value, 0)
	return out.String()
}

// Excerpts omit non-prose Markdown without changing textForBlock/Build's search
// indexing. Bound bytes before any regex/line work; these are projections only.
var excerptScript = regexp.MustCompile(`(?is)<script\b[^>]*>.*?(?:</script\s*>|$)`)
var excerptStyle = regexp.MustCompile(`(?is)<style\b[^>]*>.*?(?:</style\s*>|$)`)
var excerptHTMLHeading = regexp.MustCompile(`(?is)<h[1-6]\b[^>]*>.*?(?:</h[1-6]\s*>|$)`)
var excerptATXHeading = regexp.MustCompile(`^ {0,3}#{1,6}(?:[ \t]+|$)`)
var excerptContainer = regexp.MustCompile(`^(?:>[ \t]*|[-+*][ \t]+|[0-9]+[.)][ \t]+)`)
var excerptSetext = regexp.MustCompile(`^ {0,3}(?:=+|-+)[ \t]*$`)

func markdownExcerpt(data map[string]interface{}) string {
	var source string
	for _, key := range []string{"markdown", "content", "text"} {
		if value, ok := data[key].(string); ok {
			source = strings.ToValidUTF8(value[:min(len(value), 32<<10)], "")
			if strings.TrimSpace(source) != "" {
				break
			}
		}
	}
	// Strip fences first so literal script tags inside code cannot swallow prose
	// following a closing fence. Unclosed fences omit the remainder.
	var visible strings.Builder
	var fence byte
	var fenceLength int
	for _, line := range strings.Split(source, "\n") {
		candidate := strings.TrimSpace(line)
		// A fence inside a quote/list remains code in the visible document.
		for depth := 0; depth < 16; depth++ {
			unwrapped := strings.TrimSpace(excerptContainer.ReplaceAllString(candidate, ""))
			if unwrapped == candidate {
				break
			}
			candidate = unwrapped
		}
		var marker byte
		if len(candidate) > 0 && (candidate[0] == '`' || candidate[0] == '~') {
			marker = candidate[0]
		}
		run := 0
		if marker != 0 {
			for run < len(candidate) && candidate[run] == marker {
				run++
			}
		}
		if fence != 0 {
			if marker == fence && run >= fenceLength && strings.TrimSpace(candidate[run:]) == "" {
				fence = 0
			}
			continue
		}
		if run >= 3 {
			fence, fenceLength = marker, run
			continue
		}
		visible.WriteString(line)
		visible.WriteByte('\n')
	}
	source = excerptScript.ReplaceAllString(visible.String(), "")
	source = excerptStyle.ReplaceAllString(source, "")
	source = excerptHTMLHeading.ReplaceAllString(source, "")
	lines := strings.Split(source, "\n")
	visible.Reset()
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if excerptATXHeading.MatchString(line) || excerptSetext.MatchString(line) {
			continue
		}
		if strings.TrimSpace(line) != "" && i+1 < len(lines) && excerptSetext.MatchString(lines[i+1]) {
			i++
			continue
		}
		visible.WriteString(line)
		visible.WriteByte('\n')
	}
	// Reuse existing link/list/inline-HTML projection after removing hidden/code
	// and heading content. The caller applies whitespace and summary bounds.
	return textForBlock("markdown", map[string]interface{}{"markdown": visible.String()})
}

// Excerpt retains usable paragraph bytes exactly. Only when no usable paragraph
// exists does it derive a bounded fallback from supported visible prose blocks.
// It never reads or overwrites authored seo_description or any identity field.
func Excerpt(doc map[string]interface{}) string {
	blocks := extractBlocks(doc)
	for _, block := range blocks {
		if block["type"] != "paragraph" {
			continue
		}
		data, _ := block["data"].(map[string]interface{})
		text, _ := data["text"].(string)
		if strings.TrimSpace(html.UnescapeString(stripHTMLLite(text))) != "" {
			return text
		}
	}
	for _, block := range blocks {
		kind, _ := block["type"].(string)
		switch kind {
		case "list", "checklist", "table", "quote", "markdown", "Markdown", "MarkdownBlock":
		default:
			continue
		}
		data, _ := block["data"].(map[string]interface{})
		var text string
		if kind == "markdown" || kind == "Markdown" || kind == "MarkdownBlock" {
			text = markdownExcerpt(data)
		} else {
			text = textForBlock(kind, data)
		}
		text = strings.Join(strings.Fields(html.UnescapeString(text)), " ")
		if text != "" {
			return makeSummary(text)
		}
	}
	return ""
}
