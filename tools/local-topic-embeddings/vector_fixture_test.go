package localembeddings

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
)

type vectorFixtureCapture struct {
	Method, URL string
	Body        json.RawMessage
}

func (c *vectorFixtureCapture) Do(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	*c = vectorFixtureCapture{r.Method, r.URL.String(), body}
	reply := `{"acknowledged":true,"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[]}}`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
}

// Export exact application adapter requests and actual native-core/model vectors.
// Elasticsearch replay is performed ONLY by the official CLI integration script.
func TestExportDisposableVectorFixtures(t *testing.T) {
	if os.Getenv("MONKEYS_EXPORT_LOCAL_VECTOR_FIXTURE") != "1" {
		t.Skip("explicit disposable integration fixture opt-in required")
	}
	raw, err := os.ReadFile("model.lock.json")
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Repository, Revision, Preprocessing string
		Dimensions                          int
	}
	if err = json.Unmarshal(raw, &lock); err != nil {
		t.Fatal(err)
	}
	model := lock.Repository + "@" + lock.Revision + "+" + lock.Preprocessing
	provider, err := topicsemantics.NewESInference(topicsemantics.ESConfig{Enabled: true, BaseURL: "http://127.0.0.1:19259", EndpointID: "monkeys-local-e5", Model: topicsemantics.ModelSpec{ID: model, Dimensions: 384}, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	definitions := []topicsemantics.SenseDefinition{
		{ID: "test-ai", Slug: "ai-model", Label: "AI models", Category: "Computing", Definition: "Neural networks and language models trained on data, machine learning and inference.", TaxonomyVersion: "test-v1", LegacyTopicID: 41},
		{ID: "test-fashion", Slug: "fashion-model", Label: "Fashion models", Category: "Fashion", Definition: "People modeling clothes on a runway or posing in advertisements for designer outfits.", TaxonomyVersion: "test-v1", LegacyTopicID: 41},
		{ID: "test-math", Slug: "math-model", Label: "Mathematical models", Category: "Mathematics", Definition: "Mathematical equations, probability models, geometry and calculus describing quantities.", TaxonomyVersion: "test-v1", LegacyTopicID: 41},
		{ID: "test-programming", Slug: "programming", Label: "Programming", Category: "Software", Definition: "Writing software code, debugging Python and Go programs, unit tests and HTTP APIs.", TaxonomyVersion: "test-v1", LegacyTopicID: 41},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	embedded, err := topicsemantics.EmbedSenseDefinitions(ctx, provider, definitions)
	if err != nil {
		t.Fatal(err)
	}
	capture := &vectorFixtureCapture{}
	index, err := topicvectors.New("monkeys-semantic-local-20261130", model, 384, capture)
	if err != nil {
		t.Fatal(err)
	}
	if err = index.Create(ctx, 1, 0); err != nil {
		t.Fatal(err)
	}
	mapping := *capture
	type document struct {
		Name, Model, ID string
		Request         vectorFixtureCapture
		Definition      topicvectors.Definition
	}
	docs := []document{}
	ids := []string{}
	for i, item := range embedded {
		d := definitions[i]
		def := topicvectors.Definition{ID: d.ID, TopicID: 41, Slug: d.Slug, Label: d.Label, Category: d.Category, Text: d.Definition, TaxonomyVersion: d.TaxonomyVersion, Revision: 1, Vector: item.Embedding.Vector}
		if err = index.Put(ctx, def); err != nil {
			t.Fatal(err)
		}
		id := topicvectors.DocumentID(def, model)
		docs = append(docs, document{d.ID, model, id, *capture, def})
		ids = append(ids, id)
	}
	ai, _, err := topicsemantics.EmbedArticle(ctx, provider, topicsemantics.ArticleContext{SourceID: "test-ai-article", Revision: "test-v1", Title: "Neural language model", Summary: "A neural network learns from training text and runs inference to generate answers.", Tags: []string{"model"}, PublicEligible: true})
	if err != nil {
		t.Fatal(err)
	}
	fashion, _, err := topicsemantics.EmbedArticle(ctx, provider, topicsemantics.ArticleContext{SourceID: "test-fashion-article", Revision: "test-v1", Title: "A runway model", Summary: "A fashion model wears a designer dress and poses for a clothing advertisement.", Tags: []string{"model"}, PublicEligible: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, foreign := range []struct {
		name, model string
		topic       int64
	}{
		{"foreign-topic", model, 42}, {"wrong-model", model + "+wrong-model-test", 41},
	} {
		def := topicvectors.Definition{ID: foreign.name, TopicID: foreign.topic, Slug: foreign.name, Label: foreign.name, Category: "Integration test", Text: "Synthetic adversarial scope fixture.", TaxonomyVersion: "test-v1", Revision: 1, Vector: ai.Vector}
		writer, _ := topicvectors.New("monkeys-semantic-local-20261130", foreign.model, 384, capture)
		if err = writer.Put(ctx, def); err != nil {
			t.Fatal(err)
		}
		id := topicvectors.DocumentID(def, foreign.model)
		docs = append(docs, document{foreign.name, foreign.model, id, *capture, def})
		ids = append(ids, id)
	}
	type query struct {
		Name, ExpectedFirst string
		Request             vectorFixtureCapture
		Vector              []float64
		Allowed             []string
	}
	queries := []query{}
	for _, q := range []struct {
		name    string
		vector  []float64
		allowed []string
		k       int
		want    string
	}{
		{"ai_filtered", ai.Vector, ids, 2, docs[0].ID},
		{"fashion_filtered", fashion.Vector, ids, 2, docs[1].ID},
		{"allowed_id_filter", ai.Vector, []string{docs[1].ID}, 1, docs[1].ID},
	} {
		if _, err = index.Nearest(ctx, 41, q.allowed, q.vector, q.k); err != nil {
			t.Fatal(err)
		}
		queries = append(queries, query{q.name, q.want, *capture, q.vector, q.allowed})
	}
	result := struct {
		Alias, Backing, Model string
		Mapping               vectorFixtureCapture
		Documents             []document
		Queries               []query
	}{
		"monkeys-semantic-local-20261130", "monkeys-semantic-local-20261130-000001", model, mapping, docs, queries,
	}
	encoded, _ := json.MarshalIndent(result, "", "  ")
	path := filepath.Join("..", "..", "local", "semantic-topic-model-20261130", "artifacts", "disposable-vector-fixture.json")
	if err = os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
}
