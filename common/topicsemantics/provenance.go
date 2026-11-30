package topicsemantics

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

const projectionSignatureDomain = "monkeys.topic-semantics.provenance.v1\x00"
const projectionSignaturePrefix = "v1."
const projectionCanonicalMaxBytes = 63 << 10

// SignProjection authenticates bounded server-derived discovery data for one
// article. The key is supplied by trusted server configuration, never metadata.
// It replaces any incoming Signature, excludes that field from canonical JSON,
// and copies the assignment slice rather than retaining a mutable caller alias.
func SignProjection(articleID string, p Projection, key []byte) (Projection, error) {
	if len(key) < 32 {
		return Projection{}, ErrInvalidInput
	}
	payload, ok := projectionProvenancePayload(articleID, p)
	if !ok {
		return Projection{}, ErrInvalidInput
	}
	p.Signature = projectionSignaturePrefix + hex.EncodeToString(projectionMAC(articleID, payload, key))
	p.Senses = append([]PublicSense{}, p.Senses...)
	return p, nil
}

// VerifyProjection fails closed for legacy unsigned data, malformed payloads,
// other articles, missing/weak keys, and keys retired by rotation. No key is
// cached and no input/key/upstream diagnostic appears in an error or log.
func VerifyProjection(articleID string, p Projection, key []byte) bool {
	if len(key) < 32 || len(p.Signature) != len(projectionSignaturePrefix)+sha256.Size*2 || !strings.HasPrefix(p.Signature, projectionSignaturePrefix) {
		return false
	}
	signature, err := hex.DecodeString(p.Signature[len(projectionSignaturePrefix):])
	if err != nil || hex.EncodeToString(signature) != p.Signature[len(projectionSignaturePrefix):] {
		return false
	}
	payload, ok := projectionProvenancePayload(articleID, p)
	if !ok {
		return false
	}
	return hmac.Equal(signature, projectionMAC(articleID, payload, key))
}
func projectionMAC(articleID string, payload, key []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(projectionSignatureDomain))
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(articleID)))
	mac.Write(length[:])
	mac.Write([]byte(articleID))
	mac.Write(payload)
	return mac.Sum(nil)
}
func projectionText(s string, limit int) bool {
	if len(s) > 4*limit || !utf8.ValidString(s) || strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > limit {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func projectionProvenancePayload(articleID string, p Projection) ([]byte, bool) {
	if !stableID.MatchString(articleID) || len(p.SourceRevision) != 64 || strings.Trim(p.SourceRevision, "0123456789abcdef") != "" || !projectionText(p.ModelID, 256) || !projectionText(p.RegistryRevision, 256) || p.Senses == nil || len(p.Senses) > 32 {
		return nil, false
	}
	ids := map[string]bool{}
	tuples := map[struct {
		topic int64
		slug  string
	}]bool{}
	topics := map[int64]string{}
	for _, sense := range p.Senses {
		if !stableID.MatchString(sense.ID) || len(sense.Slug) > 80 || !slugID.MatchString(sense.Slug) || !projectionText(sense.Label, 160) || !projectionText(sense.Category, 100) || sense.TopicID <= 0 || sense.TopicID > math.MaxInt32 || !projectionText(sense.TopicLabel, 160) || ids[sense.ID] {
			return nil, false
		}
		tuple := struct {
			topic int64
			slug  string
		}{sense.TopicID, sense.Slug}
		if tuples[tuple] {
			return nil, false
		}
		if label, exists := topics[sense.TopicID]; exists && label != sense.TopicLabel {
			return nil, false
		}
		ids[sense.ID] = true
		tuples[tuple] = true
		topics[sense.TopicID] = sense.TopicLabel
	}
	// Struct field order and ordered assignments form canonical encoding/json
	// bytes. Signature is omitted even when the input carries a forged value.
	p.Signature = ""
	data, err := json.Marshal(p)
	if err != nil || len(data) > projectionCanonicalMaxBytes {
		return nil, false
	}
	return data, true
}
