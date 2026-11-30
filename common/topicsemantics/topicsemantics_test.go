package topicsemantics

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var testModel = ModelSpec{ID: "pinned-model-v1", Dimensions: 2}

func sense(id, label string) SenseDefinition {
	return SenseDefinition{ID: id, Slug: id, Label: label, Category: "Technology", Definition: label + " context and meaning", TaxonomyVersion: "v1", LegacyTopicID: 17}
}
func article() ArticleContext {
	return ArticleContext{SourceID: "article-1", Revision: "revision-1", Title: "A contextual model", Summary: "Some public context", Tags: []string{"Model", "multiword topic"}, PublicEligible: true}
}

type controlledEmbedder struct {
	model  ModelSpec
	vector []float64
	calls  int
}

func (e *controlledEmbedder) Model() ModelSpec { return e.model }
func (e *controlledEmbedder) Embed(_ context.Context, in []string) ([]Embedding, error) {
	e.calls++
	out := make([]Embedding, len(in))
	for i := range in {
		out[i] = Embedding{Model: e.model, Vector: append([]float64(nil), e.vector...)}
	}
	return out, nil
}
func embedded(t *testing.T, s SenseDefinition, v []float64) EmbeddedSense {
	t.Helper()
	fp, err := FingerprintSense(s)
	if err != nil {
		t.Fatal(err)
	}
	return EmbeddedSense{Sense: s, Fingerprint: fp, Embedding: Embedding{Model: testModel, Vector: v}}
}
func TestFingerprintsBindExactContentAndRevisionWithoutRewritingTags(t *testing.T) {
	a := article()
	before := append([]string(nil), a.Tags...)
	first, err := FingerprintArticle(a)
	if err != nil {
		t.Fatal(err)
	}
	a.Tags = []string{"multiword topic", "Model", "Model"}
	same, err := FingerprintArticle(a)
	if err != nil || same != first {
		t.Fatalf("tag order/set changed revision: %q %v", same, err)
	}
	a.Revision = "revision-2"
	changed, _ := FingerprintArticle(a)
	if changed == first {
		t.Fatal("revision change reused fingerprint")
	}
	a = article()
	a.Title += "!"
	changed, _ = FingerprintArticle(a)
	if changed == first {
		t.Fatal("content change reused fingerprint")
	}
	if !reflect.DeepEqual(before, article().Tags) || len(first) != 64 {
		t.Fatal("invalid fingerprint or rewritten tags")
	}
	s := sense("ai-model", "AI language models")
	old, _ := FingerprintSense(s)
	s.Definition += " updated"
	fresh, _ := FingerprintSense(s)
	if old == fresh {
		t.Fatal("definition change reused embedding fingerprint")
	}
}
func TestClassifyControlledVectorsSeparatesSensesAndAbstainsOnMixedContext(t *testing.T) {
	// These transparent vectors test mechanics, not the quality of any real model.
	ai := sense("ai-model", "AI language models")
	fashion := sense("fashion-model", "Fashion modelling")
	senses := []EmbeddedSense{embedded(t, ai, []float64{3, 0}), embedded(t, fashion, []float64{0, 4})}
	for _, tc := range []struct {
		name    string
		v       []float64
		want    string
		abstain bool
	}{
		{"AI", []float64{4, 0}, "ai-model", false},
		{"fashion", []float64{0, 9}, "fashion-model", false},
		{"mixed", []float64{1, 1}, "", true},
		{"unrelated", []float64{-1, -1}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &controlledEmbedder{model: testModel, vector: tc.v}
			a := article()
			orig := append([]string(nil), a.Tags...)
			got, err := Classify(context.Background(), e, a, senses, Thresholds{MinConfidence: .65, MinMargin: .15})
			if err != nil || got.SelectedSenseID != tc.want || got.Abstained != tc.abstain {
				t.Fatalf("%+v %v", got, err)
			}
			if !reflect.DeepEqual(a.Tags, orig) || senses[0].Embedding.Vector[0] != 3 {
				t.Fatal("mutated caller input")
			}
			if tc.name == "mixed" && got.Reason != "ambiguous" {
				t.Fatalf("mixed reason %q", got.Reason)
			}
			if tc.name == "unrelated" && got.Reason != "low_confidence" {
				t.Fatalf("unrelated reason %q", got.Reason)
			}
		})
	}
}
func TestPrivateInputNeverReachesInferenceOrReturnedResult(t *testing.T) {
	e := &controlledEmbedder{model: testModel, vector: []float64{1, 0}}
	a := article()
	a.PublicEligible = false
	a.Title = "PRIVATE BODY"
	a.SourceID = "PRIVATE ID"
	got, err := Classify(context.Background(), e, a, []EmbeddedSense{embedded(t, sense("ai", "AI"), []float64{1, 0})}, Thresholds{MinConfidence: .8, MinMargin: .1})
	if !errors.Is(err, ErrIneligible) || e.calls != 0 || !reflect.DeepEqual(got, Result{}) || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("private leak: %+v %v calls=%d", got, err, e.calls)
	}
}
func TestInvalidOrStaleSenseVectorsFailBeforeArticleHTTP(t *testing.T) {
	for _, tc := range []string{"model", "dimension", "nan", "infinite", "zero", "definition", "duplicate", "version"} {
		t.Run(tc, func(t *testing.T) {
			one := embedded(t, sense("ai", "AI"), []float64{1, 0})
			definitions := []EmbeddedSense{one}
			switch tc {
			case "model":
				definitions[0].Embedding.Model.ID = "other"
			case "dimension":
				definitions[0].Embedding.Vector = []float64{1}
			case "nan":
				definitions[0].Embedding.Vector = []float64{math.NaN(), 1}
			case "infinite":
				definitions[0].Embedding.Vector = []float64{math.Inf(1), 1}
			case "zero":
				definitions[0].Embedding.Vector = []float64{0, 0}
			case "definition":
				definitions[0].Sense.Definition = "changed"
			case "duplicate":
				definitions = append(definitions, one)
			case "version":
				other := embedded(t, sense("fashion", "Fashion"), []float64{0, 1})
				other.Sense.TaxonomyVersion = "v2"
				other.Fingerprint, _ = FingerprintSense(other.Sense)
				definitions = append(definitions, other)
			}
			e := &controlledEmbedder{model: testModel, vector: []float64{1, 0}}
			_, err := Classify(context.Background(), e, article(), definitions, Thresholds{MinConfidence: .8, MinMargin: .1})
			if err == nil || e.calls != 0 {
				t.Fatalf("accepted %s: err=%v calls=%d", tc, err, e.calls)
			}
		})
	}
}
func TestNormalizeVectorFiniteExtremeValuesWithoutMutation(t *testing.T) {
	for _, v := range [][]float64{{3, 4}, {math.MaxFloat64, math.MaxFloat64}, {math.SmallestNonzeroFloat64, 0}} {
		orig := append([]float64(nil), v...)
		out, err := NormalizeVector(v, 2)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(math.Hypot(out[0], out[1])-1) > 1e-12 || !reflect.DeepEqual(v, orig) {
			t.Fatalf("invalid normalization %v ->%v", v, out)
		}
	}
}
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func metadata(model string) any {
	return map[string]any{"endpoints": []any{map[string]any{"inference_id": "endpoint-v1", "task_type": "text_embedding", "service": "elasticsearch", "service_settings": map[string]any{"model_id": model}}}}
}
func TestInferenceAdapterUsesPinnedEndpointAndReturnsNormalizedEmbeddings(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_inference/text_embedding/endpoint-v1" || r.Header.Get("Authorization") != "ApiKey test-only" {
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(400)
			return
		}
		methods = append(methods, r.Method)
		if r.Method == "GET" {
			writeJSON(w, metadata(testModel.ID))
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if !reflect.DeepEqual(body["input"], []any{"multiword topic", "another"}) {
			t.Errorf("inputs changed: %#v", body)
		}
		writeJSON(w, map[string]any{"text_embedding": []any{map[string]any{"embedding": []float64{3, 4}}, map[string]any{"embedding": []float64{0, 2}}}})
	}))
	defer server.Close()
	e, err := NewESInference(ESConfig{Enabled: true, BaseURL: server.URL, EndpointID: "endpoint-v1", Model: testModel, Authorization: "ApiKey test-only", Transport: server.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.Embed(context.Background(), []string{"multiword topic", "another"})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if !reflect.DeepEqual(methods, []string{"GET", "POST"}) || got[0].Model != testModel || math.Abs(got[0].Vector[0]-.6) > 1e-12 || got[1].Vector[1] != 1 {
		t.Fatalf("wrong pin/normalization: %+v %v", got, methods)
	}
}
func TestInferenceAdapterRejectsWrongModelAndMalformedResponses(t *testing.T) {
	cases := []struct {
		name, body string
		wrongModel bool
	}{
		{"wrong-model", "", true},
		{"wrong-count", "{\"text_embedding\":[]}", false},
		{"wrong-dim", "{\"text_embedding\":[{\"embedding\":[1]}]}", false},
		{"zero", "{\"text_embedding\":[{\"embedding\":[0,0]}]}", false},
		{"nan", "{\"text_embedding\":[{\"embedding\":[NaN,1]}]}", false},
		{"overflow", "{\"text_embedding\":[{\"embedding\":[1e999,1]}]}", false},
		{"null-component", "{\"text_embedding\":[{\"embedding\":[null,1]}]}", false},
		{"unknown-kind", "{\"sparse_embedding\":[{}]}", false},
		{"trailing", "{\"text_embedding\":[{\"embedding\":[1,0]}]} {}", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var posts int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					m := testModel.ID
					if tc.wrongModel {
						m = "different-model"
					}
					writeJSON(w, metadata(m))
					return
				}
				posts++
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			e, err := NewESInference(ESConfig{Enabled: true, BaseURL: srv.URL, EndpointID: "endpoint-v1", Model: testModel})
			if err != nil {
				t.Fatal(err)
			}
			_, err = e.Embed(context.Background(), []string{"public context"})
			if err == nil {
				t.Fatal("accepted malformed/mismatched response")
			}
			if tc.wrongModel && (!errors.Is(err, ErrModelMismatch) || posts != 0) {
				t.Fatalf("wrong model reached POST: %v %d", err, posts)
			}
		})
	}
}
func TestInferenceAdapterDisabledBoundsOutageAndCancellation(t *testing.T) {
	if _, err := NewESInference(ESConfig{}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(503)
		_, _ = w.Write([]byte("SECRET remote error"))
	}))
	defer srv.Close()
	e, err := NewESInference(ESConfig{Enabled: true, BaseURL: srv.URL, EndpointID: "endpoint-v1", Model: testModel, MaxBatch: 1, Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	for _, inputs := range [][]string{{"one", "two"}, {strings.Repeat("x", MaxInputBytes+1)}, {""}} {
		if _, err = e.Embed(context.Background(), inputs); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("bounds: %v", err)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("invalid request reached network")
	}
	_, err = e.Embed(context.Background(), []string{"public"})
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "SECRET") || requests.Load() != 1 {
		t.Fatalf("outage leak/retry: %v %d", err, requests.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = e.Embed(ctx, []string{"public"})
	if !errors.Is(err, context.Canceled) || requests.Load() != 1 {
		t.Fatalf("cancel ignored: %v", err)
	}
}
