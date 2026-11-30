package topicsemantics

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
)

func candidate(id string, confidence float64) Candidate {
	return Candidate{SenseID: id, Slug: id, Label: id + " meaning", Category: "Technology", TaxonomyVersion: "v1", LegacyTopicID: 17, Confidence: confidence}
}
func TestEmbedOnceThenSelectESHitsWithoutAnotherProviderCall(t *testing.T) {
	e := &controlledEmbedder{model: testModel, vector: []float64{3, 4}}
	a := article()
	vector, fp, err := EmbedArticle(context.Background(), e, a)
	if err != nil || e.calls != 1 || math.Abs(vector.Vector[0]-.6) > 1e-12 {
		t.Fatalf("embedding: %+v %v calls=%d", vector, err, e.calls)
	}
	expected, _ := FingerprintArticle(a)
	if fp != expected {
		t.Fatal("wrong source fingerprint")
	}
	hits := []Candidate{candidate("fashion-model", .2), candidate("ai-model", .96)}
	before := append([]Candidate(nil), hits...)
	result, err := SelectCandidates(a, testModel, hits, Thresholds{MinConfidence: .8, MinMargin: .1})
	if err != nil || result.Abstained || result.SelectedSenseID != "ai-model" || result.Model != testModel || result.Fingerprint != fp || e.calls != 1 {
		t.Fatalf("selection: %+v %v calls=%d", result, err, e.calls)
	}
	if !reflect.DeepEqual(hits, before) {
		t.Fatal("selection changed caller hits")
	}
}
func TestSelectCandidatesAbstainsOnCloseTieWeakOrNoHits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		hits   []Candidate
		reason string
	}{
		{"mixed", []Candidate{candidate("ai-model", .92), candidate("fashion-model", .91)}, "ambiguous"},
		{"equal", []Candidate{candidate("fashion-model", .95), candidate("ai-model", .95)}, "ambiguous"},
		{"weak", []Candidate{candidate("ai-model", .4)}, "low_confidence"},
		{"negative-cosine", []Candidate{candidate("ai-model", -.9)}, "low_confidence"},
		{"no-hits", nil, "no_senses"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := SelectCandidates(article(), testModel, tc.hits, Thresholds{MinConfidence: .8, MinMargin: .1})
			if err != nil || !result.Abstained || result.SelectedSenseID != "" || result.Reason != tc.reason {
				t.Fatalf("%+v %v", result, err)
			}
		})
	}
}
func TestSelectCandidatesRejectsUntrustedESHitMetadataAndScores(t *testing.T) {
	for _, name := range []string{"nan", "inf", "above-one", "below-minus-one", "empty-id", "duplicate", "taxonomy", "different-topic", "empty-label", "invalid-slug"} {
		t.Run(name, func(t *testing.T) {
			hits := []Candidate{candidate("ai-model", .99)}
			switch name {
			case "nan":
				hits[0].Confidence = math.NaN()
			case "inf":
				hits[0].Confidence = math.Inf(1)
			case "above-one":
				hits[0].Confidence = 1.01
			case "below-minus-one":
				hits[0].Confidence = -1.01
			case "empty-id":
				hits[0].SenseID = ""
			case "duplicate":
				hits = append(hits, hits[0])
			case "taxonomy":
				hits = append(hits, candidate("fashion-model", .1))
				hits[1].TaxonomyVersion = "v2"
			case "different-topic":
				hits = append(hits, candidate("fashion-model", .1))
				hits[1].LegacyTopicID = 99
			case "empty-label":
				hits[0].Label = ""
			case "invalid-slug":
				hits[0].Slug = "../other"
			}
			result, err := SelectCandidates(article(), testModel, hits, Thresholds{MinConfidence: .8, MinMargin: .1})
			if !errors.Is(err, ErrInvalidInput) || !reflect.DeepEqual(result, Result{}) {
				t.Fatalf("accepted invalid hit: %+v %v", result, err)
			}
		})
	}
}
func TestExportedArticleAndSelectionGatesKeepPrivateInputOut(t *testing.T) {
	a := article()
	a.PublicEligible = false
	a.SourceID = "PRIVATE"
	a.Title = "PRIVATE"
	e := &controlledEmbedder{model: testModel, vector: []float64{1, 0}}
	vector, fp, err := EmbedArticle(context.Background(), e, a)
	if !errors.Is(err, ErrIneligible) || fp != "" || !reflect.DeepEqual(vector, Embedding{}) || e.calls != 0 || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("private embed: %+v %q %v", vector, fp, err)
	}
	result, err := SelectCandidates(a, testModel, []Candidate{candidate("ai", 1)}, Thresholds{MinConfidence: .8, MinMargin: .1})
	if !errors.Is(err, ErrIneligible) || !reflect.DeepEqual(result, Result{}) || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("private selection %+v %v", result, err)
	}
}

type errorEmbedder struct{}

func (errorEmbedder) Model() ModelSpec { return testModel }
func (errorEmbedder) Embed(context.Context, []string) ([]Embedding, error) {
	return nil, errors.New("SECRET provider error")
}
func TestPublicEntryPointsSanitizeUnknownProviderErrors(t *testing.T) {
	_, _, err := EmbedArticle(context.Background(), errorEmbedder{}, article())
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("provider error leaked: %v", err)
	}
	_, err = EmbedSenseDefinitions(context.Background(), errorEmbedder{}, []SenseDefinition{sense("ai", "AI")})
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("definition error leaked: %v", err)
	}
}
