package database

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/elastic/go-elasticsearch/v8/esapi"
	"github.com/the-monkeys/the_monkeys/common/audience"
	"github.com/the-monkeys/the_monkeys/common/publiccatalog"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/constants"
)

// GetPublicCatalogMetadata never walks preceding rows or retrieves a body via a
// public read endpoint. IDs have already been selected from the live SQL ledger.
func (es *elasticsearchStorage) GetPublicCatalogMetadata(ctx context.Context, ids []string) ([]map[string]any, error) {
	rows := []map[string]any{}
	if len(ids) > publiccatalog.PageSize {
		return nil, fmt.Errorf("catalog ID bound exceeded")
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		if !publiccatalog.ValidID(id) || wanted[id] {
			return nil, fmt.Errorf("invalid catalog IDs")
		}
		wanted[id] = true
	}
	if len(ids) == 0 {
		return rows, nil
	}
	ctx, cancel := context.WithTimeout(ctx, publiccatalog.QueryTimeout)
	defer cancel()
	idField, _, _, err := es.topicPageFields(ctx)
	if err != nil {
		return nil, err
	}
	query := map[string]any{
		"size": len(ids), "track_total_hits": false,
		"_source": withOptionalMetadataSource("blog_id", "slug", "owner_account_id", "blog.blocks", "tags", "content_type", "published_time", "content_unavailable"),
		"query": map[string]any{"bool": map[string]any{
			"filter":   []map[string]any{{"terms": map[string]any{idField: ids}}},
			"must_not": audience.AppendPublicListMustNot([]map[string]any{{"term": map[string]any{"is_draft": true}}, {"term": map[string]any{"is_archived": true}}, {"term": map[string]any{"is_scheduled": true}}}),
		}},
	}
	body, _ := json.Marshal(query)
	response, err := (esapi.SearchRequest{Index: []string{constants.ElasticsearchBlogIndex}, Body: bytes.NewReader(body)}).Do(ctx, es.client)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, publiccatalog.MaxResponseBytes+1))
	if err != nil || response.IsError() || len(data) > publiccatalog.MaxResponseBytes {
		return nil, fmt.Errorf("catalog search unavailable")
	}
	var result struct {
		TimedOut bool `json:"timed_out"`
		Shards   struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
		Hits *struct {
			Hits []struct {
				Source map[string]any `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if json.Unmarshal(data, &result) != nil || result.TimedOut || result.Shards.Failed > 0 || result.Hits == nil || result.Hits.Hits == nil || len(result.Hits.Hits) > len(ids) {
		return nil, fmt.Errorf("invalid catalog search result")
	}
	seen := map[string]bool{}
	for _, hit := range result.Hits.Hits {
		id, _ := hit.Source["blog_id"].(string)
		if !wanted[id] || seen[id] {
			return nil, fmt.Errorf("catalog search identity mismatch")
		}
		seen[id] = true
		if !publiccatalog.EligibleSource(hit.Source) {
			continue
		}
		row := publicCatalogMetadata(hit.Source)
		// Preserve publication restrictions until the gateway's anonymous admission.
		for _, key := range []string{"audience", "is_draft", "is_archived", "is_scheduled", "content_unavailable"} {
			if value, present := hit.Source[key]; present {
				row[key] = value
			}
		}
		rows = append(rows, row)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return rows, nil
}
