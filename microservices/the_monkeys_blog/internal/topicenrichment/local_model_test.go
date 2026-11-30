package topicenrichment

import (
	"context"
	"encoding/json"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
)

// Opt-in wiring test with actual English weights and an in-memory vector store.
// This does not certify live Elasticsearch or production relevance thresholds.
func TestLocalEnglishModelThroughProcessor(t *testing.T) {
	base := os.Getenv("MONKEYS_LOCAL_EMBEDDINGS_TEST_URL")
	if base == "" {
		t.Skip("explicit loopback model opt-in required")
	}
	address, err := url.Parse(base)
	if err != nil || address.Scheme != "http" || address.Hostname() != "127.0.0.1" || address.Port() == "" || address.Path != "" || address.User != nil || address.RawQuery != "" || address.Fragment != "" {
		t.Fatal("loopback origin required")
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tools", "local-topic-embeddings", "model.lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Repository, Revision, Preprocessing string
		Dimensions                          int
	}
	if json.Unmarshal(raw, &lock) != nil || lock.Repository != "sentence-transformers/all-MiniLM-L6-v2" || lock.Dimensions != 384 {
		t.Fatal("English model lock missing")
	}
	model := topicsemantics.ModelSpec{ID: lock.Repository + "@" + lock.Revision + "+" + lock.Preprocessing, Dimensions: lock.Dimensions}
	embed, err := topicsemantics.NewESInference(topicsemantics.ESConfig{Enabled: true, BaseURL: base, EndpointID: "monkeys-local-e5", Model: model, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	rows := definitions()
	rows[0].Sense.Definition = "Artificial intelligence models: neural networks, language models, machine learning, training data, inference and evaluation of computer models."
	rows[1].Sense.Definition = "Fashion models: people posing for clothing advertisements, runway modeling, fashion shows, garments, styling and designer collections."
	for _, tc := range []struct{ title, summary, want string }{
		{"Training a language model", "A machine learning model overfits the training dataset and fails on unseen examples.", "ai-model"},
		{"A model on the runway", "Fashion models pose for clothing advertisements and walk in a designer collection at a fashion show.", "fashion-model"},
		{"A model", "We discussed a model.", ""},
	} {
		t.Run(tc.want+"/"+tc.title, func(t *testing.T) {
			src := source()
			src.RevisionSHA256 = strings.Repeat("a", 64)
			src.Title = tc.title
			src.Summary = tc.summary
			before, _ := json.Marshal(src)
			store := &sourceFixture{current: src}
			vectors := &actualCosineFixture{model: model.ID, rows: map[string]topicvectors.Definition{}}
			processor, err := New(store, registryFixture{rows}, embed, vectors, topicsemantics.Thresholds{MinConfidence: .35, MinMargin: .08})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			result, err := processor.Process(ctx, src, false)
			if err != nil || result.Status != "updated" || store.writes != 1 {
				t.Fatalf("status=%s writes=%d err=%v", result.Status, store.writes, err)
			}
			if tc.want == "" {
				if len(store.saved.Senses) != 0 {
					t.Fatal("ambiguous article did not abstain")
				}
			} else if len(store.saved.Senses) != 1 || store.saved.Senses[0].Slug != tc.want || store.saved.Senses[0].TopicLabel != "model" {
				t.Fatal("wrong article topic meaning")
			}
			after, _ := json.Marshal(src)
			if string(before) != string(after) {
				t.Fatal("source content mutated")
			}
			src.Projection = &store.saved
			again, err := processor.Process(ctx, src, false)
			if err != nil || again.Status != "unchanged" || store.writes != 1 {
				t.Fatal("repeat processing was not idempotent")
			}
		})
	}
}

type actualCosineFixture struct {
	model string
	rows  map[string]topicvectors.Definition
}

func (v *actualCosineFixture) Put(_ context.Context, d topicvectors.Definition) error {
	v.rows[topicvectors.DocumentID(d, v.model)] = d
	return nil
}
func (v *actualCosineFixture) Nearest(_ context.Context, topic int64, ids []string, q []float64, k int) ([]topicvectors.Hit, error) {
	hits := []topicvectors.Hit{}
	for _, id := range ids {
		d, ok := v.rows[id]
		if !ok || d.TopicID != topic {
			continue
		}
		dot, a, b := 0.0, 0.0, 0.0
		for i, x := range q {
			dot += x * d.Vector[i]
			a += x * x
			b += d.Vector[i] * d.Vector[i]
		}
		hits = append(hits, topicvectors.Hit{Definition: d, Similarity: dot / math.Sqrt(a*b)})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Similarity > hits[j].Similarity })
	if len(hits) > k {
		hits = hits[:k]
	}
	return hits, nil
}
