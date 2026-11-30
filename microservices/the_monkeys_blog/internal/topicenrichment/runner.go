package topicenrichment

import (
	"context"
	"errors"
	"time"

	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

type SourceCatalogue interface {
	SourceStore
	ListTopicSemanticSources(context.Context, int, int) ([]topicsemantics.SourceSnapshot, int, error)
}
type Batch struct {
	Processed     int
	Updated       int
	Assigned      int
	Skipped       int
	WouldClassify int
	NextOffset    int
	// VisitedCycle means catalogue traversal, not successful classification of all records.
	VisitedCycle bool
}
type Runner struct {
	gate          chan struct{}
	source        SourceCatalogue
	processor     *Processor
	batch, offset int
}

func NewRunner(source SourceCatalogue, processor *Processor, batch int) (*Runner, error) {
	if source == nil || processor == nil || batch < 1 || batch > 100 {
		return nil, ErrInvalid
	}
	return &Runner{gate: make(chan struct{}, 1), source: source, processor: processor, batch: batch}, nil
}

// RunOnce has one 20-second batch deadline. A failed source is retried; canceled
// or unavailable providers cannot turn an unprocessed record into a completion.
func (r *Runner) RunOnce(ctx context.Context, dryRun bool) (Batch, error) {
	var batch Batch
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	select {
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-ctx.Done():
		return batch, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return batch, err
	}
	items, total, err := r.source.ListTopicSemanticSources(ctx, r.batch, r.offset)
	if err != nil {
		return batch, err
	}
	if total < 0 || len(items) > r.batch || len(items) > total || len(items) == 0 && r.offset < total {
		return batch, ErrInvalid
	}
	if len(items) == 0 {
		r.offset = 0
		batch.VisitedCycle = true
		return batch, nil
	}
	for _, item := range items {
		result, processErr := r.processor.Process(ctx, item, dryRun)
		if processErr != nil && !errors.Is(processErr, ErrStale) && !errors.Is(processErr, topicsemantics.ErrInvalidInput) && !errors.Is(processErr, ErrSourceInput) {
			batch.NextOffset = r.offset
			return batch, processErr
		}
		batch.Processed++
		r.offset++
		if processErr != nil {
			batch.Skipped++
			continue
		}
		switch result.Status {
		case "updated":
			batch.Updated++
			batch.Assigned += result.Assigned
		case "would_classify":
			batch.WouldClassify++
		case "ineligible":
			batch.Skipped++
		}
	}
	if r.offset >= total {
		r.offset = 0
		batch.VisitedCycle = true
	}
	batch.NextOffset = r.offset
	return batch, nil
}

// Run is independent of publishing and never retries in a tight loop.
func (r *Runner) Run(ctx context.Context, interval time.Duration, observe func(Batch, error)) error {
	if interval < 30*time.Second || interval > 24*time.Hour {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		batch, err := r.RunOnce(ctx, false)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if observe != nil {
			observe(batch, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
