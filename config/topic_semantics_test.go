package config

import (
	"math"
	"testing"
)

func TestTopicSemanticsDefaultsRemainDisabled(t *testing.T) {
	if err := (TopicSemantics{}).Validate(); err != nil {
		t.Fatal(err)
	}
}
func TestEnabledTopicSemanticsRequiresExplicitModelAndBounds(t *testing.T) {
	good := TopicSemantics{Enabled: true, PublicAPIURL: "https://example.test/api/v2", SigningKey: "local-test-signing-key-not-production-32", Index: "topic-senses-v1", InferenceEndpoint: "e5-v1", ModelID: "pinned-model", Dimensions: 384, MinSimilarity: .8, MinMargin: .1, IntervalSeconds: 60, BatchSize: 25}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := []func(*TopicSemantics){func(c *TopicSemantics) { c.ModelID = "" }, func(c *TopicSemantics) { c.InferenceEndpoint = "" }, func(c *TopicSemantics) { c.Dimensions = 0 }, func(c *TopicSemantics) { c.MinSimilarity = math.NaN() }, func(c *TopicSemantics) { c.MinMargin = 0 }, func(c *TopicSemantics) { c.IntervalSeconds = 1 }, func(c *TopicSemantics) { c.BatchSize = 101 }, func(c *TopicSemantics) { c.Index = "*" }, func(c *TopicSemantics) { c.SigningKey = "" }, func(c *TopicSemantics) { c.PublicAPIURL = "https://example.test/api/v1" }, func(c *TopicSemantics) { c.PublicAPIURL = "https://name:password@example.test/api/v2" }, func(c *TopicSemantics) { c.EmbeddingBaseURL = "https://example.test/not-an-origin" }}
	for _, change := range cases {
		bad := good
		change(&bad)
		if bad.Validate() == nil {
			t.Fatal("accepted invalid semantic configuration")
		}
	}
}

func TestTopicSemanticsEnvironmentBindingAndDisabledEmptyFields(t *testing.T) {
	values := map[string]string{"ENABLED": "true", "INDEX": "topic-senses-v1", "INFERENCE_ENDPOINT": "e5-v1", "MODEL_ID": "pinned-model", "DIMENSIONS": "384", "MIN_SIMILARITY": "0.8", "MIN_MARGIN": "0.1", "INTERVAL_SECONDS": "60", "BATCH_SIZE": "25", "PUBLIC_API_URL": "https://example.test/api/v2", "EMBEDDING_BASE_URL": "http://127.0.0.1:19259", "SIGNING_KEY": "unit-test-only-signing-key-length-32"}
	for key, value := range values {
		t.Setenv("TOPIC_SEMANTICS_"+key, value)
	}
	cfg, err := GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.TopicSemantics.Enabled || cfg.TopicSemantics.ModelID != "pinned-model" || cfg.TopicSemantics.Dimensions != 384 || cfg.TopicSemantics.MinSimilarity != .8 || cfg.TopicSemantics.PublicAPIURL != values["PUBLIC_API_URL"] || cfg.TopicSemantics.EmbeddingBaseURL != values["EMBEDDING_BASE_URL"] || cfg.TopicSemantics.SigningKey != values["SIGNING_KEY"] {
		t.Fatal("semantic environment fields not bound")
	}
	t.Setenv("TOPIC_SEMANTICS_ENABLED", "false")
	for _, key := range []string{"DIMENSIONS", "MIN_SIMILARITY", "MIN_MARGIN"} {
		t.Setenv("TOPIC_SEMANTICS_"+key, "")
	}
	cfg, err = GetConfig()
	if err != nil || cfg.TopicSemantics.Enabled {
		t.Fatalf("disabled empty fields: %v", err)
	}
}
