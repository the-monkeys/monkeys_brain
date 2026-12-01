package topicenrichment

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	pb "github.com/the-monkeys/the_monkeys/apis/serviceconn/gateway_moderation/pb"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

var ErrPolicyUnavailable = errors.New("current anonymous article policy unavailable")

// PublicSourcePolicy checks the application's ordinary anonymous read path. It
// sends no viewer credential or crawler proof and never follows redirects.
type PublicSourcePolicy struct {
	Source
	base   *url.URL
	client *http.Client
}

func NewPublicSourcePolicy(source Source, base string, transport http.RoundTripper) (*PublicSourcePolicy, error) {
	u, err := url.Parse(base)
	if err != nil || source == nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.TrimRight(u.Path, "/") != "/api/v2" {
		return nil, ErrInvalid
	}
	if transport == nil {
		transport = http.DefaultTransport
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return &PublicSourcePolicy{Source: source, base: u, client: &http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func deniedSnapshot(s topicsemantics.SourceSnapshot) topicsemantics.SourceSnapshot {
	return topicsemantics.SourceSnapshot{ID: s.ID, RevisionSHA256: s.RevisionSHA256, SeqNo: s.SeqNo, PrimaryTerm: s.PrimaryTerm}
}
func (p *PublicSourcePolicy) TopicSemanticSourceByID(ctx context.Context, id string) (topicsemantics.SourceSnapshot, error) {
	source, err := p.Source.TopicSemanticSourceByID(ctx, id)
	if err != nil || !source.PublicEligible {
		return source, err
	}
	if source.ContentSHA256 == "" {
		return topicsemantics.SourceSnapshot{}, ErrPolicyUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	endpoint := *p.base
	endpoint.Path += "/blog/" + url.PathEscape(id)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return topicsemantics.SourceSnapshot{}, ErrInvalid
	}
	// Existing gateway/activity bot detection keeps this maintenance traffic
	// separate from human readership. This grants no crawler privileges.
	request.Header.Set("User-Agent", "Monkeys-Topic-Semantics-Bot/1.0")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Cache-Control", "no-store")
	response, err := p.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return topicsemantics.SourceSnapshot{}, ctx.Err()
		}
		return topicsemantics.SourceSnapshot{}, ErrPolicyUnavailable
	}
	if response == nil || response.Body == nil {
		return topicsemantics.SourceSnapshot{}, ErrPolicyUnavailable
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case 401, 403, 404:
		return deniedSnapshot(source), nil
	}
	if response.StatusCode != 200 {
		return topicsemantics.SourceSnapshot{}, ErrPolicyUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (4<<20)+1))
	if ctx.Err() != nil {
		return topicsemantics.SourceSnapshot{}, ctx.Err()
	}
	if err != nil {
		return topicsemantics.SourceSnapshot{}, ErrPolicyUnavailable
	}
	if len(body) > 4<<20 {
		return topicsemantics.SourceSnapshot{}, ErrSourceInput
	}
	article, err := topicsemantics.ParseArticleJSON(body)
	if err != nil || article["blog_id"] != id {
		return topicsemantics.SourceSnapshot{}, ErrPolicyUnavailable
	}
	allowed, known := anonymousArticleAllowed(article)
	if !known {
		return topicsemantics.SourceSnapshot{}, ErrPolicyUnavailable
	}
	if !allowed {
		return deniedSnapshot(source), nil
	}
	fingerprint, err := topicsemantics.FingerprintAuthorContent(article)
	if err != nil {
		return topicsemantics.SourceSnapshot{}, ErrSourceInput
	}
	if fingerprint != source.ContentSHA256 {
		return topicsemantics.SourceSnapshot{}, ErrStale
	}
	return source, nil
}
func anonymousArticleAllowed(article map[string]any) (bool, bool) {
	for _, key := range []string{"unavailable", "moderation_unavailable"} {
		if raw, ok := article[key]; ok {
			flag, valid := raw.(bool)
			if !valid || flag {
				return false, false
			}
		}
	}
	if raw, exists := article["content_rating"]; exists {
		rating, valid := raw.(map[string]any)
		if !valid || rating == nil {
			return false, false
		}
		for _, key := range []string{"unavailable", "moderation_unavailable"} {
			if raw, ok := rating[key]; ok {
				flag, valid := raw.(bool)
				if !valid || flag {
					return false, false
				}
			}
		}
		for _, key := range []string{"reason", "scan_status"} {
			if raw, ok := rating[key]; ok {
				text, valid := raw.(string)
				if !valid {
					return false, false
				}
				switch strings.ToLower(strings.TrimSpace(text)) {
				case "unavailable", "error", "failed", "moderation_unavailable":
					return false, false
				}
			}
		}
		flag, valid := rating["is_nsfw"].(bool)
		if !valid {
			// applyRating writes an explicit root false, but pb.Access omits its
			// nested false. Accept only that verified gateway wire shape.
			if _, present := rating["is_nsfw"]; present || !gatewayOmittedSafeRating(article, rating) {
				return false, false
			}
		}
		if flag {
			return false, true
		}
	}
	for _, key := range []string{"content_unavailable", "is_private", "is_draft", "is_archived", "is_scheduled", "is_deleted", "is_nsfw", "nsfw", "seo_crawler"} {
		if raw, ok := article[key]; ok {
			flag, valid := raw.(bool)
			if !valid {
				return false, false
			}
			if flag {
				return false, true
			}
		}
	}
	if raw, ok := article["is_public"]; ok {
		flag, valid := raw.(bool)
		if !valid {
			return false, false
		}
		if !flag {
			return false, true
		}
	}
	for _, key := range []string{"audience", "Audience", "group_visibility", "visibility"} {
		if raw, ok := article[key]; ok {
			scope, valid := raw.(string)
			if !valid {
				return false, false
			}
			if scope != "" && scope != "public" {
				return false, true
			}
		}
	}
	return true, true
}

// The gateway's default "unknown" scan status is not an unknown access decision:
// its moderation store has evaluated author/staff/scanner/legacy/media flags and
// applyRating explicitly writes their aggregate decision to root is_nsfw.
func gatewayOmittedSafeRating(article, rating map[string]any) bool {
	rootNSFW, explicit := article["is_nsfw"].(bool)
	id, validID := article["blog_id"].(string)
	if !explicit || rootNSFW || !validID || id == "" {
		return false
	}
	// encoding/json otherwise treats null protobuf scalars as their zero value.
	for _, value := range rating {
		if value == nil {
			return false
		}
	}
	raw, err := json.Marshal(rating)
	if err != nil {
		return false
	}
	var access pb.Access
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&access) != nil {
		return false
	}
	return access.Target != nil && access.Target.Kind == "blog" && access.Target.Id == id &&
		access.Revision > 0 && access.ScanStatus == "unknown" && !access.IsNsfw &&
		!access.CanReveal && !access.Revealed && access.Reason == ""
}
