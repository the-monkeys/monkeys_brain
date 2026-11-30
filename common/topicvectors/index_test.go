package topicvectors

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
)

type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }
func reply(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func fixtureDefinition() Definition {
	return Definition{ID: "sense-ai", TopicID: 7, Slug: "ai-model", Label: "AI model", Category: "Technology", Text: "A machine learning model", TaxonomyVersion: "v1", Revision: 1, Vector: []float64{1, 0}}
}
func TestMappingPinsModelAndDimensions(t *testing.T) {
	idx, err := New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected I/O"); return nil, nil }))
	if err != nil {
		t.Fatal(err)
	}
	body, err := idx.Mapping(1, 0)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err = json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	mappings := m["mappings"].(map[string]any)
	if mappings["dynamic"] != "strict" {
		t.Fatal(mappings)
	}
	vector := mappings["properties"].(map[string]any)["vector"].(map[string]any)
	if vector["type"] != "dense_vector" || vector["dims"] != float64(2) || vector["similarity"] != "cosine" {
		t.Fatal(vector)
	}
	if mappings["_meta"].(map[string]any)["model_id"] != "model@1" {
		t.Fatal(mappings)
	}
}
func TestNearestUsesExactScopeAndCosineConversion(t *testing.T) {
	def := fixtureDefinition()
	calls := 0
	idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		var query map[string]any
		if err := json.NewDecoder(req.Body).Decode(&query); err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(query)
		for _, term := range []string{"topic_id", "model_id", "document_id", DocumentID(def, "model@1"), "knn"} {
			if !strings.Contains(string(encoded), term) {
				t.Fatalf("missing scope %s: %s", term, encoded)
			}
		}
		src, _ := json.Marshal(map[string]any{"id": def.ID, "topic_id": def.TopicID, "slug": def.Slug, "label": def.Label, "category": def.Category, "definition": def.Text, "taxonomy_version": def.TaxonomyVersion, "revision": def.Revision, "model_id": "model@1", "document_id": DocumentID(def, "model@1")})
		return reply(`{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_id":"` + DocumentID(def, "model@1") + `","_score":0.9,"_source":` + string(src) + `}]}}`), nil
	}))
	hits, err := idx.Nearest(context.Background(), 7, []string{DocumentID(def, "model@1")}, []float64{1, 0}, 2)
	if err != nil || len(hits) != 1 || math.Abs(hits[0].Similarity-0.8) > 0.00001 || calls != 1 {
		t.Fatalf("%+v %v", hits, err)
	}
}
func TestInvalidVectorsNeverReachTransport(t *testing.T) {
	calls := 0
	idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("unexpected") }))
	for _, vec := range [][]float64{{0, 0}, {1}, {math.NaN(), 1}, {math.Inf(1), 0}} {
		_, err := idx.Nearest(context.Background(), 7, []string{"sense"}, vec, 2)
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted %v: %v", vec, err)
		}
	}
	if calls != 0 {
		t.Fatal(calls)
	}
}
func TestPartialOrForeignHitsFailClosed(t *testing.T) {
	for _, body := range []string{`{"timed_out":true,"hits":{"hits":[]}}`, `{"_shards":{"failed":1},"hits":{"hits":[]}}`, `{"hits":{"hits":[{"_id":"foreign","_score":1,"_source":{"id":"foreign","topic_id":7,"model_id":"other"}}]}}`, `{"hits":{}}`} {
		idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) { return reply(body), nil }))
		if _, err := idx.Nearest(context.Background(), 7, []string{"allowed"}, []float64{1, 0}, 2); err == nil {
			t.Fatal("accepted malformed or foreign response")
		}
	}
}
func TestModelAndRevisionChangeVectorIdentity(t *testing.T) {
	def := fixtureDefinition()
	id := DocumentID(def, "model@1")
	if id != DocumentID(def, "model@1") {
		t.Fatal("unstable")
	}
	def.Revision++
	if id == DocumentID(def, "model@1") {
		t.Fatal("stale definition identity")
	}
	if DocumentID(def, "model@1") == DocumentID(def, "model@2") {
		t.Fatal("mixed models")
	}
}
func TestCancelAvoidsTransportAndErrorBodiesAreNotExposed(t *testing.T) {
	calls := 0
	idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) {
		calls++
		r := reply("sensitive provider internals")
		r.StatusCode = 500
		return r, nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := idx.Nearest(ctx, 7, []string{"a"}, []float64{1, 0}, 2); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal(calls)
	}
	_, err := idx.Nearest(context.Background(), 7, []string{"a"}, []float64{1, 0}, 2)
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "sensitive") {
		t.Fatal(err)
	}
}

func TestIncompleteCompletionMetadataIsUnavailable(t *testing.T) {
	for _, body := range []string{`{"hits":{"hits":[]}}`, `{"timed_out":null,"_shards":{"failed":0},"hits":{"hits":[]}}`, `{"timed_out":false,"_shards":{"failed":null},"hits":{"hits":[]}}`, `{"timed_out":false,"_shards":{"failed":-1},"hits":{"hits":[]}}`} {
		idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) { return reply(body), nil }))
		if _, err := idx.Nearest(context.Background(), 7, []string{"current"}, []float64{1, 0}, 2); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("accepted incomplete response: %v", err)
		}
	}
}
func TestCreateRequiresAcknowledgement(t *testing.T) {
	idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) { return reply(`{"acknowledged":false}`), nil }))
	if err := idx.Create(context.Background(), 1, 0); err == nil {
		t.Fatal("unacknowledged creation accepted")
	}
}
func TestValidateRejectsMissingFilterMappings(t *testing.T) {
	var idx *Index
	idx, _ = New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) {
		body, _ := idx.Mapping(1, 0)
		var root map[string]any
		_ = json.Unmarshal(body, &root)
		root["mappings"].(map[string]any)["properties"].(map[string]any)["document_id"] = nil
		delete(root["mappings"].(map[string]any)["properties"].(map[string]any), "document_id")
		encoded, _ := json.Marshal(map[string]any{"topic-senses-v1": map[string]any{"mappings": root["mappings"]}})
		return reply(string(encoded)), nil
	}))
	if err := idx.Validate(context.Background()); !errors.Is(err, ErrMapping) {
		t.Fatal(err)
	}
}
func TestPutIsImmutableAndExactRetryIsIdempotent(t *testing.T) {
	var saved map[string]any
	idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			body, _ := json.Marshal(map[string]any{"found": true, "_source": saved})
			return reply(string(body)), nil
		}
		if strings.Contains(req.URL.Path, "/_create/") && saved != nil {
			r := reply(`{}`)
			r.StatusCode = 409
			return r, nil
		}
		if err := json.NewDecoder(req.Body).Decode(&saved); err != nil {
			t.Fatal(err)
		}
		return reply(`{"result":"created"}`), nil
	}))
	def := fixtureDefinition()
	if err := idx.Put(context.Background(), def); err != nil {
		t.Fatal(err)
	}
	def.Vector = []float64{0, 1}
	if err := idx.Put(context.Background(), def); err == nil {
		t.Fatal("changed embedding overwrote immutable identity")
	}
	if saved["vector"].([]any)[0] != float64(1) {
		t.Fatal("original embedding replaced")
	}
	def.Vector = []float64{2, 0}
	if err := idx.Put(context.Background(), def); err != nil {
		t.Fatalf("equivalent retry failed: %v", err)
	}
}

type canceledBody struct{ cancel context.CancelFunc }

func (b canceledBody) Read([]byte) (int, error) { b.cancel(); return 0, context.Canceled }
func (b canceledBody) Close() error             { return nil }
func TestCancellationAfterHeadersIsPreserved(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: canceledBody{cancel}}, nil
	}))
	_, err := idx.Nearest(ctx, 7, []string{"current"}, []float64{1, 0}, 2)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestFiniteExtremeVectorsNormalize(t *testing.T) {
	for _, v := range [][]float64{{1e300, 0}, {1e-300, 0}} {
		n, err := normalized(v, 2)
		if err != nil || n[0] != 1 || n[1] != 0 {
			t.Fatalf("%v %v", n, err)
		}
	}
}

func TestValidateRejectsQuantizedMappingForExactThresholdProfile(t *testing.T) {
	var idx *Index
	idx, _ = New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) {
		body, _ := idx.Mapping(1, 0)
		var root map[string]any
		_ = json.Unmarshal(body, &root)
		root["mappings"].(map[string]any)["properties"].(map[string]any)["vector"].(map[string]any)["index_options"] = map[string]any{"type": "int8_hnsw"}
		encoded, _ := json.Marshal(map[string]any{"topic-senses-v1": map[string]any{"mappings": root["mappings"]}})
		return reply(string(encoded)), nil
	}))
	if err := idx.Validate(context.Background()); !errors.Is(err, ErrMapping) {
		t.Fatal("quantized mapping accepted for exact profile")
	}
}

func TestWritesRequirePreprovisionedAlias(t *testing.T) {
	idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("require_alias") != "true" || req.URL.Query().Get("refresh") != "wait_for" {
			t.Fatal("definition write can implicitly create an index")
		}
		response := reply(`{}`)
		response.StatusCode = 400
		return response, nil
	}))
	if err := idx.Put(context.Background(), fixtureDefinition()); !errors.Is(err, ErrUnavailable) {
		t.Fatal("missing alias accepted")
	}
}
func TestValidateAcceptsOneMappedBackingIndex(t *testing.T) {
	var idx *Index
	idx, _ = New("topic-senses-v1", "model@1", 2, doerFunc(func(*http.Request) (*http.Response, error) {
		body, _ := idx.Mapping(1, 0)
		var root map[string]any
		_ = json.Unmarshal(body, &root)
		payload, _ := json.Marshal(map[string]any{"topic-senses-v1-000001": map[string]any{"mappings": root["mappings"]}})
		return reply(string(payload)), nil
	}))
	if err := idx.Validate(context.Background()); err != nil {
		t.Fatal("write alias mapping not accepted")
	}
}
func TestExplicitCreateProvisionsBackingIndexAndWriteAlias(t *testing.T) {
	idx, _ := New("topic-senses-v1", "model@1", 2, doerFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/topic-senses-v1-000001" {
			t.Fatal("explicit creation must target backing index")
		}
		var body struct {
			Aliases map[string]struct {
				Write bool `json:"is_write_index"`
			} `json:"aliases"`
		}
		if json.NewDecoder(req.Body).Decode(&body) != nil || !body.Aliases["topic-senses-v1"].Write {
			t.Fatal("write alias missing")
		}
		return reply(`{"acknowledged":true}`), nil
	}))
	if err := idx.Create(context.Background(), 1, 0); err != nil {
		t.Fatal(err)
	}
}
