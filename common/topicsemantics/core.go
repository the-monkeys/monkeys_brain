// Package topicsemantics proposes revision-bound discovery senses. It has no
// persistence, publishing hooks, author-label mutation, or authentication policy.
// Callers must establish current public eligibility before setting PublicEligible.
package topicsemantics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxInputBytes = 8192
	MaxBatch      = 64
	MaxSenses     = 4096
)

type ErrorKind string

const (
	Disabled        ErrorKind = "disabled"
	Unavailable     ErrorKind = "unavailable"
	InvalidInput    ErrorKind = "invalid_input"
	InvalidResponse ErrorKind = "invalid_response"
	ModelMismatch   ErrorKind = "model_mismatch"
	InvalidVector   ErrorKind = "invalid_vector"
	Ineligible      ErrorKind = "ineligible"
)

// Error deliberately excludes request text, identities, URLs, credentials and
// upstream bodies. Only cancellation/deadline causes survive unwrapping.
type Error struct {
	Kind  ErrorKind
	cause error
}

func (e *Error) Error() string { return "topic semantics: " + string(e.Kind) }
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && e.Kind == other.Kind
}
func (e *Error) Unwrap() error { return e.cause }

var (
	ErrDisabled        = &Error{Kind: Disabled}
	ErrUnavailable     = &Error{Kind: Unavailable}
	ErrInvalidInput    = &Error{Kind: InvalidInput}
	ErrInvalidResponse = &Error{Kind: InvalidResponse}
	ErrModelMismatch   = &Error{Kind: ModelMismatch}
	ErrInvalidVector   = &Error{Kind: InvalidVector}
	ErrIneligible      = &Error{Kind: Ineligible}
)

func failure(kind ErrorKind, cause error) error {
	e := &Error{Kind: kind}
	if errors.Is(cause, context.Canceled) {
		e.cause = context.Canceled
	} else if errors.Is(cause, context.DeadlineExceeded) {
		e.cause = context.DeadlineExceeded
	}
	return e
}

type SenseDefinition struct {
	ID, Slug, Label, Category, Definition, TaxonomyVersion string
	LegacyTopicID                                          int64
}
type ModelSpec struct {
	ID         string
	Dimensions int
}
type ArticleContext struct {
	SourceID, Revision, Title, Summary string
	Tags                               []string
	PublicEligible                     bool
}
type Embedding struct {
	Model  ModelSpec
	Vector []float64
}
type EmbeddedSense struct {
	Sense       SenseDefinition
	Fingerprint string
	Embedding   Embedding
}
type Embedder interface {
	Model() ModelSpec
	Embed(context.Context, []string) ([]Embedding, error)
}
type Thresholds struct{ MinConfidence, MinMargin float64 }
type Candidate struct {
	SenseID, Slug, Label, Category, TaxonomyVersion string
	LegacyTopicID                                   int64
	// Confidence accepts raw cosine [-1,1]; selection returns max(0,cosine), not a calibrated probability.
	Confidence float64
}
type Result struct {
	SourceID, Fingerprint string
	Model                 ModelSpec
	Candidates            []Candidate
	SelectedSenseID       string
	Abstained             bool
	Reason                string
}

var stableID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$")
var slugID = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")

func textOK(s string, max int, required bool) bool {
	if !utf8.ValidString(s) || len(s) > max || (required && strings.TrimSpace(s) == "") {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func modelOK(m ModelSpec) bool {
	return textOK(m.ID, 256, true) && m.Dimensions > 0 && m.Dimensions <= 4096
}

// Definition paragraphs may contain intentional newlines and tabs, matching
// the registry contract; other control characters remain forbidden.
func definitionTextOK(s string) bool {
	if !utf8.ValidString(s) || len(s) > 4096 || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return false
		}
	}
	return true
}
func senseOK(s SenseDefinition) bool {
	return stableID.MatchString(s.ID) && len(s.Slug) <= 96 && slugID.MatchString(s.Slug) &&
		textOK(s.Label, 640, true) && textOK(s.Category, 640, true) && definitionTextOK(s.Definition) &&
		textOK(s.TaxonomyVersion, 128, true) && s.LegacyTopicID >= 0
}
func canonicalArticle(a ArticleContext) (ArticleContext, error) {
	if !a.PublicEligible {
		return ArticleContext{}, ErrIneligible
	}
	if !textOK(a.SourceID, 256, true) || !textOK(a.Revision, 256, true) ||
		!textOK(a.Title, MaxInputBytes, false) || !textOK(a.Summary, MaxInputBytes, false) ||
		strings.TrimSpace(a.Title+a.Summary) == "" || len(a.Tags) > 64 {
		return ArticleContext{}, ErrInvalidInput
	}
	tags := make([]string, 0, len(a.Tags))
	seen := make(map[string]bool, len(a.Tags))
	for _, tag := range a.Tags {
		if !textOK(tag, 640, true) {
			return ArticleContext{}, ErrInvalidInput
		}
		if !seen[tag] {
			tags = append(tags, tag)
			seen[tag] = true
		}
	}
	sort.Strings(tags)
	a.Tags = tags
	if len(articleText(a)) > MaxInputBytes {
		return ArticleContext{}, ErrInvalidInput
	}
	return a, nil
}
func digest(v any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// FingerprintArticle is a SHA-256 revision identity, never an embedding. It
// includes exact authored text and a sorted set of exact tags without rewriting.
func FingerprintArticle(a ArticleContext) (string, error) {
	a, err := canonicalArticle(a)
	if err != nil {
		return "", err
	}
	return digest(struct {
		Version int
		Article ArticleContext
	}{1, a}), nil
}
func FingerprintSense(s SenseDefinition) (string, error) {
	if !senseOK(s) {
		return "", ErrInvalidInput
	}
	return digest(struct {
		Version int
		Sense   SenseDefinition
	}{1, s}), nil
}
func articleText(a ArticleContext) string {
	raw, _ := json.Marshal(struct {
		Title, Summary string
		Tags           []string
	}{a.Title, a.Summary, a.Tags})
	return string(raw)
}
func senseText(s SenseDefinition) string {
	raw, _ := json.Marshal(struct{ Label, Description, Category string }{s.Label, s.Definition, s.Category})
	return string(raw)
}

// NormalizeVector uses scaling to avoid overflow/underflow on finite inputs.
// It returns a fresh unit vector and rejects every zero/nonfinite component set.
func NormalizeVector(v []float64, dimensions int) ([]float64, error) {
	if dimensions <= 0 || dimensions > 4096 || len(v) != dimensions {
		return nil, ErrInvalidVector
	}
	scale := 0.0
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, ErrInvalidVector
		}
		scale = math.Max(scale, math.Abs(x))
	}
	if scale == 0 {
		return nil, ErrInvalidVector
	}
	sum := 0.0
	for _, x := range v {
		x /= scale
		sum += x * x
	}
	norm := math.Sqrt(sum)
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = (x / scale) / norm
	}
	return out, nil
}
func checkedEmbedding(e Embedding, m ModelSpec) (Embedding, error) {
	if e.Model != m || !modelOK(m) {
		return Embedding{}, ErrModelMismatch
	}
	v, err := NormalizeVector(e.Vector, m.Dimensions)
	if err != nil {
		return Embedding{}, err
	}
	return Embedding{Model: m, Vector: v}, nil
}

// safeProviderError preserves only this package's typed failures and context
// causes. Arbitrary provider errors may contain source text or credentials.
func safeProviderError(err error) error {
	var known *Error
	if errors.As(err, &known) {
		switch known.Kind {
		case Disabled, Unavailable, InvalidInput, InvalidResponse, ModelMismatch, InvalidVector, Ineligible:
			return failure(known.Kind, err)
		}
	}
	return failure(Unavailable, err)
}
func embedPinned(ctx context.Context, e Embedder, input []string, pin ModelSpec) ([]Embedding, error) {
	if err := ctx.Err(); err != nil {
		return nil, failure(Unavailable, err)
	}
	if e.Model() != pin {
		return nil, ErrModelMismatch
	}
	vectors, err := e.Embed(ctx, input)
	if err != nil {
		return nil, safeProviderError(err)
	}
	if err := ctx.Err(); err != nil {
		return nil, failure(Unavailable, err)
	}
	if e.Model() != pin {
		return nil, ErrModelMismatch
	}
	return vectors, nil
}

// EmbedArticle performs one embedding call, after checking public eligibility.
// Source IDs and revisions are fingerprint inputs but never inference inputs.
// The eligibility flag is the caller's authorization decision, not a stored
// permission grant; persist/serve only after checking it and the revision again.
func EmbedArticle(ctx context.Context, e Embedder, a ArticleContext) (Embedding, string, error) {
	a, err := canonicalArticle(a)
	if err != nil {
		return Embedding{}, "", err
	}
	if e == nil {
		return Embedding{}, "", ErrDisabled
	}
	pin := e.Model()
	if !modelOK(pin) {
		return Embedding{}, "", ErrInvalidInput
	}
	vectors, err := embedPinned(ctx, e, []string{articleText(a)}, pin)
	if err != nil {
		return Embedding{}, "", err
	}
	if len(vectors) != 1 {
		return Embedding{}, "", ErrInvalidResponse
	}
	vector, err := checkedEmbedding(vectors[0], pin)
	if err != nil {
		return Embedding{}, "", err
	}
	fp, _ := FingerprintArticle(a)
	return vector, fp, nil
}

// EmbedSenseDefinitions embeds one bounded batch. Callers persist/cache results
// keyed by definition fingerprint AND model identity and chunk larger registries.
func EmbedSenseDefinitions(ctx context.Context, e Embedder, defs []SenseDefinition) ([]EmbeddedSense, error) {
	if e == nil {
		return nil, ErrDisabled
	}
	if err := ctx.Err(); err != nil {
		return nil, failure(Unavailable, err)
	}
	pin := e.Model()
	if !modelOK(pin) || len(defs) == 0 || len(defs) > MaxBatch {
		return nil, ErrInvalidInput
	}
	in := make([]string, len(defs))
	fps := make([]string, len(defs))
	seen := make(map[string]bool)
	version := defs[0].TaxonomyVersion
	for i, s := range defs {
		fp, err := FingerprintSense(s)
		if err != nil || seen[s.ID] || s.TaxonomyVersion != version {
			return nil, ErrInvalidInput
		}
		seen[s.ID] = true
		fps[i] = fp
		in[i] = senseText(s)
	}
	vectors, err := embedPinned(ctx, e, in, pin)
	if err != nil {
		return nil, err
	}
	if len(vectors) != len(defs) {
		return nil, ErrInvalidResponse
	}
	out := make([]EmbeddedSense, len(defs))
	for i, v := range vectors {
		v, err = checkedEmbedding(v, pin)
		if err != nil {
			return nil, err
		}
		out[i] = EmbeddedSense{Sense: defs[i], Fingerprint: fps[i], Embedding: v}
	}
	return out, nil
}
func limitsOK(limits Thresholds) bool {
	return !math.IsNaN(limits.MinConfidence) && !math.IsNaN(limits.MinMargin) &&
		limits.MinConfidence > 0 && limits.MinConfidence <= 1 && limits.MinMargin > 0 && limits.MinMargin <= 1
}

// SelectCandidates makes no provider, database or network call. Input confidence
// is raw cosine similarity in [-1,1] (not ES's shifted score); output clips
// negative similarity to zero. It accepts one legacy-topic scope and one
// taxonomy release. The caller must already filter active/current definition IDs,
// exact definition revisions, model identity and article eligibility/revision;
// this pure function cannot establish database freshness or model quality.
func SelectCandidates(a ArticleContext, model ModelSpec, candidates []Candidate, limits Thresholds) (Result, error) {
	a, err := canonicalArticle(a)
	if err != nil {
		return Result{}, err
	}
	if !modelOK(model) || !limitsOK(limits) || len(candidates) > MaxSenses {
		return Result{}, ErrInvalidInput
	}
	fp, _ := FingerprintArticle(a)
	result := Result{SourceID: a.SourceID, Fingerprint: fp, Model: model, Abstained: true}
	if len(candidates) == 0 {
		result.Reason = "no_senses"
		return result, nil
	}
	seen := make(map[string]bool)
	version := candidates[0].TaxonomyVersion
	topicID := candidates[0].LegacyTopicID
	for _, candidate := range candidates {
		if !stableID.MatchString(candidate.SenseID) || seen[candidate.SenseID] ||
			!slugID.MatchString(candidate.Slug) || len(candidate.Slug) > 96 ||
			!textOK(candidate.Label, 640, true) || !textOK(candidate.Category, 640, true) ||
			!textOK(candidate.TaxonomyVersion, 128, true) || candidate.TaxonomyVersion != version ||
			candidate.LegacyTopicID < 0 || candidate.LegacyTopicID != topicID ||
			math.IsNaN(candidate.Confidence) || math.IsInf(candidate.Confidence, 0) ||
			candidate.Confidence < -1 || candidate.Confidence > 1 {
			return Result{}, ErrInvalidInput
		}
		seen[candidate.SenseID] = true
		candidate.Confidence = math.Max(0, candidate.Confidence)
		result.Candidates = append(result.Candidates, candidate)
	}
	sort.Slice(result.Candidates, func(i, j int) bool {
		if result.Candidates[i].Confidence == result.Candidates[j].Confidence {
			return result.Candidates[i].SenseID < result.Candidates[j].SenseID
		}
		return result.Candidates[i].Confidence > result.Candidates[j].Confidence
	})
	top := result.Candidates[0].Confidence
	second := 0.0
	if len(result.Candidates) > 1 {
		second = result.Candidates[1].Confidence
	}
	switch {
	case top < limits.MinConfidence:
		result.Reason = "low_confidence"
	case top-second < limits.MinMargin:
		result.Reason = "ambiguous"
	default:
		result.Abstained = false
		result.SelectedSenseID = result.Candidates[0].SenseID
	}
	if len(result.Candidates) > 10 {
		result.Candidates = result.Candidates[:10]
	}
	return result, nil
}

// Classify embeds the article once and ranks already-embedded definitions using
// the same selector as the ES kNN integration. It never mutates author topics.
func Classify(ctx context.Context, e Embedder, a ArticleContext, senses []EmbeddedSense, limits Thresholds) (Result, error) {
	a, err := canonicalArticle(a)
	if err != nil {
		return Result{}, err
	}
	if e == nil {
		return Result{}, ErrDisabled
	}
	if err := ctx.Err(); err != nil {
		return Result{}, failure(Unavailable, err)
	}
	pin := e.Model()
	if !modelOK(pin) || !limitsOK(limits) || len(senses) > MaxSenses {
		return Result{}, ErrInvalidInput
	}
	normalized := make([]Embedding, len(senses))
	candidates := make([]Candidate, len(senses))
	for i, s := range senses {
		if err := ctx.Err(); err != nil {
			return Result{}, failure(Unavailable, err)
		}
		current, err := FingerprintSense(s.Sense)
		if err != nil || current != s.Fingerprint {
			return Result{}, ErrInvalidInput
		}
		normalized[i], err = checkedEmbedding(s.Embedding, pin)
		if err != nil {
			return Result{}, err
		}
		d := s.Sense
		candidates[i] = Candidate{SenseID: d.ID, Slug: d.Slug, Label: d.Label, Category: d.Category, TaxonomyVersion: d.TaxonomyVersion, LegacyTopicID: d.LegacyTopicID}
	}
	preflight, err := SelectCandidates(a, pin, candidates, limits)
	if err != nil {
		return Result{}, err
	}
	if len(senses) == 0 {
		return preflight, nil
	}
	if e.Model() != pin {
		return Result{}, ErrModelMismatch
	}
	vector, _, err := EmbedArticle(ctx, e, a)
	if err != nil {
		return Result{}, err
	}
	if vector.Model != pin {
		return Result{}, ErrModelMismatch
	}
	for i := range senses {
		similarity := 0.0
		for j, x := range vector.Vector {
			similarity += x * normalized[i].Vector[j]
		}
		candidates[i].Confidence = math.Max(-1, math.Min(1, similarity))
	}
	return SelectCandidates(a, pin, candidates, limits)
}
