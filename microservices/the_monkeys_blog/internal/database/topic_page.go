package database

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/elastic/go-elasticsearch/v8/esapi"
	"github.com/the-monkeys/the_monkeys/common/audience"
	"github.com/the-monkeys/the_monkeys/common/topicfeed"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/constants"
)

func topicSpelling(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "-", " ")), " ")
}

// Match the same Unicode whitespace set as strings.Fields. Lucene regexps use
// literal whitespace here; escape sequences such as \t mean a literal t there.
const topicWhitespace = "\t-\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000"
const topicSeparator = "[-" + topicWhitespace + "]"
const topicRegexpLimit = 1000

// Keep each regexp below Elasticsearch's default max_regex_length, including
// the enclosing alternation. An overlong candidate keeps its bounded prefix;
// the exact normalized source check still determines membership.
func boundedTopicPattern(parts []string) string {
	pattern := strings.Join(parts, "")
	if len(pattern) <= topicRegexpLimit-2 {
		return pattern
	}
	var prefix strings.Builder
	for _, part := range parts {
		if prefix.Len()+len(part)+2 > topicRegexpLimit-2 {
			break
		}
		prefix.WriteString(part)
	}
	return prefix.String() + ".*"
}

// Quote Lucene regexp syntax, including its optional operators. Only spelling
// variants are interchangeable; C++, C# and C are distinct author tags.
func topicTagPattern(tag string) string {
	words := strings.Fields(topicSpelling(tag))
	parts := []string{topicSeparator + "*"}
	for i, word := range words {
		if i > 0 {
			parts = append(parts, topicSeparator+"+")
		}
		for _, r := range word {
			escaped := string(r)
			if strings.ContainsRune(`\.?+*|{}[]()"#@&~<>`, r) {
				escaped = "\\" + escaped
			}
			parts = append(parts, escaped)
		}
	}
	return boundedTopicPattern(append(parts, topicSeparator+"*"))
}

func legacyTopicPattern(slug string) string {
	// Slugify preserves the first ASCII letter/digit, ignoring leading symbols.
	// Use that coarse bucket instead of an expensive per-letter automaton; the
	// bounded scan below still requires exact source Slugify equality.
	return "[^a-z0-9]*" + slug[:1] + ".*"
}

// GetTopicPage retains one page, not the catalogue. search_after avoids the
// Elasticsearch result window and does not traverse preceding pages. Stored
// semantic assignments are candidates only: the existing signature/revision
// verifier must approve them before they can affect public membership.
func (es *elasticsearchStorage) GetTopicPage(ctx context.Context, request topicfeed.Request, limit int) (topicfeed.Page, error) {
	page := topicfeed.Page{Blogs: []map[string]any{}, Version: topicfeed.Version}
	if err := request.Validate(); err != nil {
		return page, err
	}
	if limit < 1 || limit > topicfeed.PageSize {
		return page, fmt.Errorf("invalid topic page size")
	}
	ctx, cancel := context.WithTimeout(ctx, topicfeed.QueryTimeout)
	defer cancel()
	after, err := request.After()
	if err != nil {
		return page, err
	}
	page.Topic = request.CursorTopic()
	matchesSearch := request.SearchMatcher()
	idField, tagField, senseField, err := es.topicPageFields(ctx)
	if err != nil {
		return page, err
	}
	should := []map[string]any{}
	patterns := []string{}
	wantedTags := make(map[string]bool, len(request.Tags))
	seenPatterns := map[string]bool{}
	queryTags := append(append([]string(nil), request.Tags...), request.SearchCandidates...)
	for _, tag := range queryTags {
		wantedTags[topicSpelling(tag)] = true
		if request.Slug == "" {
			pattern := topicTagPattern(tag)
			if !seenPatterns[pattern] {
				patterns = append(patterns, pattern)
				seenPatterns[pattern] = true
			}
		}
	}
	if request.Slug != "" {
		patterns = []string{legacyTopicPattern(request.Slug)}
	}
	// Keep large categories below Elasticsearch's boolean clause ceiling and
	// each regexp automaton bounded, without dropping declared member tags.
	for start := 0; start < len(patterns); {
		end, length := start, 2
		for end < len(patterns) && end-start < 16 {
			added := len(patterns[end])
			if end > start {
				added++
			}
			if length+added > topicRegexpLimit {
				break
			}
			length += added
			end++
		}
		pattern := "(" + strings.Join(patterns[start:end], "|") + ")"
		should = append(should, map[string]any{"regexp": map[string]any{tagField: map[string]any{"value": pattern, "case_insensitive": true}}})
		start = end
	}
	filters := []map[string]any{}
	if request.Search != "" {
		// Wildcard syntax is escaped: author input is a literal substring.
		literal := strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`).Replace(strings.TrimSpace(request.Search))
		should = append(should, map[string]any{"wildcard": map[string]any{tagField: map[string]any{"value": "*" + literal + "*", "case_insensitive": true}}})
	}
	if !request.Catalog || request.Search != "" {
		if len(should) > 32 {
			// Large unions spend more time compiling automata than reading a
			// page. Keep the bounded scan and exact source membership check.
			filters = append(filters, map[string]any{"exists": map[string]any{"field": tagField}}, map[string]any{"exists": map[string]any{"field": idField}})
		} else {
			filters = append(filters, map[string]any{"bool": map[string]any{"should": should, "minimum_should_match": 1}})
		}
	}
	if request.Sense != "" && senseField != "" {
		filters = append(filters, map[string]any{"term": map[string]any{senseField: request.Sense}})
	}
	query := map[string]any{
		"size": limit + 1, "track_total_hits": false,
		"sort":    []map[string]any{{"published_time": map[string]any{"order": "desc", "unmapped_type": "date", "missing": "_last"}}, {idField: map[string]any{"order": "asc"}}},
		"_source": withOptionalMetadataSource("blog_id", "slug", "owner_account_id", "blog.blocks", "tags", "content_type", "published_time", "content_unavailable"),
		"query": map[string]any{"bool": map[string]any{"filter": filters, "must_not": audience.AppendPublicListMustNot([]map[string]any{
			{"term": map[string]any{"is_draft": true}}, {"term": map[string]any{"is_archived": true}}, {"term": map[string]any{"is_scheduled": true}},
		})}},
	}
	seen := map[string]bool{}
	// Bound sparse/invalid legacy candidates as well as returned rows. A
	// continuation allows further progress instead of silently truncating them.
	for batch := 0; batch < 40; batch++ {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		if after != nil {
			query["search_after"] = after
		}
		body, _ := json.Marshal(query)
		res, err := (esapi.SearchRequest{Index: []string{constants.ElasticsearchBlogIndex}, Body: bytes.NewReader(body)}).Do(ctx, es.client)
		if err != nil {
			if ctx.Err() != nil {
				return page, ctx.Err()
			}
			return page, fmt.Errorf("topic search unavailable")
		}
		data, readErr := io.ReadAll(io.LimitReader(res.Body, 32<<20+1))
		res.Body.Close()
		if readErr != nil {
			return page, fmt.Errorf("topic search response interrupted")
		}
		if len(data) > 32<<20 {
			return page, fmt.Errorf("topic search response exceeds byte bound")
		}
		if res.IsError() {
			return page, fmt.Errorf("topic search rejected (HTTP %d)", res.StatusCode)
		}
		var result struct {
			TimedOut bool `json:"timed_out"`
			Shards   struct {
				Failed int `json:"failed"`
			} `json:"_shards"`
			Hits *struct {
				Hits []struct {
					Source map[string]any    `json:"_source"`
					Sort   []json.RawMessage `json:"sort"`
				} `json:"hits"`
			} `json:"hits"`
		}
		if json.Unmarshal(data, &result) != nil || result.TimedOut || result.Shards.Failed > 0 || result.Hits == nil || result.Hits.Hits == nil || len(result.Hits.Hits) > limit+1 {
			return page, fmt.Errorf("invalid topic search page")
		}
		for _, hit := range result.Hits.Hits {
			if err := topicfeed.ValidateSort(hit.Sort); err != nil {
				return page, fmt.Errorf("invalid topic hit sort")
			}
			if after != nil && topicfeed.SameSort(hit.Sort, after) {
				return page, fmt.Errorf("topic search did not advance")
			}
			id, _ := hit.Source["blog_id"].(string)
			var sortID string
			if json.Unmarshal(hit.Sort[1], &sortID) != nil || sortID != id {
				return page, fmt.Errorf("topic sort identity mismatch")
			}
			matched := request.Catalog
			candidateTopic := ""
			for _, tag := range getTagsOrDefault(hit.Source["tags"]) {
				if request.Slug == "" && wantedTags[topicSpelling(tag)] || request.Slug != "" && topicfeed.Slugify(tag) == request.Slug && (page.Topic == "" || topicSpelling(tag) == topicSpelling(page.Topic)) {
					matched = true
					if candidateTopic == "" {
						candidateTopic = strings.TrimSpace(tag)
					}
				}
			}
			if !matched || !topicSemanticPublic(hit.Source) || hit.Source["content_unavailable"] == true {
				after = hit.Sort
				continue
			}
			row := publicCatalogMetadata(hit.Source)
			if request.Search != "" {
				senses, _ := row["topic_senses"].([]TopicSense)
				if !matchesSearch(getTagsOrDefault(hit.Source["tags"]), senses) {
					after = hit.Sort
					continue
				}
			}
			title, _ := row["title"].(string)
			if request.Sense != "" {
				valid := false
				if senses, ok := row["topic_senses"].([]TopicSense); ok {
					for _, sense := range senses {
						if sense.Slug == request.Sense && topicSpelling(sense.TopicLabel) == topicSpelling(candidateTopic) {
							valid = true
						}
					}
				}
				matched = matched && valid
			}
			if matched && id != "" && strings.TrimSpace(title) != "" && !seen[id] {
				if len(page.Blogs) == limit {
					page.NextCursor, err = request.Continue(after, page.Topic)
					return page, err
				}
				page.Blogs = append(page.Blogs, row)
				seen[id] = true
			}
			after = hit.Sort
		}
		if len(result.Hits.Hits) < limit+1 {
			return page, ctx.Err()
		}
	}
	page.NextCursor, err = request.Continue(after, page.Topic)
	return page, err
}

// v2 stored IDs/tags as text + keyword; v3 stores them directly as keywords.
// Resolve the alias's actual capabilities rather than requiring a reindex or
// enabling fielddata on text. This bounded metadata read also supports aliases.
func (es *elasticsearchStorage) topicPageFields(ctx context.Context) (id, tag, sense string, err error) {
	res, err := es.client.FieldCaps(es.client.FieldCaps.WithContext(ctx), es.client.FieldCaps.WithIndex(constants.ElasticsearchBlogIndex), es.client.FieldCaps.WithFields("blog_id", "blog_id.keyword", "tags", "tags.keyword", "topic_semantics.senses.slug", "topic_semantics.senses.slug.keyword"))
	if err != nil {
		return "", "", "", fmt.Errorf("topic mapping unavailable")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	var capabilities struct {
		Fields map[string]map[string]struct {
			Aggregatable    bool     `json:"aggregatable"`
			Searchable      bool     `json:"searchable"`
			NonAggregatable []string `json:"non_aggregatable_indices"`
		} `json:"fields"`
	}
	if err != nil || res.IsError() || len(data) > 1<<20 || json.Unmarshal(data, &capabilities) != nil {
		return "", "", "", fmt.Errorf("topic mapping unavailable")
	}
	selectField := func(name string) string {
		for _, field := range []string{name, name + ".keyword"} {
			if c, ok := capabilities.Fields[field]["keyword"]; ok && c.Aggregatable && c.Searchable && len(c.NonAggregatable) == 0 {
				return field
			}
		}
		return ""
	}
	id, tag, sense = selectField("blog_id"), selectField("tags"), selectField("topic_semantics.senses.slug")
	if id == "" || tag == "" {
		return "", "", "", fmt.Errorf("topic index lacks exact pagination fields")
	}
	return id, tag, sense, nil
}
