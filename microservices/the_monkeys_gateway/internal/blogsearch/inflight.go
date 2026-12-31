package blogsearch

import (
	"context"
	"sync"
)

// Bound distinct cold lookups per Gateway. Duplicate callers share the same
// work, but each can leave independently. Cancel ES when the last caller leaves.
const maxColdSearches = 16

type inFlight[T any] struct {
	mu     sync.Mutex
	active map[string]*lookup[T]
}

type lookup[T any] struct {
	waiters int
	cancel  context.CancelFunc
	done    chan struct{}
	value   T
	err     error
}

func (f *inFlight[T]) do(ctx context.Context, key string, run func(context.Context) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	f.mu.Lock()
	job := f.active[key]
	if job == nil {
		if len(f.active) >= maxColdSearches {
			f.mu.Unlock()
			return zero, errSearchUnavailable
		}
		if f.active == nil {
			f.active = make(map[string]*lookup[T])
		}
		// A five-second caller can be joined by a submitted search (or vice versa).
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), submittedSearchTimeout)
		job = &lookup[T]{done: make(chan struct{}), cancel: cancel}
		f.active[key] = job
		go func() {
			defer cancel()
			job.value, job.err = run(work)
			f.mu.Lock()
			if f.active[key] == job {
				delete(f.active, key)
			}
			close(job.done)
			f.mu.Unlock()
		}()
	}
	job.waiters++
	f.mu.Unlock()

	select {
	case <-job.done:
		return job.value, job.err
	case <-ctx.Done():
		f.mu.Lock()
		job.waiters--
		if job.waiters == 0 && f.active[key] == job {
			delete(f.active, key)
			job.cancel()
		}
		f.mu.Unlock()
		return zero, ctx.Err()
	}
}
