---
name: adopt-derived-list
description: Migrate manual rx.WatchSync + list.All(t) full-copy filter/sort loops to rx.NewDerivedListWithState and rx.Reconcile for zero-barrier index sorting and incremental updates.
version: "1.3.0"
---

# Adopt `rx.NewDerivedListWithState`

Use this skill when replacing manual `rx.WatchSync` loops that copy `list.All(t)` into a new slice on every signal or row update.

## When to use

- `fw vet --perf` flags a reactive watcher copying an entire `*rx.KeyedList` via `All(t)`.
- A view filters and/or sorts a large list by reactive controls (search query, status tab, sort column) and suffers GC write-barrier overhead during concurrent marking.
- Server refreshes replace an entire `*rx.KeyedList` instead of diffing rows in place with `rx.Reconcile`.

## Why this matters

`rx.NewDerivedListWithState` provides:

- **Zero-barrier index sorting**: sorts a pointer-free `[]int` slice with `slices.SortStableFunc`, swapping 8-byte ints instead of copying full `T` structs.
- **Clean control snapshots**: reads control signals once in `State(t *rx.Track) S` and passes the immutable snapshot `S` to `Filter` and `Compare`.
- **Dynamic sort skipping**: returning `nil` from `Compare(state)` skips sorting completely and preserves source order in O(N).
- **Incremental delta flushing**: applies single-key and small multi-key updates without rebuilding the full list, and coalesces bursty data updates with `Throttle` while letting control-state changes bypass `Throttle` immediately.
- **Stable row identity on refresh**: pairing with `rx.Reconcile` updates only changed rows in place inside a single `rx.Batch`, emitting zero notifications for unchanged rows.

## Step-by-step workflow

1. Find all `WatchSync` or `Watch` blocks that call `.All(t)` on an `*rx.KeyedList` and push results into another list or signal:

   ```sh
   fw vet --perf
   ```

2. Define a small immutable snapshot struct (for example `viewState`) capturing all reactive filter and sort controls.
3. Replace the watcher + manual `slices.SortFunc` + `SetAll` loop with `rx.NewDerivedListWithState`.
4. Return `nil` from `Compare(state)` when no sort column is active so sorting is skipped completely.
5. Where data arrives from polling or RPC refreshes, replace full `Reset`/`SetAll` calls with `rx.Reconcile` (or `rx.ReconcileEqual` for non-comparable structs).
6. Re-run `fw vet --perf` and tests to confirm the hot loop is eliminated and ordering matches expectations.

## Before / after

### Before: manual `WatchSync` + full `list.All(t)` copy

```go
package example

import (
	"context"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Task struct {
	ID       string
	Title    string
	Priority int
	Done     bool
}

func derivedBefore(
	ctx context.Context,
	source *rx.KeyedList[string, Task],
	query *rx.Signal[string],
	sortBy *rx.Signal[string],
) *rx.KeyedList[string, Task] {
	out := rx.NewKeyedList(nil, func(item Task) string { return item.ID })
	rx.WatchSync(ctx, func(t *rx.Track) {
		q := strings.ToLower(query.Get(t))
		col := sortBy.Get(t)
		rows := source.All(t)
		filtered := make([]Task, 0, len(rows))
		for _, r := range rows {
			if q == "" || strings.Contains(strings.ToLower(r.Title), q) {
				filtered = append(filtered, r)
			}
		}
		if col == "priority" {
			slices.SortStableFunc(filtered, func(a, b Task) int {
				return a.Priority - b.Priority
			})
		}
		out.SetAll(filtered)
	})
	return out
}
```

### After: `rx.NewDerivedListWithState` + dynamic `Compare` (nil skips sort)

```go
package example

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Task struct {
	ID       string
	Title    string
	Priority int
	Done     bool
}

type taskViewState struct {
	Query  string
	SortBy string
}

func derivedAfter(
	ctx context.Context,
	source *rx.KeyedList[string, Task],
	query *rx.Signal[string],
	sortBy *rx.Signal[string],
) *rx.KeyedList[string, Task] {
	return rx.NewDerivedListWithState(ctx, source, rx.DerivedListStateOptions[Task, taskViewState]{
		State: func(t *rx.Track) taskViewState {
			return taskViewState{
				Query:  strings.ToLower(query.Get(t)),
				SortBy: sortBy.Get(t),
			}
		},
		Filter: func(item Task, st taskViewState) bool {
			return st.Query == "" || strings.Contains(strings.ToLower(item.Title), st.Query)
		},
		Compare: func(st taskViewState) func(a, b Task) int {
			switch st.SortBy {
			case "priority":
				return func(a, b Task) int {
					return cmp.Compare(a.Priority, b.Priority)
				}
			case "title":
				return func(a, b Task) int {
					return cmp.Compare(a.Title, b.Title)
				}
			default:
				// Returning nil skips sorting completely and preserves source order.
				return nil
			}
		},
		Throttle: 100 * time.Millisecond,
	})
}

func refreshTasks(ctx context.Context, source *rx.KeyedList[string, Task], fresh []Task) rx.ReconcileStats {
	return rx.Reconcile(ctx, source, fresh)
}
```

If `Task` is not comparable (for example it contains a slice or map field), use `rx.ReconcileEqual(ctx, source, fresh, eq)` instead of `rx.Reconcile`.

## Verification commands

```sh
fw vet --perf
fw test
```

## References

- [docs/02-reactivity-rx.md](../../docs/02-reactivity-rx.md)
- [docs/13-performance-and-scaling-playbook.md](../../docs/13-performance-and-scaling-playbook.md)
- [rx/derived_list.go](../../rx/derived_list.go)
- [rx/reconcile.go](../../rx/reconcile.go)
