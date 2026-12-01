package topicenrichment

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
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

// Match gateway applyRating: encoding/json omits false protobuf bools inside
// content_rating, while the map's root is_nsfw remains explicitly false.
func gatewayPolicyArticle(t *testing.T, s topicsemantics.SourceSnapshot) map[string]any {
	t.Helper()
	body := policyArticle(s)
	access := &pb.Access{Target: &pb.Target{Kind: "blog", Id: s.ID}, Revision: 1, ScanStatus: "unknown"}
	body["content_rating"] = access
	body["is_nsfw"] = access.IsNsfw
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := topicsemantics.ParseArticleJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := parsed["content_rating"].(map[string]any)["is_nsfw"]; exists {
		t.Fatal("fixture must exercise the real protobuf omitted-false wire shape")
	}
	return parsed
}

func TestPublicPolicyAcceptsOmittedFalseGatewayRating(t *testing.T) {
	s := source()
	body := gatewayPolicyArticle(t, s)
	s.ContentSHA256, _ = topicsemantics.FingerprintAuthorContent(body)
	payload, _ := json.Marshal(body)
	store := policySourceFixture{&catalogueFixture{sourceFixture: &sourceFixture{current: s}}}
	guarded, _ := NewPublicSourcePolicy(store, "https://example.test/api/v2", roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Fatal("public check sent credentials")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
	}))
	current, err := guarded.TopicSemanticSourceByID(context.Background(), s.ID)
	if err != nil || !current.PublicEligible {
		t.Fatalf("valid gateway safe decision rejected: eligible=%t err=%v", current.PublicEligible, err)
	}
}

func TestPublicPolicyRejectsUnknownOrConflictingGatewayRatings(t *testing.T) {
	cases := []struct {
		name   string
		change func(map[string]any, map[string]any)
	}{
		{"missing root decision", func(b, r map[string]any) { delete(b, "is_nsfw") }},
		{"null root decision", func(b, r map[string]any) { b["is_nsfw"] = nil }},
		{"malformed root decision", func(b, r map[string]any) { b["is_nsfw"] = "false" }},
		{"root NSFW", func(b, r map[string]any) { b["is_nsfw"] = true }},
		{"nested NSFW", func(b, r map[string]any) { r["is_nsfw"] = true }},
		{"malformed nested decision", func(b, r map[string]any) { r["is_nsfw"] = "false" }},
		{"null nested decision", func(b, r map[string]any) { r["is_nsfw"] = nil }},
		{"unknown empty rating", func(b, r map[string]any) { b["content_rating"] = map[string]any{} }},
		{"missing target", func(b, r map[string]any) { delete(r, "target") }},
		{"wrong target", func(b, r map[string]any) { r["target"] = map[string]any{"kind": "blog", "id": "another"} }},
		{"wrong kind", func(b, r map[string]any) { r["target"] = map[string]any{"kind": "group", "id": b["blog_id"]} }},
		{"missing revision", func(b, r map[string]any) { delete(r, "revision") }},
		{"zero revision", func(b, r map[string]any) { r["revision"] = 0 }},
		{"fractional revision", func(b, r map[string]any) { r["revision"] = 1.5 }},
		{"missing scan status", func(b, r map[string]any) { delete(r, "scan_status") }},
		{"unrecognized scan status", func(b, r map[string]any) { r["scan_status"] = "not-a-policy-state" }},
		{"NSFW scan status", func(b, r map[string]any) { r["scan_status"] = "nsfw" }},
		{"unavailable scan", func(b, r map[string]any) { r["scan_status"] = "unavailable" }},
		{"failed scan", func(b, r map[string]any) { r["scan_status"] = "failed" }},
		{"malformed scan", func(b, r map[string]any) { r["scan_status"] = false }},
		{"denial reason", func(b, r map[string]any) { r["reason"] = "reveal_required" }},
		{"reveal permission", func(b, r map[string]any) { r["can_reveal"] = true }},
		{"null reveal permission", func(b, r map[string]any) { r["can_reveal"] = nil }},
		{"null revealed", func(b, r map[string]any) { r["revealed"] = nil }},
		{"null reason", func(b, r map[string]any) { r["reason"] = nil }},
		{"revealed NSFW", func(b, r map[string]any) { r["revealed"] = true }},
		{"unavailable rating", func(b, r map[string]any) { r["moderation_unavailable"] = true }},
		{"unavailable content", func(b, r map[string]any) { b["content_unavailable"] = true }},
		{"private audience", func(b, r map[string]any) { b["audience"] = "group_only" }},
		{"private group", func(b, r map[string]any) { b["group_visibility"] = "private" }},
		{"draft", func(b, r map[string]any) { b["is_draft"] = true }},
		{"crawler projection", func(b, r map[string]any) { b["seo_crawler"] = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := source()
			body := gatewayPolicyArticle(t, s)
			tc.change(body, body["content_rating"].(map[string]any))
			s.ContentSHA256, _ = topicsemantics.FingerprintAuthorContent(body)
			raw, _ := json.Marshal(body)
			store := policySourceFixture{&catalogueFixture{sourceFixture: &sourceFixture{current: s}}}
			guarded, _ := NewPublicSourcePolicy(store, "https://example.test/api/v2", roundTripperFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
			}))
			embed := &embedFixture{}
			processor, _ := New(guarded, registryFixture{definitions()}, embed, &vectorFixture{}, topicsemantics.Thresholds{MinConfidence: .8, MinMargin: .1})
			if _, err := processor.Process(context.Background(), s, false); err == nil || embed.calls != 0 || store.writes != 0 {
				t.Fatalf("unsafe gateway response accepted: calls=%d writes=%d err=%v", embed.calls, store.writes, err)
			}
		})
	}
}
