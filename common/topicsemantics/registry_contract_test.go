package topicsemantics

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/the-monkeys/the_monkeys/common/topicregistry"
)

func mapRegistryDefinition(d topicregistry.Definition) SenseDefinition {
	return SenseDefinition{ID: "d3901e47-836d-4aec-b304-399921d520d5", LegacyTopicID: d.TopicID, Slug: d.SenseSlug, Label: d.DisplayLabel, Category: d.Category, Definition: d.Definition, TaxonomyVersion: d.TaxonomyVersion}
}
func TestRegistryMultilineUnicodeDefinitionEmbedsWithoutRewriting(t *testing.T) {
	d := topicregistry.Definition{TopicID: 17, SenseSlug: "ai-language-model", DisplayLabel: "भाषा मॉडल", Category: "प्रौद्योगिकी", Definition: "Language model architecture.\n\tभाषा मॉडल का संदर्भ और उपयोग।", TaxonomyVersion: "v1", Active: true}
	original := d.Definition
	e := &controlledEmbedder{model: testModel, vector: []float64{1, 0}}
	got, err := EmbedSenseDefinitions(context.Background(), e, []SenseDefinition{mapRegistryDefinition(d)})
	if err != nil || len(got) != 1 || got[0].Sense.Definition != original || d.Definition != original || e.calls != 1 {
		t.Fatalf("registry/core contract mismatch: %+v %v calls=%d", got, err, e.calls)
	}
}
func TestDefinitionBoundIsUTF8BytesAndOnlyIntentionalControlsAllowed(t *testing.T) {
	for _, text := range []string{"first\rsecond", "first\x00second", strings.Repeat("界", 1366)} {
		e := &controlledEmbedder{model: testModel, vector: []float64{1, 0}}
		d := sense("ai-model", "AI language models")
		d.Definition = text
		_, err := EmbedSenseDefinitions(context.Background(), e, []SenseDefinition{d})
		if !errors.Is(err, ErrInvalidInput) || e.calls != 0 {
			t.Fatalf("accepted forbidden/oversized definition: %v calls=%d", err, e.calls)
		}
	}
	d := sense("ai-model", "AI language models")
	d.Definition = strings.Repeat("界", 1364) + "\n\tXY"
	e := &controlledEmbedder{model: testModel, vector: []float64{1, 0}}
	if len(d.Definition) != 4096 {
		t.Fatal("bad boundary fixture")
	}
	if _, err := EmbedSenseDefinitions(context.Background(), e, []SenseDefinition{d}); err != nil {
		t.Fatalf("rejected exact UTF8 byte boundary: %v", err)
	}
}
