package topicsemantics

import "testing"

func TestAuthorInputCannotForgeDiscoveryMetadata(t *testing.T) {
	blocks := []any{map[string]any{"type": "custom", "data": map[string]any{"topic_semantics": "authored text", "unchanged": "yes"}}}
	input := map[string]any{"blog_id": "stable", "owner_account_id": "author", "tags": []string{"model"}, "blog": map[string]any{"blocks": blocks}, "custom_legacy": true, "topic_semantics": map[string]any{"source_revision": "forged"}, "topic_senses": []any{map[string]any{"id": "forged"}}}
	clean := SanitizeAuthorInput(input)
	if _, exists := clean["topic_semantics"]; exists {
		t.Fatal("client can forge private metadata")
	}
	if _, exists := clean["topic_senses"]; exists {
		t.Fatal("client can forge public assignments")
	}
	if input["topic_semantics"] == nil || input["topic_senses"] == nil {
		t.Fatal("caller map changed")
	}
	if clean["blog_id"] != "stable" || clean["owner_account_id"] != "author" || clean["custom_legacy"] != true || clean["blog"].(map[string]any)["blocks"].([]any)[0].(map[string]any)["data"].(map[string]any)["topic_semantics"] != "authored text" {
		t.Fatal("authored fields changed")
	}
}
