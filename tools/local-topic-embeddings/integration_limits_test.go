package localembeddings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

type limitCapture struct {
	Input    []string
	Status   int
	Requests int
}

func (c *limitCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	c.Requests++
	if r.Method == http.MethodPost {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body.Close()
		clone := r.Clone(r.Context())
		clone.Body = io.NopCloser(bytes.NewReader(raw))
		r = clone
		var request struct {
			Input []string `json:"input"`
		}
		if err = json.Unmarshal(raw, &request); err != nil {
			return nil, err
		}
		c.Input = request.Input
	}
	response, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && r.Method == http.MethodPost {
		c.Status = response.StatusCode
	}
	return response, err
}

func TestNativeCoreLimitAssessment(t *testing.T) {
	base := os.Getenv("MONKEYS_LOCAL_EMBEDDINGS_TEST_URL")
	if base == "" {
		t.Skip("explicit local helper opt-in required")
	}
	address, err := url.Parse(base)
	if err != nil || address.Scheme != "http" || address.Host != "127.0.0.1:19259" || address.Path != "" || address.RawQuery != "" || address.User != nil {
		t.Fatal("only the known local helper is allowed")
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
	capture := &limitCapture{}
	provider, err := topicsemantics.NewESInference(topicsemantics.ESConfig{
		Enabled: true, BaseURL: base, EndpointID: "monkeys-local-e5", Transport: capture,
		Model:   topicsemantics.ModelSpec{ID: lock.Repository + "@" + lock.Revision + "+" + lock.Preprocessing, Dimensions: lock.Dimensions},
		Timeout: 5 * time.Second, MaxBatch: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	type observation struct {
		Name         string   `json:"name"`
		Input        []string `json:"synthetic_inference_input"`
		HTTPStatus   int      `json:"http_status"`
		Requests     int      `json:"requests"`
		InvalidInput bool     `json:"invalid_input"`
	}
	report := []observation{}
	for _, tc := range []struct {
		name, title, summary string
		invalid              bool
	}{
		{"short", "Short title", strings.Repeat("word ", 40), false},
		{"220_word_summary", "Short title", strings.Repeat("word ", 220), false},
		{"230_word_summary", "Short title", strings.Repeat("word ", 230), true},
		{"300_word_summary", "Short title", strings.Repeat("word ", 300), true},
		{"paragraph_fallback_120_words", strings.Repeat("word ", 120), strings.Repeat("word ", 120), true},
		{"rich_paragraph_30_words", "Short title", strings.Repeat("<b>word</b> ", 30), true},
		{"core_byte_bound", "Short title", strings.Repeat("x", 8193), true},
	} {
		*capture = limitCapture{}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		embedding, fp, err := topicsemantics.EmbedArticle(ctx, provider, topicsemantics.ArticleContext{
			SourceID: "synthetic-assessment", Revision: "synthetic-revision", Title: tc.title, Summary: tc.summary, Tags: []string{"model"}, PublicEligible: true,
		})
		cancel()
		if tc.invalid {
			if !errors.Is(err, topicsemantics.ErrInvalidInput) || fp != "" || len(embedding.Vector) != 0 {
				t.Fatalf("%s: invalid source returned data or wrong error: %v", tc.name, err)
			}
		} else if err != nil || fp == "" || len(embedding.Vector) != 384 {
			t.Fatalf("%s: valid input failed: %v", tc.name, err)
		}
		report = append(report, observation{tc.name, capture.Input, capture.Status, capture.Requests, errors.Is(err, topicsemantics.ErrInvalidInput)})
	}
	*capture = limitCapture{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := topicsemantics.EmbedSenseDefinitions(ctx, provider, []topicsemantics.SenseDefinition{
		{ID: "short-sense", Slug: "short-sense", Label: "Language models", Category: "Computing", Definition: "Neural networks trained on text.", TaxonomyVersion: "v1", LegacyTopicID: 1},
		{ID: "long-sense", Slug: "long-sense", Label: "Language models", Category: "Computing", Definition: strings.Repeat("word ", 300), TaxonomyVersion: "v1", LegacyTopicID: 1},
	})
	if !errors.Is(err, topicsemantics.ErrInvalidInput) || len(result) != 0 || capture.Status != 413 {
		t.Fatalf("oversized sense did not reject whole batch: %v status=%d", err, capture.Status)
	}
	report = append(report, observation{"mixed_definition_batch", capture.Input, capture.Status, capture.Requests, true})
	path := filepath.Join("..", "..", "local", "semantic-topic-model-20261130", "artifacts", "native-core-limit-inputs.json")
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
}
