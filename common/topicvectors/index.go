// Package topicvectors stores versioned topic definitions in a separate,
// explicitly mapped Elasticsearch vector index. It never writes article data.
package topicvectors

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var ErrInvalid = errors.New("invalid topic vector input")
var ErrUnavailable = errors.New("topic vector index unavailable")
var ErrMapping = errors.New("topic vector index model or mapping mismatch")
var ErrConflict = errors.New("immutable topic vector conflict")

type Doer interface {
	Do(*http.Request) (*http.Response, error)
}
type Definition struct {
	ID              string    `json:"id"`
	TopicID         int64     `json:"topic_id"`
	Slug            string    `json:"slug"`
	Label           string    `json:"label"`
	Category        string    `json:"category"`
	Text            string    `json:"definition"`
	TaxonomyVersion string    `json:"taxonomy_version"`
	Revision        int64     `json:"revision"`
	Vector          []float64 `json:"vector,omitempty"`
}
type Hit struct {
	Definition
	Similarity float64
}
type Index struct {
	name, model string
	dims        int
	transport   Doer
}

var indexName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,126}$`)

func New(name, model string, dims int, transport Doer) (*Index, error) {
	if !indexName.MatchString(name) || strings.TrimSpace(model) == "" || len(model) > 256 || dims < 1 || dims > 4096 || transport == nil {
		return nil, ErrInvalid
	}
	return &Index{name: name, model: model, dims: dims, transport: transport}, nil
}
func DocumentID(def Definition, model string) string {
	// Definition text participates so a caller cannot accidentally reuse an older
	// vector after changing the meaning while retaining the row version.
	def.Vector = nil
	b, _ := json.Marshal(struct {
		Definition
		Model string
	}{def, model})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func (i *Index) Mapping(shards, replicas int) ([]byte, error) {
	if shards < 1 || shards > 8 || replicas < 0 || replicas > 3 {
		return nil, ErrInvalid
	}
	keyword := func() map[string]any { return map[string]any{"type": "keyword", "ignore_above": 512} }
	props := map[string]any{"id": keyword(), "document_id": keyword(), "topic_id": map[string]any{"type": "long"}, "slug": keyword(), "label": map[string]any{"type": "keyword", "index": false, "doc_values": false}, "category": keyword(), "definition": map[string]any{"type": "text", "index": false}, "taxonomy_version": keyword(), "revision": map[string]any{"type": "long"}, "model_id": keyword(), "vector": map[string]any{"type": "dense_vector", "dims": i.dims, "index": true, "similarity": "cosine", "index_options": map[string]any{"type": "hnsw"}}}
	return json.Marshal(map[string]any{"aliases": map[string]any{i.name: map[string]any{"is_write_index": true}}, "settings": map[string]any{"number_of_shards": shards, "number_of_replicas": replicas}, "mappings": map[string]any{"dynamic": "strict", "_meta": map[string]any{"model_id": i.model, "dimensions": i.dims, "mapping_version": 1}, "properties": props}})
}
func (i *Index) Create(ctx context.Context, shards, replicas int) error {
	body, err := i.Mapping(shards, replicas)
	if err != nil {
		return err
	}
	raw, err := i.request(ctx, http.MethodPut, "/"+i.name+"-000001", body)
	if err != nil {
		return err
	}
	var result struct {
		Acknowledged bool `json:"acknowledged"`
	}
	if json.Unmarshal(raw, &result) != nil || !result.Acknowledged {
		return ErrUnavailable
	}
	return nil
}
func (i *Index) Validate(ctx context.Context) error {
	body, err := i.request(ctx, http.MethodGet, "/"+i.name+"/_mapping", nil)
	if err != nil {
		return err
	}
	var root map[string]struct {
		Mappings struct {
			Dynamic string `json:"dynamic"`
			Meta    struct {
				Model      string `json:"model_id"`
				Dimensions int    `json:"dimensions"`
				Version    int    `json:"mapping_version"`
			} `json:"_meta"`
			Properties map[string]struct {
				Type         string `json:"type"`
				Dimensions   int    `json:"dims"`
				Similarity   string `json:"similarity"`
				Index        *bool  `json:"index"`
				IndexOptions struct {
					Type string `json:"type"`
				} `json:"index_options"`
			} `json:"properties"`
		} `json:"mappings"`
	}
	if json.Unmarshal(body, &root) != nil {
		return ErrMapping
	}
	// A pre-provisioned write alias resolves to its single backing index.
	// Multiple backing indices are rejected rather than mixing definition sets.
	if len(root) != 1 {
		return ErrMapping
	}
	value, ok := root[i.name]
	if !ok {
		for _, backing := range root {
			value, ok = backing, true
		}
	}
	vector := value.Mappings.Properties["vector"]
	if !ok || value.Mappings.Dynamic != "strict" || value.Mappings.Meta.Model != i.model || value.Mappings.Meta.Dimensions != i.dims || value.Mappings.Meta.Version != 1 || vector.Type != "dense_vector" || vector.Dimensions != i.dims || vector.Similarity != "cosine" {
		return ErrMapping
	}

	required := map[string]string{"id": "keyword", "document_id": "keyword", "topic_id": "long", "slug": "keyword", "label": "keyword", "category": "keyword", "definition": "text", "taxonomy_version": "keyword", "revision": "long", "model_id": "keyword"}
	for field, want := range required {
		prop, present := value.Mappings.Properties[field]
		if !present || prop.Type != want {
			return ErrMapping
		}
		if (field == "document_id" || field == "topic_id" || field == "model_id") && prop.Index != nil && !*prop.Index {
			return ErrMapping
		}
	}
	if vector.Index == nil || !*vector.Index || vector.IndexOptions.Type != "hnsw" {
		return ErrMapping
	}
	return nil
}
func (i *Index) Put(ctx context.Context, def Definition) error {
	if !validDefinition(def) {
		return ErrInvalid
	}
	vector, err := normalized(def.Vector, i.dims)
	if err != nil {
		return err
	}
	def.Vector = vector
	id := DocumentID(def, i.model)
	payload := struct {
		Definition
		Model      string `json:"model_id"`
		DocumentID string `json:"document_id"`
	}{def, i.model, id}
	body, err := json.Marshal(payload)
	if err != nil {
		return ErrInvalid
	}

	_, err = i.request(ctx, http.MethodPut, "/"+i.name+"/_create/"+url.PathEscape(id)+"?require_alias=true&refresh=wait_for", body)
	if !errors.Is(err, ErrConflict) {
		return err
	}
	raw, readErr := i.request(ctx, http.MethodGet, "/"+i.name+"/_doc/"+url.PathEscape(id), nil)
	if readErr != nil {
		return readErr
	}
	var current struct {
		Found  bool `json:"found"`
		Source struct {
			Definition
			Model      string `json:"model_id"`
			DocumentID string `json:"document_id"`
		} `json:"_source"`
	}
	if json.Unmarshal(raw, &current) != nil || !current.Found || current.Source.Model != i.model || current.Source.DocumentID != id || DocumentID(current.Source.Definition, i.model) != id {
		return ErrConflict
	}
	existing, normErr := normalized(current.Source.Vector, i.dims)
	if normErr != nil {
		return ErrConflict
	}
	for j, v := range vector {
		if math.Abs(existing[j]-v) > 1e-8 {
			return ErrConflict
		}
	}
	return nil
}
func validDefinition(d Definition) bool {
	return strings.TrimSpace(d.ID) != "" && len(d.ID) <= 128 && d.TopicID > 0 && strings.TrimSpace(d.Slug) != "" && len(d.Slug) <= 128 && strings.TrimSpace(d.Label) != "" && len(d.Label) <= 640 && strings.TrimSpace(d.Category) != "" && len(d.Category) <= 640 && strings.TrimSpace(d.Text) != "" && len(d.Text) <= 8192 && d.TaxonomyVersion != "" && len(d.TaxonomyVersion) <= 128 && d.Revision > 0
}
func normalized(v []float64, dims int) ([]float64, error) {
	if len(v) != dims {
		return nil, ErrInvalid
	}
	scale := 0.0
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, ErrInvalid
		}
		scale = math.Max(scale, math.Abs(x))
	}
	if scale == 0 {
		return nil, ErrInvalid
	}
	sum := 0.0
	for _, x := range v {
		n := x / scale
		sum += n * n
	}
	out := make([]float64, len(v))
	norm := math.Sqrt(sum)
	for j, x := range v {
		out[j] = (x / scale) / norm
	}
	return out, nil
}
func (i *Index) Nearest(ctx context.Context, topicID int64, allowed []string, vector []float64, k int) ([]Hit, error) {
	if topicID <= 0 || len(allowed) == 0 || len(allowed) > 1000 || k < 1 || k > 50 {
		return nil, ErrInvalid
	}
	scoped := map[string]bool{}
	for _, id := range allowed {
		if id == "" || len(id) > 128 {
			return nil, ErrInvalid
		}
		scoped[id] = true
	}
	v, err := normalized(vector, i.dims)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]any{"size": k, "_source": map[string]any{"excludes": []string{"vector"}}, "knn": map[string]any{"field": "vector", "query_vector": v, "k": k, "num_candidates": max(100, len(scoped)), "filter": map[string]any{"bool": map[string]any{"filter": []any{map[string]any{"term": map[string]any{"topic_id": topicID}}, map[string]any{"term": map[string]any{"model_id": i.model}}, map[string]any{"terms": map[string]any{"document_id": allowed}}}}}}})
	payload, err := i.request(ctx, http.MethodPost, "/"+i.name+"/_search", body)
	if err != nil {
		return nil, err
	}
	var response struct {
		TimedOut *bool `json:"timed_out"`
		Shards   *struct {
			Failed *int `json:"failed"`
		} `json:"_shards"`
		Hits *struct {
			Hits *[]struct {
				ID     string   `json:"_id"`
				Score  *float64 `json:"_score"`
				Source struct {
					Definition
					Model      string `json:"model_id"`
					DocumentID string `json:"document_id"`
				} `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if json.Unmarshal(payload, &response) != nil || response.TimedOut == nil || *response.TimedOut || response.Shards == nil || response.Shards.Failed == nil || *response.Shards.Failed != 0 || response.Hits == nil || response.Hits.Hits == nil {
		return nil, ErrUnavailable
	}
	if len(*response.Hits.Hits) > k {
		return nil, ErrUnavailable
	}
	hits := make([]Hit, 0, len(*response.Hits.Hits))
	seen := map[string]bool{}
	for _, hit := range *response.Hits.Hits {
		def := hit.Source.Definition
		if hit.Score == nil || math.IsNaN(*hit.Score) || math.IsInf(*hit.Score, 0) || *hit.Score < 0 || *hit.Score > 1 || !validDefinition(def) || def.TopicID != topicID || hit.Source.Model != i.model || !scoped[hit.ID] || hit.Source.DocumentID != hit.ID || DocumentID(def, i.model) != hit.ID || seen[hit.ID] {
			return nil, ErrUnavailable
		}
		seen[hit.ID] = true
		def.Vector = nil
		hits = append(hits, Hit{Definition: def, Similarity: 2*(*hit.Score) - 1})
	}
	return hits, nil
}
func (i *Index) request(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	if err != nil {
		return nil, ErrInvalid
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := i.transport.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	if res == nil || res.Body == nil {
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusConflict {
		return nil, ErrConflict
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 2*1024*1024+1))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || len(data) > 2*1024*1024 {
		return nil, ErrUnavailable
	}
	return data, nil
}
