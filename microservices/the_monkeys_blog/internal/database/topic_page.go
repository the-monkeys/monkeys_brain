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

// Quote Lucene regexp syntax, including its optional operators. Only spelling
// variants are interchangeable; C++, C# and C are distinct author tags.
func topicTagPattern(tag string) string {
	words := strings.Fields(topicSpelling(tag))
	for i, word := range words {
		var escaped strings.Builder
		for _, r := range word {
			if strings.ContainsRune(`\.?+*|{}[]()"#@&~<>`, r) {
				escaped.WriteByte('\\')
			}
			escaped.WriteRune(r)
		}
		words[i] = escaped.String()
	}
	return "[ ]*" + strings.Join(words, "[ -]+") + "[ ]*"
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
	idField, tagField, senseField, err := es.topicPageFields(ctx)
	if err != nil {
		return page, err
	}
	should := []map[string]any{}
	patterns := []string{}
	for _, tag := range request.Tags {
		pattern := topicTagPattern(tag)
		if request.Slug != "" {
			pattern = "[^a-z0-9]*"
			for _, r := range request.Slug {
				if r == '-' {
					pattern += "[^a-z0-9]+"
				} else {
					pattern += string(r) + "[^a-z0-9 \\t\\r\\n\\f-]*"
				}
			}
			pattern += "[^a-z0-9]*"
		}
		patterns = append(patterns, pattern)
	}
	// Keep large categories below Elasticsearch's boolean clause ceiling and
	// each regexp automaton bounded, without dropping declared member tags.
	for start := 0; start < len(patterns); start += 16 {
		pattern := "(" + strings.Join(patterns[start:min(start+16, len(patterns))], "|") + ")"
		should = append(should, map[string]any{"regexp": map[string]any{tagField: map[string]any{"value": pattern, "case_insensitive": true}}})
	}
	filters := []map[string]any{{"bool": map[string]any{"should": should, "minimum_should_match": 1}}}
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
			cursor, err := request.Continue(hit.Sort, page.Topic)
			if err != nil {
				return page, fmt.Errorf("invalid topic hit sort")
			}
			previous, _ := request.Continue(after, page.Topic)
			if cursor == previous {
				return page, fmt.Errorf("topic search did not advance")
			}
			row := publicCatalogMetadata(hit.Source)
			id, _ := row["blog_id"].(string)
			var sortID string
			if json.Unmarshal(hit.Sort[1], &sortID) != nil || sortID != id {
				return page, fmt.Errorf("topic sort identity mismatch")
			}
			title, _ := row["title"].(string)
			matched := false
			candidateTopic := ""
			for _, tag := range getTagsOrDefault(hit.Source["tags"]) {
				for _, wanted := range request.Tags {
					if request.Slug == "" && topicSpelling(tag) == topicSpelling(wanted) || request.Slug != "" && topicfeed.Slugify(tag) == request.Slug && (page.Topic == "" || topicSpelling(tag) == topicSpelling(page.Topic)) {
						matched = true
						if candidateTopic == "" {
							candidateTopic = strings.TrimSpace(tag)
						}
					}
				}
			}
			if request.Sense != "" {
				valid := false
				if senses, ok := row["topic_senses"].([]TopicSense); ok {
					for _, sense := range senses {
						for _, tag := range []string{candidateTopic} {
							if sense.Slug == request.Sense && topicSpelling(sense.TopicLabel) == topicSpelling(tag) {
								valid = true
							}
						}
					}
				}
				matched = matched && valid
			}
			if topicSemanticPublic(hit.Source) && hit.Source["content_unavailable"] != true && matched && id != "" && strings.TrimSpace(title) != "" && !seen[id] {
				if request.Slug != "" && page.Topic == "" {
					page.Topic = candidateTopic
				}
				if len(page.Blogs) == limit {
					page.NextCursor = previous
					return page, nil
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
