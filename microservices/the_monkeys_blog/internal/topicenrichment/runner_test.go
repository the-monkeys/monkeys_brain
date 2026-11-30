package topicenrichment

import (
	"context"
	"testing"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

type catalogueFixture struct {
	*sourceFixture
	items  []topicsemantics.SourceSnapshot
	broken bool
	calls  []int
}

func (c *catalogueFixture) ListTopicSemanticSources(_ context.Context, limit, offset int) ([]topicsemantics.SourceSnapshot, int, error) {
	c.calls = append(c.calls, offset)
	if c.broken {
		return nil, 3, nil
	}
	end := min(offset+limit, len(c.items))
	if offset >= len(c.items) {
		return nil, len(c.items), nil
	}
	return c.items[offset:end], len(c.items), nil
}
func TestRunnerWalksAndWrapsDryRunCatalogue(t *testing.T) {
	s := source()
	store := &catalogueFixture{sourceFixture: &sourceFixture{current: s}, items: []topicsemantics.SourceSnapshot{s, s, s}}
	e := &embedFixture{}
	p := processor(t, store.sourceFixture, e, &vectorFixture{})
	runner, err := NewRunner(store, p, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{2, 1, 2} {
		batch, err := runner.RunOnce(context.Background(), true)
		if err != nil || batch.Processed != want {
			t.Fatalf("%+v %v", batch, err)
		}
	}
	if len(store.calls) != 3 || store.calls[0] != 0 || store.calls[1] != 2 || store.calls[2] != 0 || e.calls != 0 || store.writes != 0 {
		t.Fatalf("offsets=%v", store.calls)
	}
}
func TestRunnerRejectsIncompleteCatalogue(t *testing.T) {
	s := source()
	store := &catalogueFixture{sourceFixture: &sourceFixture{current: s}, broken: true}
	p := processor(t, store.sourceFixture, &embedFixture{}, &vectorFixture{})
	runner, _ := NewRunner(store, p, 2)
	if _, err := runner.RunOnce(context.Background(), true); err == nil {
		t.Fatal("incomplete archive accepted")
	}
}
func TestRunnerRetriesFailedSourceInsteadOfSkipping(t *testing.T) {
	s := source()
	store := &catalogueFixture{sourceFixture: &sourceFixture{current: s}, items: []topicsemantics.SourceSnapshot{s}}
	e := &embedFixture{err: topicsemantics.ErrUnavailable}
	p := processor(t, store.sourceFixture, e, &vectorFixture{})
	runner, _ := NewRunner(store, p, 2)
	if _, err := runner.RunOnce(context.Background(), false); err == nil {
		t.Fatal("provider outage ignored")
	}
	e.err = nil
	batch, err := runner.RunOnce(context.Background(), false)
	if err != nil || batch.Updated != 1 || len(store.calls) != 2 || store.calls[1] != 0 {
		t.Fatalf("%+v %v calls=%v", batch, err, store.calls)
	}
}
