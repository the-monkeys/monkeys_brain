package database

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

// This exact field set is shared by enrichment and partial metadata readers.
// The whole blocks array is required, including blocks unknown to this server.
// Derived AI/editorial/semantic metadata deliberately does not enter the digest.
var topicSemanticSourceFields = []string{
	"blog_id", "blog.blocks", "tags", "content_type", "audience", "Audience", "group_id", "group_slug", "GroupSlug", "group_visibility", "visibility",
	"is_private", "is_public", "is_draft", "is_archived", "is_scheduled", "is_deleted", "deleted_at", "status", "published_time",
	"is_nsfw", "nsfw", "unavailable", "moderation_unavailable", "content_rating",
	"topic_semantics",
}

const topicSemanticMaxSenses = 32
const topicSemanticSigningEnv = "TOPIC_SEMANTICS_SIGNING_KEY"

var topicSemanticSlug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var topicSemanticID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var topicSemanticDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func topicSemanticText(s string, maxRunes int) bool {
	if !utf8.ValidString(s) || strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > maxRunes {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func validTopicProjection(p TopicSemanticProjection) bool {
	if !topicSemanticDigest.MatchString(p.SourceRevision) || !topicSemanticText(p.ModelID, 256) || !topicSemanticText(p.RegistryRevision, 256) || len(p.Senses) > topicSemanticMaxSenses || p.Senses == nil {
		return false
	}
	ids := map[string]bool{}
	tuples := map[string]bool{}
	topics := map[int64]string{}
	for _, s := range p.Senses {
		if !topicSemanticID.MatchString(s.ID) || len(s.Slug) > 80 || !topicSemanticSlug.MatchString(s.Slug) || !topicSemanticText(s.Label, 160) || !topicSemanticText(s.Category, 100) || s.TopicID <= 0 || s.TopicID > math.MaxInt32 || !topicSemanticText(s.TopicLabel, 160) || ids[s.ID] {
			return false
		}
		tuple := strings.Join([]string{s.Slug, strconv.FormatInt(s.TopicID, 10)}, ":")
		if tuples[tuple] {
			return false
		}
		tuples[tuple] = true
		ids[s.ID] = true
		if label, ok := topics[s.TopicID]; ok && label != s.TopicLabel {
			return false
		}
		topics[s.TopicID] = s.TopicLabel
	}
	return true
}

func topicSemanticPublic(src map[string]any) bool {
	if src == nil {
		return false
	}
	// Missing legacy root flags retain the established public/non-draft defaults;
	// a present malformed flag never becomes a false/default value.
	for _, field := range []string{"is_private", "is_draft", "is_archived", "is_scheduled", "is_deleted", "is_nsfw", "nsfw", "unavailable", "moderation_unavailable"} {
		if value, ok := src[field]; ok {
			flag, valid := value.(bool)
			if !valid || flag {
				return false
			}
		}
	}
	if value, ok := src["is_public"]; ok {
		flag, valid := value.(bool)
		if !valid || !flag {
			return false
		}
	}
	for _, field := range []string{"audience", "Audience", "group_visibility", "visibility"} {
		if value, ok := src[field]; ok {
			scope, valid := value.(string)
			if !valid || strings.TrimSpace(scope) != "" && scope != "public" {
				return false
			}
		}
	}
	if value, ok := src["status"]; ok {
		status, valid := value.(string)
		if !valid || !strings.EqualFold(status, "published") {
			return false
		}
	}
	if value, ok := src["deleted_at"]; ok && value != nil && value != "" {
		return false
	}
	if value, ok := src["published_time"]; ok {
		text, valid := value.(string)
		if !valid {
			return false
		}
		if text != "" {
			at, err := time.Parse(time.RFC3339Nano, text)
			if err != nil || at.After(time.Now()) {
				return false
			}
		}
	}
	if raw, ok := src["content_rating"]; ok {
		rating, valid := raw.(map[string]any)
		if !valid || rating == nil {
			return false
		}
		safe, valid := rating["is_nsfw"].(bool)
		if !valid || safe {
			return false
		}
		for _, key := range []string{"unavailable", "moderation_unavailable"} {
			if raw, ok := rating[key]; ok {
				flag, valid := raw.(bool)
				if !valid || flag {
					return false
				}
			}
		}
		for _, key := range []string{"reason", "scan_status"} {
			if raw, ok := rating[key]; ok {
				text, valid := raw.(string)
				if !valid {
					return false
				}
				switch strings.ToLower(strings.TrimSpace(text)) {
				case "unavailable", "error", "failed", "moderation_unavailable", "not_found", "forbidden":
					return false
				}
			}
		}
	}
	return true
}

func topicSemanticRevision(src map[string]any) (string, bool) {
	blog, ok := src["blog"].(map[string]any)
	if !ok {
		return "", false
	}
	blocks, ok := blog["blocks"].([]any)
	if !ok || blocks == nil {
		return "", false
	}
	context := map[string]any{"blog.blocks": blocks}
	for _, field := range topicSemanticSourceFields {
		if field == "topic_semantics" || field == "blog.blocks" {
			continue
		}
		if value, present := src[field]; present {
			context[field] = value
		}
	}
	if !topicSemanticJSONSafe(context, 0) {
		return "", false
	}
	payload, err := json.Marshal(context)
	if err != nil || len(payload) > 2<<20 {
		return "", false
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), true
}
func currentTopicProjection(src map[string]any) *TopicSemanticProjection {
	raw, ok := src["topic_semantics"]
	if !ok || !topicSemanticPublic(src) {
		return nil
	}
	revision, ok := topicSemanticRevision(src)
	if !ok {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil || len(data) > 64<<10 {
		return nil
	}
	var p TopicSemanticProjection
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&p) != nil || !validTopicProjection(p) || p.SourceRevision != revision {
		return nil
	}
	articleID, ok := src["blog_id"].(string)
	if !ok || !topicsemantics.VerifyProjection(articleID, p, []byte(os.Getenv(topicSemanticSigningEnv))) {
		return nil
	}
	return &p
}
func addTopicSemanticMetadata(dst, src map[string]any) {
	delete(dst, "topic_senses")
	if p := currentTopicProjection(src); p != nil {
		dst["topic_senses"] = p.Senses
	}
}

func topicSemanticSourceFromHit(id string, seq, term int64, src map[string]any) (TopicSemanticSource, error) {
	result := TopicSemanticSource{ID: id, SeqNo: seq, PrimaryTerm: term}
	sourceID, ok := src["blog_id"].(string)
	if !topicSemanticID.MatchString(id) || !ok || sourceID != id || seq < 0 || term <= 0 {
		return TopicSemanticSource{}, ErrTopicSemanticUnavailable
	}
	if !topicSemanticPublic(src) {
		return result, nil
	}
	contentHash, contentErr := topicsemantics.FingerprintAuthorContent(src)
	if contentErr != nil {
		return result, nil
	}
	result.ContentSHA256 = contentHash
	revision, ok := topicSemanticRevision(src)
	if !ok {
		// This row has a valid identity/CAS lease but unsupported authored data.
		// Keep a redacted ineligible placeholder so the catalogue can advance.
		return result, nil
	}
	// Reuse the catalog's authored-title/first-paragraph selection. This performs
	// no model/provider work and never mutates source blocks or tags.
	metadata := publicCatalogMetadata(src)
	result.Title, _ = metadata["title"].(string)
	result.Summary, _ = metadata["first_paragraph"].(string)
	result.Tags = []string{}
	if raw, present := src["tags"]; present {
		tags, ok := raw.([]any)
		if !ok || len(tags) > 64 {
			return TopicSemanticSource{ID: id, SeqNo: seq, PrimaryTerm: term}, nil
		}
		for _, raw := range tags {
			tag, ok := raw.(string)
			if !ok || !topicSemanticText(tag, 160) {
				return TopicSemanticSource{ID: id, SeqNo: seq, PrimaryTerm: term}, nil
			}
			result.Tags = append(result.Tags, tag)
		}
	}
	result.RevisionSHA256 = revision
	result.PublicEligible = true
	result.Projection = currentTopicProjection(src)
	return result, nil
}

// Legacy metadata readers use float64. Values at/above the exact integer range
// cannot certify a current full-source fingerprint; omit labels instead of
// mistaking two distinct authored numbers for the same revision.
func topicSemanticJSONSafe(v any, depth int) bool {
	if depth > 64 {
		return false
	}
	switch value := v.(type) {
	case float64:
		return !math.IsNaN(value) && !math.IsInf(value, 0) && math.Abs(value) < 1<<53
	case float32:
		return !math.IsNaN(float64(value)) && !math.IsInf(float64(value), 0) && math.Abs(float64(value)) < 1<<24
	case map[string]any:
		for _, item := range value {
			if !topicSemanticJSONSafe(item, depth+1) {
				return false
			}
		}
	case []any:
		for _, item := range value {
			if !topicSemanticJSONSafe(item, depth+1) {
				return false
			}
		}
	}
	return true
}
