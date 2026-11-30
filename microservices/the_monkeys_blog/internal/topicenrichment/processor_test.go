package topicenrichment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/the-monkeys/the_monkeys/common/topicregistry"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
	"github.com/the-monkeys/the_monkeys/common/topicvectors"
)

type registryFixture struct{ rows []ResolvedSense }

func (r registryFixture) Resolve(context.Context, []string) ([]ResolvedSense, error) {
	return r.rows, nil
}

type sourceFixture struct {
	current topicsemantics.SourceSnapshot
	writes  int
	saved   topicsemantics.Projection
}

func (s *sourceFixture) TopicSemanticSourceByID(context.Context, string) (topicsemantics.SourceSnapshot, error) {
	return s.current, nil
}
func (s *sourceFixture) CompareAndSetTopicSemantics(_ context.Context, _ topicsemantics.SourceSnapshot, p topicsemantics.Projection) error {
	s.writes++
	s.saved = p
	return nil
}

type embedFixture struct {
	calls int
	err   error
}

func (e *embedFixture) Model() topicsemantics.ModelSpec {
	return topicsemantics.ModelSpec{ID: "controlled-test-model@1", Dimensions: 2}
}
func (e *embedFixture) Embed(_ context.Context, input []string) ([]topicsemantics.Embedding, error) {
	e.calls++
	if e.err != nil {
		return nil, e.err
	}
	out := make([]topicsemantics.Embedding, len(input))
	for j, s := range input {
		v := []float64{1, 0}
		if strings.Contains(s, "Fashion") || strings.Contains(s, "runway") {
			v = []float64{0, 1}
		}
		out[j] = topicsemantics.Embedding{Model: e.Model(), Vector: v}
	}
	return out, nil
}

type vectorFixture struct {
	rows    map[string]topicvectors.Definition
	puts    int
	missing bool
}

func (v *vectorFixture) Put(_ context.Context, d topicvectors.Definition) error {
	v.puts++
	if v.rows == nil {
		v.rows = map[string]topicvectors.Definition{}
	}
	v.rows[topicvectors.DocumentID(d, "controlled-test-model@1")] = d
	return nil
}
func (v *vectorFixture) Nearest(_ context.Context, _ int64, ids []string, query []float64, k int) ([]topicvectors.Hit, error) {
	if v.missing {
		return nil, nil
	}

	hits := []topicvectors.Hit{}
	for _, id := range ids {
		d, exists := v.rows[id]
		if !exists {
			continue
		}
		score := d.Vector[0]*query[0] + d.Vector[1]*query[1]
		hits = append(hits, topicvectors.Hit{Definition: d, Similarity: score})
	}
	return hits, nil
}
func definitions() []ResolvedSense {
	return []ResolvedSense{
		{Sense: topicregistry.Sense{ID: "sense-ai", TopicID: 7, SenseSlug: "ai-model", DisplayLabel: "AI model", Category: "Technology", Definition: "Machine learning models", TaxonomyVersion: "v1", Active: true, DefinitionVersion: 1}, TopicLabel: "model"},
		{Sense: topicregistry.Sense{ID: "sense-fashion", TopicID: 7, SenseSlug: "fashion-model", DisplayLabel: "Fashion model", Category: "Fashion", Definition: "Fashion models and runway", TaxonomyVersion: "v1", Active: true, DefinitionVersion: 1}, TopicLabel: "model"},
	}
}
func source() topicsemantics.SourceSnapshot {
	return topicsemantics.SourceSnapshot{ID: "article1", RevisionSHA256: "revision1", Title: "Training a machine learning model", Summary: "A practical guide", Tags: []string{"model"}, SeqNo: 2, PrimaryTerm: 1, PublicEligible: true}
}
func processor(t *testing.T, store *sourceFixture, embed *embedFixture, vectors *vectorFixture) *Processor {
	t.Helper()
	p, err := New(store, registryFixture{definitions()}, embed, vectors, topicsemantics.Thresholds{MinConfidence: .8, MinMargin: .1})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func TestClassifiesTwoMeaningsUsingControlledEmbeddings(t *testing.T) {
	for _, tc := range []struct{ title, want string }{{"Training a machine learning model", "ai-model"}, {"A runway career", "fashion-model"}} {
		s := source()
		s.Title = tc.title
		store := &sourceFixture{current: s}
		e := &embedFixture{}
		v := &vectorFixture{}
		result, err := processor(t, store, e, v).Process(context.Background(), s, false)
		if err != nil || result.Status != "updated" || store.writes != 1 || len(store.saved.Senses) != 1 || store.saved.Senses[0].Slug != tc.want {
			t.Fatalf("%+v %+v %v", result, store.saved, err)
		}
		if s.Title != tc.title || s.Tags[0] != "model" {
			t.Fatal("author content mutated")
		}
	}
}
func TestDryRunAndPrivateSourcesNeverInvokeModelOrWrite(t *testing.T) {
	for _, private := range []bool{false, true} {
		s := source()
		s.PublicEligible = !private
		store := &sourceFixture{current: s}
		e := &embedFixture{}
		v := &vectorFixture{}
		_, err := processor(t, store, e, v).Process(context.Background(), s, !private)
		if err != nil || e.calls != 0 || store.writes != 0 || v.puts != 0 {
			t.Fatalf("private=%v calls=%d writes=%d err=%v", private, e.calls, store.writes, err)
		}
	}
}
func TestStaleSourceAndProviderOutagePreserveData(t *testing.T) {
	for _, outage := range []bool{false, true} {
		s := source()
		current := s
		current.RevisionSHA256 = "changed"
		store := &sourceFixture{current: current}
		e := &embedFixture{}
		if outage {
			e.err = topicsemantics.ErrUnavailable
		}
		_, err := processor(t, store, e, &vectorFixture{}).Process(context.Background(), s, false)
		if err == nil || store.writes != 0 {
			t.Fatalf("outage=%v writes=%d err=%v", outage, store.writes, err)
		}
	}
}
func TestVerifiedProjectionSkipsRepeatedInference(t *testing.T) {
	s := source()
	store := &sourceFixture{current: s}
	e := &embedFixture{}
	v := &vectorFixture{}
	p := processor(t, store, e, v)
	if _, err := p.Process(context.Background(), s, false); err != nil {
		t.Fatal(err)
	}
	calls := e.calls
	s.Projection = &store.saved
	result, err := p.Process(context.Background(), s, false)
	if err != nil || result.Status != "unchanged" || e.calls != calls || store.writes != 1 {
		t.Fatalf("%+v calls=%d %v", result, e.calls, err)
	}
}
func TestCanceledOperationHasNoSideEffects(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := source()
	store := &sourceFixture{current: s}
	e := &embedFixture{}
	_, err := processor(t, store, e, &vectorFixture{}).Process(ctx, s, false)
	if !errors.Is(err, context.Canceled) || e.calls != 0 || store.writes != 0 {
		t.Fatal(err)
	}
}

func TestMissingDefinitionVectorsAreRebuiltBeforeRetry(t *testing.T) {
	s := source()
	store := &sourceFixture{current: s}
	e := &embedFixture{}
	v := &vectorFixture{missing: true}
	p := processor(t, store, e, v)
	if _, err := p.Process(context.Background(), s, false); err == nil {
		t.Fatal("missing vectors accepted")
	}
	first := v.puts
	v.missing = false
	v.rows = nil
	if _, err := p.Process(context.Background(), s, false); err != nil || v.puts <= first {
		t.Fatalf("not rebuilt: puts=%d err=%v", v.puts, err)
	}
}

func TestListedPublicButCurrentlyPrivateNeverCallsInference(t *testing.T) {
	s := source()
	current := s
	current.PublicEligible = false
	store := &sourceFixture{current: current}
	e := &embedFixture{}
	_, err := processor(t, store, e, &vectorFixture{}).Process(context.Background(), s, false)
	if err == nil || e.calls != 0 || store.writes != 0 {
		t.Fatalf("private text reached inference: calls=%d writes=%d err=%v", e.calls, store.writes, err)
	}
}

func TestOversizedTopicAssignmentSetSkipsWithoutModelCalls(t *testing.T) {
	s := source()
	s.Tags = nil
	rows := []ResolvedSense{}
	for n := 0; n < 33; n++ {
		row := definitions()[0]
		row.Sense.ID = fmt.Sprintf("sense-%d", n)
		row.Sense.TopicID = int64(n + 1)
		row.TopicLabel = fmt.Sprintf("topic %d", n)
		s.Tags = append(s.Tags, row.TopicLabel)
		rows = append(rows, row)
	}
	store := &sourceFixture{current: s}
	e := &embedFixture{}
	p, err := New(store, registryFixture{rows}, e, &vectorFixture{}, topicsemantics.Thresholds{MinConfidence: .8, MinMargin: .1})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Process(context.Background(), s, false)
	if !errors.Is(err, ErrSourceInput) || e.calls != 0 || store.writes != 0 {
		t.Fatalf("calls=%d writes=%d err=%v", e.calls, store.writes, err)
	}
}

type blockingEmbed struct {
	once    sync.Once
	entered chan struct{}
}

func (e *blockingEmbed) Model() topicsemantics.ModelSpec {
	return topicsemantics.ModelSpec{ID: "controlled-test-model@1", Dimensions: 2}
}
func (e *blockingEmbed) Embed(ctx context.Context, _ []string) ([]topicsemantics.Embedding, error) {
	e.once.Do(func() { close(e.entered) })
	<-ctx.Done()
	return nil, ctx.Err()
}
func TestQueuedCancellationDoesNotWaitForOtherModelCalls(t *testing.T) {
	for _, useRunner := range []bool{false, true} {
		s := source()
		store := &catalogueFixture{sourceFixture: &sourceFixture{current: s}, items: []topicsemantics.SourceSnapshot{s}}
		e := &blockingEmbed{entered: make(chan struct{})}
		p, err := New(store, registryFixture{definitions()}, e, &vectorFixture{}, topicsemantics.Thresholds{MinConfidence: .8, MinMargin: .1})
		if err != nil {
			t.Fatal(err)
		}
		runner, _ := NewRunner(store, p, 1)
		invoke := func(ctx context.Context) error {
			if useRunner {
				_, err := runner.RunOnce(ctx, false)
				return err
			}
			_, err := p.Process(ctx, s, false)
			return err
		}
		firstCtx, cancelFirst := context.WithCancel(context.Background())
		defer cancelFirst()
		firstDone := make(chan error, 1)
		go func() { firstDone <- invoke(firstCtx) }()
		select {
		case <-e.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("first operation did not enter model")
		}
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		secondDone := make(chan error, 1)
		go func() { secondDone <- invoke(canceled) }()
		select {
		case err := <-secondDone:
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("canceled work remained queued")
		}
		cancelFirst()
		select {
		case <-firstDone:
		case <-time.After(2 * time.Second):
			t.Fatal("first operation leaked")
		}
	}
}
func TestChangedIndexEndpointProfileInvalidatesOldProjection(t *testing.T) {
	s := source()
	store := &sourceFixture{current: s}
	e := &embedFixture{}
	v := &vectorFixture{}
	p := processor(t, store, e, v)
	if _, err := p.Process(context.Background(), s, false); err != nil {
		t.Fatal(err)
	}
	s.Projection = &store.saved
	next, err := New(store, registryFixture{definitions()}, e, v, topicsemantics.Thresholds{MinConfidence: .8, MinMargin: .1}, "new-index/new-endpoint")
	if err != nil {
		t.Fatal(err)
	}
	result, err := next.Process(context.Background(), s, false)
	if err != nil || result.Status != "updated" || store.writes != 2 {
		t.Fatalf("%+v %v", result, err)
	}
}
