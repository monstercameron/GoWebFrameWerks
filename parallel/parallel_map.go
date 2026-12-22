package parallel

import (
	"context"
	"errors"
	"sync"
)

// Map fans out task across items while preserving input order.
// An empty items slice returns (nil, nil) without spawning any workers.
func Map[In, Out any](ctx context.Context, items []In, task *TaskDef[In, Out], opts ...MapOption) ([]Out, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if task == nil || task.fn == nil {
		return nil, ErrUnknownTask
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var cfg mapConfig
	for _, opt := range opts {
		if opt != nil {
			opt.mapOption(&cfg)
		}
	}

	concurrency := cfg.concurrency
	if concurrency <= 0 {
		if p, ok := poolFromContext(ctx); ok && p.maxWorkers > 0 {
			concurrency = p.maxWorkers
		} else {
			concurrency = defaultMapConcurrency()
		}
	}
	if concurrency > len(items) {
		concurrency = len(items)
	}
	if concurrency < 1 {
		concurrency = 1
	}

	// Transfer all inputs up front so caller slices are cleared deterministically.
	inputs := make([]In, len(items))
	for i := range items {
		inputs[i] = transferInput(items[i])
	}

	runCtx := ctx
	var cancel context.CancelFunc
	if !cfg.collectAll {
		runCtx, cancel = context.WithCancel(ctx)
		defer cancel()
	}

	results := make([]Out, len(items))
	var errs []error
	if cfg.collectAll {
		errs = make([]error, len(items))
	}

	var (
		nextIdx  int
		idxMu    sync.Mutex
		firstErr error
		errOnce  sync.Once
		wg       sync.WaitGroup
	)

	wg.Add(concurrency)
	for w := 0; w < concurrency; w++ {
		go func() {
			defer wg.Done()
			for {
				if runCtx.Err() != nil {
					if !cfg.collectAll {
						errOnce.Do(func() { firstErr = runCtx.Err() })
					}
					return
				}

				idxMu.Lock()
				i := nextIdx
				if i >= len(inputs) {
					idxMu.Unlock()
					return
				}
				nextIdx++
				idxMu.Unlock()

				out, err := task.runTransferred(runCtx, inputs[i])
				if err != nil {
					if cfg.collectAll {
						errs[i] = err
					} else {
						errOnce.Do(func() {
							firstErr = err
							cancel()
						})
						return
					}
					continue
				}
				results[i] = out
			}
		}()
	}

	wg.Wait()

	if cfg.collectAll {
		if err := errors.Join(errs...); err != nil {
			return results, err
		}
		if err := ctx.Err(); err != nil {
			return results, err
		}
		return results, nil
	}
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}
