package topicsemantics

import (
	"context"
	"errors"
	"testing"
)

type driftingEmbedder struct{ model ModelSpec }

func (e *driftingEmbedder) Model() ModelSpec { return e.model }
func (e *driftingEmbedder) Embed(_ context.Context, in []string) ([]Embedding, error) {
	e.model.ID = "reconfigured-model"
	out := make([]Embedding, len(in))
	for i := range in {
		out[i] = Embedding{Model: e.model, Vector: []float64{1, 0}}
	}
	return out, nil
}
func TestProviderCannotChangeModelDuringClassificationOrDefinitionEmbedding(t *testing.T) {
	e := &driftingEmbedder{model: testModel}
	_, err := Classify(context.Background(), e, article(), []EmbeddedSense{embedded(t, sense("ai", "AI"), []float64{1, 0})}, Thresholds{MinConfidence: .8, MinMargin: .1})
	if !errors.Is(err, ErrModelMismatch) {
		t.Fatalf("classification accepted model drift: %v", err)
	}
	e = &driftingEmbedder{model: testModel}
	_, err = EmbedSenseDefinitions(context.Background(), e, []SenseDefinition{sense("ai", "AI")})
	if !errors.Is(err, ErrModelMismatch) {
		t.Fatalf("definition embedding accepted model drift: %v", err)
	}
}
