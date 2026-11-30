package topicenrichment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"

	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
)

var ErrStale = errors.New("topic enrichment source or definitions changed")
var ErrInvalid = errors.New("invalid topic enrichment configuration")

type ResolvedSense struct {
	Sense      topicregistry.Sense
	TopicLabel string
}
type Registry interface {
	Resolve(context.Context, []string) ([]ResolvedSense, error)
}
type SourceStore interface {
	TopicSemanticSourceByID(context.Context, string) (topicsemantics.SourceSnapshot, error)
	CompareAndSetTopicSemantics(context.Context, topicsemantics.SourceSnapshot, topicsemantics.Projection) error
}
type VectorStore interface {
	Put(context.Context, topicvectors.Definition) error
	Nearest(context.Context, int64, []string, []float64, int) ([]topicvectors.Hit, error)
}
type ProcessResult struct {
	Status   string
	Assigned int
}

// Processor is serialized to keep its bounded definition cache and writes coherent.
// All application data writes are delegated through the revision-CAS contract.
type Processor struct {
	gate     chan struct{}
	source   SourceStore
	registry Registry
	embed    topicsemantics.Embedder
	vectors  VectorStore
	model    topicsemantics.ModelSpec
	limits   topicsemantics.Thresholds
	profile  string
	cache    map[string]bool
}

func New(source SourceStore, registry Registry, embed topicsemantics.Embedder, vectors VectorStore, limits topicsemantics.Thresholds, profile ...string) (*Processor, error) {
	if source == nil || registry == nil || embed == nil || vectors == nil {
		return nil, ErrInvalid
	}
	namespace := ""
	if len(profile) > 1 {
		return nil, ErrInvalid
	}
	if len(profile) == 1 {
		namespace = profile[0]
		if strings.TrimSpace(namespace) == "" || len(namespace) > 512 || strings.ContainsAny(namespace, "\r\n\t") {
			return nil, ErrInvalid
		}
	}
	model := embed.Model()
	if model.ID == "" || model.Dimensions < 1 || model.Dimensions > 4096 || math.IsNaN(limits.MinConfidence) || math.IsNaN(limits.MinMargin) || limits.MinConfidence <= 0 || limits.MinConfidence > 1 || limits.MinMargin <= 0 || limits.MinMargin > 1 {
		return nil, ErrInvalid
	}
	return &Processor{profile: namespace, gate: make(chan struct{}, 1), source: source, registry: registry, embed: embed, vectors: vectors, model: model, limits: limits, cache: map[string]bool{}}, nil
}
func sorted(rows []ResolvedSense) []ResolvedSense {
	out := append([]ResolvedSense(nil), rows...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Sense.TopicID == out[j].Sense.TopicID {
			return out[i].Sense.ID < out[j].Sense.ID
		}
		return out[i].Sense.TopicID < out[j].Sense.TopicID
	})
	return out
}
func (p *Processor) registryRevision(rows []ResolvedSense) string {
	raw, _ := json.Marshal(struct {
		Model       topicsemantics.ModelSpec
		Limits      topicsemantics.Thresholds
		Profile     string
		Definitions []ResolvedSense
	}{p.model, p.limits, p.profile, sorted(rows)})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (p *Processor) Process(ctx context.Context, src topicsemantics.SourceSnapshot, dryRun bool) (ProcessResult, error) {
	select {
	case p.gate <- struct{}{}:
		defer func() { <-p.gate }()
	case <-ctx.Done():
		return ProcessResult{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return ProcessResult{}, err
	}
	if !src.PublicEligible {
		return ProcessResult{Status: "ineligible"}, nil
	}
	if p.embed.Model() != p.model {
		return ProcessResult{}, topicsemantics.ErrModelMismatch
	}
	rows, err := p.registry.Resolve(ctx, src.Tags)
	if err != nil {
		return ProcessResult{}, err
	}
	rows = sorted(rows)
	revision := p.registryRevision(rows)
	if src.Projection != nil && src.Projection.SourceRevision == src.RevisionSHA256 && src.Projection.ModelID == p.model.ID && src.Projection.RegistryRevision == revision {
		return ProcessResult{Status: "unchanged"}, nil
	}
	if len(rows) == 0 && src.Projection == nil {
		return ProcessResult{Status: "no_definitions"}, nil
	}
	if dryRun {
		return ProcessResult{Status: "would_classify"}, nil
	}
	a := topicsemantics.ArticleContext{SourceID: src.ID, Revision: src.RevisionSHA256, Title: src.Title, Summary: src.Summary, Tags: src.Tags, PublicEligible: true}
	projection := topicsemantics.Projection{SourceRevision: src.RevisionSHA256, ModelID: p.model.ID, RegistryRevision: revision, Senses: []topicsemantics.PublicSense{}}
	groups := map[int64][]ResolvedSense{}
	labels := map[string]bool{}
	for _, tag := range src.Tags {
		labels[strings.ToLower(strings.TrimSpace(tag))] = true
	}
	for _, row := range rows {
		if !row.Sense.Active || row.Sense.TopicID <= 0 || row.Sense.DefinitionVersion <= 0 || !labels[strings.ToLower(strings.TrimSpace(row.TopicLabel))] {
			return ProcessResult{}, ErrInvalid
		}
		groups[row.Sense.TopicID] = append(groups[row.Sense.TopicID], row)
	}
	if len(groups) > 32 {
		return ProcessResult{}, ErrSourceInput
	}
	if err := p.currentSource(ctx, src); err != nil {
		return ProcessResult{}, err
	}
	var article topicsemantics.Embedding
	if len(rows) > 0 {
		article, _, err = topicsemantics.EmbedArticle(ctx, p.embed, a)
		if err != nil {
			return ProcessResult{}, err
		}
	}
	ids := make([]int64, 0, len(groups))
	for id := range groups {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, topicID := range ids {
		group := groups[topicID]
		if len(group) > 1000 {
			return ProcessResult{}, ErrInvalid
		}
		version := group[0].Sense.TaxonomyVersion
		allowed := make([]string, 0, len(group))
		byID := map[string]ResolvedSense{}
		for start := 0; start < len(group); start += 16 {
			end := min(start+16, len(group))
			defs := make([]topicsemantics.SenseDefinition, 0, end-start)
			pending := []ResolvedSense{}
			for _, row := range group[start:end] {
				s := row.Sense
				if s.TaxonomyVersion != version || byID[s.ID].Sense.ID != "" {
					return ProcessResult{}, ErrInvalid
				}
				byID[s.ID] = row
				def := vectorDefinition(row, nil)
				key := topicvectors.DocumentID(def, p.model.ID)
				allowed = append(allowed, key)
				if !p.cache[key] {
					defs = append(defs, topicsemantics.SenseDefinition{ID: s.ID, Slug: s.SenseSlug, Label: s.DisplayLabel, Category: s.Category, Definition: s.Definition, TaxonomyVersion: s.TaxonomyVersion, LegacyTopicID: s.TopicID})
					pending = append(pending, row)
				}
			}
			if len(defs) > 0 {
				embedded, embedErr := topicsemantics.EmbedSenseDefinitions(ctx, p.embed, defs)
				if embedErr != nil {
					return ProcessResult{}, embedErr
				}
				for j, item := range embedded {
					def := vectorDefinition(pending[j], item.Embedding.Vector)
					if putErr := p.vectors.Put(ctx, def); putErr != nil {
						return ProcessResult{}, putErr
					}
					if len(p.cache) >= 4096 {
						p.cache = map[string]bool{}
					}
					p.cache[topicvectors.DocumentID(def, p.model.ID)] = true
				}
			}
		}
		k := min(2, len(allowed))
		hits, findErr := p.vectors.Nearest(ctx, topicID, allowed, article.Vector, k)
		if findErr != nil {
			p.cache = map[string]bool{}
			return ProcessResult{}, findErr
		}
		if len(hits) != k {
			p.cache = map[string]bool{}
			return ProcessResult{}, topicvectors.ErrUnavailable
		}
		candidates := make([]topicsemantics.Candidate, 0, len(hits))
		for _, hit := range hits {
			row, ok := byID[hit.ID]
			if !ok || topicvectors.DocumentID(vectorDefinition(row, nil), p.model.ID) != topicvectors.DocumentID(hit.Definition, p.model.ID) {
				return ProcessResult{}, topicvectors.ErrUnavailable
			}
			s := row.Sense
			candidates = append(candidates, topicsemantics.Candidate{SenseID: s.ID, Slug: s.SenseSlug, Label: s.DisplayLabel, Category: s.Category, TaxonomyVersion: s.TaxonomyVersion, LegacyTopicID: s.TopicID, Confidence: hit.Similarity})
		}
		selected, selectErr := topicsemantics.SelectCandidates(a, p.model, candidates, p.limits)
		if selectErr != nil {
			return ProcessResult{}, selectErr
		}
		if !selected.Abstained {
			row := byID[selected.SelectedSenseID]
			s := row.Sense
			projection.Senses = append(projection.Senses, topicsemantics.PublicSense{ID: s.ID, Slug: s.SenseSlug, Label: s.DisplayLabel, Category: s.Category, TopicID: s.TopicID, TopicLabel: row.TopicLabel})
		}
	}
	if p.embed.Model() != p.model {
		return ProcessResult{}, topicsemantics.ErrModelMismatch
	}
	if err = p.currentSource(ctx, src); err != nil {
		return ProcessResult{}, err
	}
	freshDefinitions, err := p.registry.Resolve(ctx, src.Tags)
	if err != nil {
		return ProcessResult{}, err
	}
	if p.registryRevision(freshDefinitions) != revision {
		return ProcessResult{}, ErrStale
	}
	if err = ctx.Err(); err != nil {
		return ProcessResult{}, err
	}
	if err = p.source.CompareAndSetTopicSemantics(ctx, src, projection); err != nil {
		return ProcessResult{}, err
	}
	return ProcessResult{Status: "updated", Assigned: len(projection.Senses)}, nil
}
func vectorDefinition(row ResolvedSense, vector []float64) topicvectors.Definition {
	s := row.Sense
	return topicvectors.Definition{ID: s.ID, TopicID: s.TopicID, Slug: s.SenseSlug, Label: s.DisplayLabel, Category: s.Category, Text: s.Definition, TaxonomyVersion: s.TaxonomyVersion, Revision: s.DefinitionVersion, Vector: vector}
}

func (p *Processor) currentSource(ctx context.Context, src topicsemantics.SourceSnapshot) error {
	current, err := p.source.TopicSemanticSourceByID(ctx, src.ID)
	if err != nil {
		return err
	}
	if !current.PublicEligible || current.ID != src.ID || current.RevisionSHA256 != src.RevisionSHA256 || current.SeqNo != src.SeqNo || current.PrimaryTerm != src.PrimaryTerm {
		return ErrStale
	}
	return nil
}
