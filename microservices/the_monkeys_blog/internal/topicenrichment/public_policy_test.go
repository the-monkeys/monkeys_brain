package topicenrichment

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
)

type policySourceFixture struct{ *catalogueFixture }

func (p policySourceFixture) TopicSemanticTransport() topicvectors.Doer { return nil }
func policyArticle(s topicsemantics.SourceSnapshot) map[string]any {
	return map[string]any{"blog_id": s.ID, "tags": []any{"model"}, "blog": map[string]any{"blocks": []any{map[string]any{"type": "paragraph", "data": map[string]any{"text": s.Title}}}}}
}
func TestCurrentAnonymousPolicyBlocksInference(t *testing.T) {
	for _, status := range []int{403, 404} {
		s := source()
		article := policyArticle(s)
		s.ContentSHA256, _ = topicsemantics.FingerprintAuthorContent(article)
		store := policySourceFixture{&catalogueFixture{sourceFixture: &sourceFixture{current: s}}}
		e := &embedFixture{}
		guarded, err := NewPublicSourcePolicy(store, "https://example.test/api/v2", roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
				t.Fatal("public check sent credentials")
			}
			if req.UserAgent() != "Monkeys-Topic-Semantics-Bot/1.0" {
				t.Fatal("background checks must identify as automated, not visitors")
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		p, _ := New(guarded, registryFixture{definitions()}, e, &vectorFixture{}, topicsemantics.Thresholds{MinConfidence: .8, MinMargin: .1})
		if _, err = p.Process(context.Background(), s, false); err == nil || e.calls != 0 || store.writes != 0 {
			t.Fatalf("status=%d calls=%d writes=%d err=%v", status, e.calls, store.writes, err)
		}
	}
}
func TestPublicPolicyChecksExactCurrentAuthoredBody(t *testing.T) {
	for _, changed := range []bool{false, true} {
		s := source()
		body := policyArticle(s)
		s.ContentSHA256, _ = topicsemantics.FingerprintAuthorContent(body)
		if changed {
			body["blog"].(map[string]any)["blocks"].([]any)[0].(map[string]any)["data"].(map[string]any)["text"] = "changed"
		}
		payload, _ := json.Marshal(body)
		store := policySourceFixture{&catalogueFixture{sourceFixture: &sourceFixture{current: s}}}
		guarded, _ := NewPublicSourcePolicy(store, "https://example.test/api/v2", roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/api/v2/blog/article1" {
				t.Fatal(req.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
		}))
		current, err := guarded.TopicSemanticSourceByID(context.Background(), s.ID)
		if changed {
			if !errors.Is(err, ErrStale) {
				t.Fatal("changed body accepted")
			}
		} else if err != nil || !current.PublicEligible {
			t.Fatal(err)
		}
	}
}
func TestPublicPolicyOutageDoesNotMeanPrivateOrEmpty(t *testing.T) {
	s := source()
	body := policyArticle(s)
	s.ContentSHA256, _ = topicsemantics.FingerprintAuthorContent(body)
	store := policySourceFixture{&catalogueFixture{sourceFixture: &sourceFixture{current: s}}}
	guarded, _ := NewPublicSourcePolicy(store, "https://example.test/api/v2", roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	}))
	if _, err := guarded.TopicSemanticSourceByID(context.Background(), s.ID); !errors.Is(err, ErrPolicyUnavailable) {
		t.Fatal(err)
	}
}
