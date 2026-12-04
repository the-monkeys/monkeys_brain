package database

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/elastic/go-elasticsearch/v8/esapi"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_blog/internal/constants"
)

const topicSemanticPageBytes = 32 << 20
const topicSemanticTraversalLimit = 100000

type topicSemanticDoer struct {
	perform func(*http.Request) (*http.Response, error)
}

func (d topicSemanticDoer) Do(r *http.Request) (*http.Response, error) { return d.perform(r) }
func (es *elasticsearchStorage) TopicSemanticTransport() topicvectors.Doer {
	if es == nil || es.client == nil {
		return nil
	}
	return topicSemanticDoer{perform: es.client.Perform}
}

func topicSemanticResponse(ctx context.Context, res *esapi.Response, err error) ([]byte, error) {
	if res != nil && res.Body != nil {
		defer res.Body.Close()
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrTopicSemanticUnavailable
	}
	if res == nil || res.Body == nil {
		return nil, ErrTopicSemanticUnavailable
	}
	switch res.StatusCode {
	case http.StatusNotFound:
		return nil, ErrTopicSemanticNotFound
	case http.StatusConflict:
		return nil, ErrVersionConflict
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, ErrTopicSemanticUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, topicSemanticPageBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrTopicSemanticUnavailable
	}
	if len(data) > topicSemanticPageBytes {
		return nil, ErrTopicSemanticUnavailable
	}
	return data, nil
}

type topicSemanticHit struct {
	ID          string            `json:"_id"`
	SeqNo       *int64            `json:"_seq_no"`
	PrimaryTerm *int64            `json:"_primary_term"`
	Source      map[string]any    `json:"_source"`
	Sort        []json.RawMessage `json:"sort"`
}

func (hit topicSemanticHit) source() (TopicSemanticSource, error) {
	if hit.SeqNo == nil || hit.PrimaryTerm == nil || hit.Source == nil {
		return TopicSemanticSource{}, ErrTopicSemanticUnavailable
	}
	return topicSemanticSourceFromHit(hit.ID, *hit.SeqNo, *hit.PrimaryTerm, hit.Source)
}
func topicSemanticHits(data []byte) ([]topicSemanticHit, int, string, error) {
	var envelope struct {
		TimedOut *bool `json:"timed_out"`
		Shards   *struct {
			Failed *int `json:"failed"`
		} `json:"_shards"`
		ScrollID string `json:"_scroll_id"`
		Hits     *struct {
			Total json.RawMessage     `json:"total"`
			Hits  *[]topicSemanticHit `json:"hits"`
		} `json:"hits"`
	}
	if topicSemanticDecode(data, &envelope) != nil || envelope.TimedOut == nil || *envelope.TimedOut || envelope.Shards == nil || envelope.Shards.Failed == nil || *envelope.Shards.Failed != 0 || envelope.Hits == nil || envelope.Hits.Hits == nil {
		return nil, 0, envelope.ScrollID, ErrTopicSemanticUnavailable
	}
	var total int
	if string(envelope.Hits.Total) == "null" {
		return nil, 0, envelope.ScrollID, ErrTopicSemanticUnavailable
	}
	if json.Unmarshal(envelope.Hits.Total, &total) != nil {
		var count struct {
			Value    *int   `json:"value"`
			Relation string `json:"relation"`
		}
		if json.Unmarshal(envelope.Hits.Total, &count) != nil || count.Value == nil || count.Relation != "" && count.Relation != "eq" {
			return nil, 0, envelope.ScrollID, ErrTopicSemanticUnavailable
		}
		total = *count.Value
	}
	if total < 0 || len(*envelope.Hits.Hits) > 100 || len(*envelope.Hits.Hits) > total {
		return nil, 0, envelope.ScrollID, ErrTopicSemanticUnavailable
	}
	return *envelope.Hits.Hits, total, envelope.ScrollID, nil
}

// ListTopicSemanticSources pages published candidates, with further fail-closed
// eligibility checks per source. Total is the ES published candidate total, not
// a claim that every candidate is eligible. Ineligible rows contain only ID/CAS
// tokens. Pages are capped at 100, traversal at 100000, and requests at 10 seconds.
func (es *elasticsearchStorage) ListTopicSemanticSources(ctx context.Context, limit, offset int) ([]TopicSemanticSource, int, error) {
	if limit < 1 || limit > 100 || offset < 0 || offset > topicSemanticTraversalLimit-limit {
		return nil, 0, ErrTopicSemanticInvalid
	}
	if es == nil || es.client == nil {
		return nil, 0, ErrTopicSemanticUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	idField, _, _, err := es.topicPageFields(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, ErrTopicSemanticUnavailable
	}
	deep := offset > publicCatalogWindow-limit
	start, size := offset, limit
	if deep {
		start = 0
		size = 100
	}
	mustNot := []any{}
	for _, field := range []string{"is_private", "is_archived", "is_scheduled", "is_deleted", "is_nsfw", "nsfw", "unavailable", "moderation_unavailable", "content_rating.is_nsfw"} {
		mustNot = append(mustNot, map[string]any{"term": map[string]any{field: true}})
	}
	mustNot = append(mustNot, map[string]any{"term": map[string]any{"audience": "group_only"}})
	body, _ := json.Marshal(map[string]any{
		"from": start, "size": size, "track_total_hits": true, "seq_no_primary_term": true,
		"_source": withOptionalMetadataSource("blog_id"),
		// Existing v2 indexes use blog_id.keyword; v3 uses blog_id directly.
		"sort":  []any{map[string]any{idField: "asc"}, map[string]any{"_doc": "asc"}},
		"query": map[string]any{"bool": map[string]any{"filter": []any{map[string]any{"term": map[string]any{"is_draft": false}}}, "must_not": mustNot}},
	})
	req := esapi.SearchRequest{Index: []string{constants.ElasticsearchBlogIndex}, Body: bytes.NewReader(body)}
	if deep {
		req.Scroll = time.Minute
	}
	response, err := req.Do(ctx, es.client)
	data, err := topicSemanticResponse(ctx, response, err)
	if err != nil {
		return nil, 0, err
	}
	hits, total, scrollID, err := topicSemanticHits(data)
	// Clear only this request's scroll, including errors/cancellation.
	defer func() {
		if scrollID != "" {
			clean, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			raw, _ := json.Marshal(map[string]any{"scroll_id": []string{scrollID}})
			res, _ := (esapi.ClearScrollRequest{Body: bytes.NewReader(raw)}).Do(clean, es.client)
			if res != nil && res.Body != nil {
				res.Body.Close()
			}
		}
	}()
	if err != nil {
		return nil, 0, err
	}
	out := make([]TopicSemanticSource, 0, limit)
	seen := map[string]bool{}
	previousID := ""
	consumed := start
	for {
		if deep && scrollID == "" {
			return nil, total, ErrTopicSemanticUnavailable
		}
		expected := min(size, max(0, total-consumed))
		if len(hits) != expected {
			return nil, total, ErrTopicSemanticUnavailable
		}
		for i, hit := range hits {
			var sortedID string
			if len(hit.Sort) != 2 || json.Unmarshal(hit.Sort[0], &sortedID) != nil || sortedID != hit.ID || hit.ID <= previousID || seen[hit.ID] {
				return nil, total, ErrTopicSemanticUnavailable
			}
			var tie int64
			if json.Unmarshal(hit.Sort[1], &tie) != nil || tie < 0 {
				return nil, total, ErrTopicSemanticUnavailable
			}
			previousID = hit.ID
			seen[hit.ID] = true
			if consumed+i < offset || len(out) == limit {
				continue
			}
			source, err := hit.source()
			if err != nil {
				return nil, total, err
			}
			out = append(out, source)
		}
		consumed += len(hits)
		if len(out) == limit || consumed >= total {
			return out, total, nil
		}
		if !deep {
			return nil, total, ErrTopicSemanticUnavailable
		}
		raw, _ := json.Marshal(map[string]any{"scroll_id": scrollID, "scroll": "1m"})
		res, err := (esapi.ScrollRequest{Body: bytes.NewReader(raw)}).Do(ctx, es.client)
		data, err = topicSemanticResponse(ctx, res, err)
		if err != nil {
			return nil, total, err
		}
		var nextTotal int
		var nextID string
		hits, nextTotal, nextID, err = topicSemanticHits(data)
		if nextID != "" {
			scrollID = nextID
		}
		if err != nil || nextTotal != total {
			return nil, total, ErrTopicSemanticUnavailable
		}
	}
}

func (es *elasticsearchStorage) TopicSemanticSourceByID(ctx context.Context, id string) (TopicSemanticSource, error) {
	if !topicSemanticID.MatchString(id) {
		return TopicSemanticSource{}, ErrTopicSemanticInvalid
	}
	if es == nil || es.client == nil {
		return TopicSemanticSource{}, ErrTopicSemanticUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	fields := withOptionalMetadataSource("blog_id")
	res, err := (esapi.GetRequest{Index: constants.ElasticsearchBlogIndex, DocumentID: id, SourceIncludes: fields}).Do(ctx, es.client)
	data, err := topicSemanticResponse(ctx, res, err)
	if err != nil {
		return TopicSemanticSource{}, err
	}
	var response struct {
		topicSemanticHit
		Found *bool `json:"found"`
	}
	if topicSemanticDecode(data, &response) != nil || response.Found == nil {
		return TopicSemanticSource{}, ErrTopicSemanticUnavailable
	}
	if !*response.Found {
		return TopicSemanticSource{}, ErrTopicSemanticNotFound
	}
	if response.ID != id {
		return TopicSemanticSource{}, ErrTopicSemanticUnavailable
	}
	return response.topicSemanticHit.source()
}

// CompareAndSetTopicSemantics never sends a replacement _source, upsert, retry
// on conflict, authored text, tag changes, or unknown block structures. The
// original ES sequence/term ensure any intervening edit defeats this update.
func (es *elasticsearchStorage) CompareAndSetTopicSemantics(ctx context.Context, source TopicSemanticSource, p TopicSemanticProjection) error {
	if !source.PublicEligible {
		return ErrTopicSemanticIneligible
	}
	if !topicSemanticID.MatchString(source.ID) || source.SeqNo < 0 || source.PrimaryTerm <= 0 || p.SourceRevision != source.RevisionSHA256 || !validTopicProjection(p) {
		return ErrTopicSemanticInvalid
	}
	if es == nil || es.client == nil {
		return ErrTopicSemanticUnavailable
	}
	key := []byte(os.Getenv(topicSemanticSigningEnv))
	if len(key) < 32 {
		return ErrTopicSemanticUnavailable
	}
	signed, err := topicsemantics.SignProjection(source.ID, p, key)
	if err != nil {
		return ErrTopicSemanticInvalid
	}
	raw, err := json.Marshal(map[string]any{"doc": map[string]any{"topic_semantics": signed}})
	if err != nil || len(raw) > 64<<10 {
		return ErrTopicSemanticInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	seq, term := int(source.SeqNo), int(source.PrimaryTerm)
	if int64(seq) != source.SeqNo || int64(term) != source.PrimaryTerm {
		return ErrTopicSemanticInvalid
	}
	req := esapi.UpdateRequest{Index: constants.ElasticsearchBlogIndex, DocumentID: source.ID, IfSeqNo: &seq, IfPrimaryTerm: &term, Body: bytes.NewReader(raw)}
	res, err := req.Do(ctx, es.client)
	data, err := topicSemanticResponse(ctx, res, err)
	if err != nil {
		return err
	}
	var result struct {
		Result string `json:"result"`
	}
	if json.Unmarshal(data, &result) != nil || result.Result != "updated" && result.Result != "noop" {
		return ErrTopicSemanticUnavailable
	}
	return nil
}

var _ TopicSemanticStorage = (*elasticsearchStorage)(nil)

func topicSemanticDecode(data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if decoder.Decode(dst) != nil {
		return ErrTopicSemanticUnavailable
	}
	if decoder.Decode(new(any)) != io.EOF {
		return ErrTopicSemanticUnavailable
	}
	return nil
}
