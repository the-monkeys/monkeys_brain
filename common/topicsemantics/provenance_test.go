package topicsemantics

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var provenanceTestKey = []byte("local-test-only-provenance-key-0001")
var provenanceRotatedKey = []byte("local-test-only-provenance-key-0002")

func provenanceFixture() Projection {
	return Projection{SourceRevision: strings.Repeat("a", 64), ModelID: "test-model", RegistryRevision: "test-registry", Senses: []PublicSense{{ID: "sense-1", Slug: "graph-theory", Label: "Graph theory", Category: "Mathematics", TopicID: 41, TopicLabel: "Graphs"}}}
}
func TestProjectionProvenanceCanonicalDomainAndArticleBinding(t *testing.T) {
	original := provenanceFixture()
	original.Signature = "client-controlled-signature-must-be-excluded"
	signed, err := SignProjection("post1", original, provenanceTestKey)
	if err != nil || !VerifyProjection("post1", signed, provenanceTestKey) {
		t.Fatalf("server provenance failed: %v", err)
	}
	if original.Signature != "client-controlled-signature-must-be-excluded" {
		t.Fatal("signer mutated the input")
	}
	// Independently authored canonical wire fixture catches omitted fields,
	// accidental signature inclusion, wrong domain, and ambiguous ID framing.
	payload := []byte(`{"source_revision":"` + strings.Repeat("a", 64) + `","model_id":"test-model","registry_revision":"test-registry","senses":[{"id":"sense-1","slug":"graph-theory","label":"Graph theory","category":"Mathematics","topic_id":41,"topic_label":"Graphs"}]}`)
	mac := hmac.New(sha256.New, provenanceTestKey)
	mac.Write([]byte("monkeys.topic-semantics.provenance.v1\x00"))
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len("post1")))
	mac.Write(length[:])
	mac.Write([]byte("post1"))
	mac.Write(payload)
	if signed.Signature != "v1."+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("signature did not bind the canonical domain/article/projection payload")
	}
	again, err := SignProjection("post1", signed, provenanceTestKey)
	if err != nil || again.Signature != signed.Signature {
		t.Fatal("signature was not excluded from deterministic signing")
	}
	if VerifyProjection("post2", signed, provenanceTestKey) || VerifyProjection("post1", signed, provenanceRotatedKey) {
		t.Fatal("signature replayed across article/key boundaries")
	}
	// Returned data must not alias the caller's mutable assignment slice.
	original.Senses[0].Label = "Caller changed its own buffer"
	if !VerifyProjection("post1", signed, provenanceTestKey) {
		t.Fatal("signer retained a mutable input alias")
	}
}
func TestProjectionProvenanceTamperAndRotation(t *testing.T) {
	signed, err := SignProjection("post1", provenanceFixture(), provenanceTestKey)
	if err != nil {
		t.Fatal(err)
	}
	edits := map[string]func(*Projection){
		"source":              func(p *Projection) { p.SourceRevision = strings.Repeat("b", 64) },
		"model":               func(p *Projection) { p.ModelID = "different-model" },
		"registry":            func(p *Projection) { p.RegistryRevision = "different-registry" },
		"sense id":            func(p *Projection) { p.Senses[0].ID = "different-id" },
		"slug":                func(p *Projection) { p.Senses[0].Slug = "different-slug" },
		"label":               func(p *Projection) { p.Senses[0].Label = "Different label" },
		"category":            func(p *Projection) { p.Senses[0].Category = "Different category" },
		"topic id":            func(p *Projection) { p.Senses[0].TopicID = 42 },
		"topic label":         func(p *Projection) { p.Senses[0].TopicLabel = "Different topic" },
		"unsigned":            func(p *Projection) { p.Signature = "" },
		"signature":           func(p *Projection) { p.Signature = "v1." + strings.Repeat("0", 64) },
		"malformed signature": func(p *Projection) { p.Signature = "v1." + strings.Repeat("x", 64) },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			p := signed
			p.Senses = append([]PublicSense{}, signed.Senses...)
			edit(&p)
			if VerifyProjection("post1", p, provenanceTestKey) {
				t.Fatal("tampered projection accepted")
			}
		})
	}
	rotated, err := SignProjection("post1", signed, provenanceRotatedKey)
	if err != nil || !VerifyProjection("post1", rotated, provenanceRotatedKey) || VerifyProjection("post1", rotated, provenanceTestKey) || VerifyProjection("post1", signed, provenanceRotatedKey) {
		t.Fatal("key rotation did not require a fresh signature")
	}
	for _, key := range [][]byte{nil, []byte(""), []byte(strings.Repeat("x", 31))} {
		if _, err := SignProjection("post1", signed, key); !errors.Is(err, ErrInvalidInput) || VerifyProjection("post1", signed, key) {
			t.Fatal("weak/missing signing key accepted")
		}
	}
}
func TestProjectionProvenanceRejectsInvalidAndUnboundedPayload(t *testing.T) {
	cases := map[string]func(*Projection){
		"source":               func(p *Projection) { p.SourceRevision = "not-a-sha256" },
		"model":                func(p *Projection) { p.ModelID = "" },
		"registry":             func(p *Projection) { p.RegistryRevision = "" },
		"nil assignments":      func(p *Projection) { p.Senses = nil },
		"too many assignments": func(p *Projection) { p.Senses = make([]PublicSense, 33) },
		"huge Unicode label":   func(p *Projection) { p.Senses[0].Label = strings.Repeat("界", 161) },
		"huge topic label":     func(p *Projection) { p.Senses[0].TopicLabel = strings.Repeat("𠮷", 161) },
		"invalid Unicode":      func(p *Projection) { p.Senses[0].Label = string([]byte{255}) },
		"duplicate assignment": func(p *Projection) { p.Senses = append(p.Senses, p.Senses[0]) },
		"missing topic":        func(p *Projection) { p.Senses[0].TopicID = 0 },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			p := provenanceFixture()
			edit(&p)
			if _, err := SignProjection("post1", p, provenanceTestKey); !errors.Is(err, ErrInvalidInput) {
				t.Fatal("invalid projection was signed")
			}
			if VerifyProjection("post1", p, provenanceTestKey) {
				t.Fatal("invalid projection verified")
			}
		})
	}
	p := provenanceFixture()
	p.Senses = []PublicSense{}
	signed, err := SignProjection("post1", p, provenanceTestKey)
	if err != nil || !VerifyProjection("post1", signed, provenanceTestKey) {
		t.Fatal("valid signed abstention rejected")
	}
	for _, id := range []string{"", "../other", strings.Repeat("x", 129)} {
		if _, err := SignProjection(id, p, provenanceTestKey); !errors.Is(err, ErrInvalidInput) {
			t.Fatal("invalid article ID accepted")
		}
	}
	data, err := json.Marshal(signed)
	if err != nil || !strings.Contains(string(data), `"signature":"v1.`) {
		t.Fatal("signature missing from stored projection JSON")
	}
}

func TestProjectionProvenanceMinimumKeyAndCanonicalByteLimit(t *testing.T) {
	minimum := []byte("local-test-only-32-byte-key-0001")
	if len(minimum) != 32 {
		t.Fatal("minimum-key fixture length changed")
	}
	signed, err := SignProjection("post1", provenanceFixture(), minimum)
	if err != nil || !VerifyProjection("post1", signed, minimum) {
		t.Fatal("32-byte minimum key rejected")
	}
	large := provenanceFixture()
	base := large.Senses[0]
	large.Senses = []PublicSense{}
	large.ModelID = strings.Repeat("𠮷", 256)
	large.RegistryRevision = strings.Repeat("𠮷", 256)
	for i := 0; i < 32; i++ {
		s := base
		// Keep IDs valid ASCII across all 32 entries.
		s.ID = "id-" + strings.Repeat("x", 120) + string("0123456789abcdef"[i/16]) + string("0123456789abcdef"[i%16])
		s.Slug = "slug-" + strings.Repeat("x", 72) + string("0123456789abcdef"[i/16]) + string("0123456789abcdef"[i%16])
		s.TopicID = int64(i + 1)
		s.Label = strings.Repeat("𠮷", 160)
		s.Category = strings.Repeat("𠮷", 100)
		s.TopicLabel = strings.Repeat("𠮷", 160)
		large.Senses = append(large.Senses, s)
	}
	if _, err := SignProjection("post1", large, minimum); !errors.Is(err, ErrInvalidInput) {
		t.Fatal("oversized canonical payload signed")
	}
}
