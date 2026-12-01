package topicsemantics

import "testing"

func TestContentFingerprintIncludesUnknownEditorBlocksAndExactTags(t *testing.T) {
	value := map[string]any{"blog": map[string]any{"blocks": []any{map[string]any{"type": "custom", "data": map[string]any{"payload": "original"}}}}, "tags": []any{"Model"}}
	before, err := FingerprintAuthorContent(value)
	if err != nil {
		t.Fatal(err)
	}
	value["content_rating"] = map[string]any{"is_nsfw": false}
	same, err := FingerprintAuthorContent(value)
	if err != nil || before != same {
		t.Fatal("policy envelope changed authored fingerprint")
	}
	value["blog"].(map[string]any)["blocks"].([]any)[0].(map[string]any)["data"].(map[string]any)["payload"] = "changed"
	changed, err := FingerprintAuthorContent(value)
	if err != nil || changed == before {
		t.Fatal("unknown authored content omitted")
	}
}
func TestArticleJSONRejectsDuplicateIdentityKeys(t *testing.T) {
	if _, err := ParseArticleJSON([]byte(`{"blog_id":"a","blog_id":"b"}`)); err == nil {
		t.Fatal("duplicate identity accepted")
	}
}
