# 02 — Reactivity (`rx`)

Package `rx` (`github.com/monstercameron/GoWebFrameWerks/rx`) implements GoWebFrameWerks's Solid.js-style fine-grained reactivity engine. Components run **once** to wire signals to DOM bindings; future updates execute only the exact computations and DOM slots that depend on the mutated signal.

---

## Core Design Principles

1. **Explicit `*rx.Track` Dependency Tracking:** Instead of hidden thread-local or package-global "current observer" stacks, every tracked read accepts `t *rx.Track` (`sig.Get(t)`). This makes reactivity 100% visible in Go types, safe under concurrent SSR, and impossible to accidentally track outside a reactive scope.
2. **Zero Global Mutable Runtime State:** Every application or SSR request owns its own isolated `*rx.Runtime` and root `*rx.Owner` attached to `context.Context`.
3. **Glitch-Free 2-Phase Push–Pull Scheduler:** Writes mark downstream memos dirty without recomputing intermediate diamond nodes twice; effects and DOM bindings flush synchronously in topological order.
4. **Synchronous Intrusive `Owner` Tree:** Child scopes (`h.If`, `h.Switch`, `h.For` rows, routes) automatically dispose their memos, effects, resources, and `rx.OnCleanup` callbacks when unmounted.

---

## Signals (`rx.Signal[T]`)

Create a signal with `rx.New` for `comparable` types, or `rx.NewEqual` with a custom equality predicate for slices, maps, or structs containing non-comparable fields.

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func signalBasics(ctx context.Context) {
	count := rx.New(0)
	tags := rx.NewEqual([]string{"go", "wasm"}, func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	})

	// Untracked reads outside reactive closures:
	current := count.Peek()
	_ = tags.Get(rx.Untracked())

	// Writes notify subscribers only when the value actually changes:
	count.Set(current + 1)
	count.Update(func(n int) int { return n * 2 })

	// Optional name for -tags fwdev devtools inspection. Without it, the dev
	// build lists the signal under its creation site, file.go:line.
	count.DevKey("counter.value")
	_ = ctx
}
```

### Tracked vs. Untracked Reads (`FW-RX-STALE-TRACK`)

- Inside a reactive closure (`rx.NewMemo`, `rx.WatchSync`, `rx.Effect`, `h.Text`, `h.If`, `css.When`), call `sig.Get(t)` with the `t *rx.Track` passed to that closure.
- Outside a reactive closure (event handlers, goroutines, initial setup), call `sig.Peek()` or `sig.Get(rx.Untracked())`.
- **Never** save or pass `*rx.Track` to another goroutine or call `sig.Get(nil)`. Doing so triggers `FW-RX-STALE-TRACK`.

---

## Derived Computations (`rx.Memo[T]`)

`rx.NewMemo` (and `rx.NewMemoEqual`) creates a lazy, cached, glitch-free derived computation owned by `ctx`. A memo recomputes only when its upstream dependencies change **and** someone reads it; downstream subscribers are notified only when the memo's output value changes.

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func diamondMemo(ctx context.Context) *rx.Memo[int] {
	base := rx.New(2)
	left := rx.NewMemo(ctx, func(t *rx.Track) int { return base.Get(t) + 1 })
	right := rx.NewMemo(ctx, func(t *rx.Track) int { return base.Get(t) * 10 })

	// Glitch-free: updating base evaluates sum exactly once with consistent left & right.
	sum := rx.NewMemo(ctx, func(t *rx.Track) int {
		return left.Get(t) + right.Get(t)
	})
	base.Set(5)
	return sum
}
```

> **Pure computations only (`FW-RX-MEMO-WRITE`):** Never call `Signal.Set` inside a `Memo` computation. Calling `Set` while a memo is evaluating triggers `FW-RX-MEMO-WRITE` in dev/default builds. Move side-effect writes into `rx.Effect` or event handlers.

---

## Effects, Sync Watchers, Batching & Cleanups

GoWebFrameWerks deliberately separates **synchronous watchers** from **post-mount client side effects**:

| Primitive | When It Runs | Runs During SSR? | Context / Cleanup |
| --- | --- | --- | --- |
| **`rx.WatchSync(ctx, func(t *rx.Track))`** | Immediately & synchronously on creation and on every tracked dependency flush | **Yes** (SSR + client) | Uses owning `ctx`; ideal for DOM bindings, JS widget bridges inside `h.OnMount`, and headless tests |
| **`rx.Effect(ctx, func(effCtx context.Context, t *rx.Track))`** | Deferred **post-mount**, client-only | **No** (skipped during SSR) | Receives a fresh child `effCtx` cancelled before every re-run and on parent disposal; writing SSR-visible state inside `rx.Effect` is flagged by `fw vet` (`FW-VET-EFFECT-SSR`) |

- **`rx.OnCleanup(ctx, fn)`** attaches a synchronous teardown callback to the current `Owner` (LIFO order).
- **`rx.Batch(ctx, fn)`** coalesces multiple `Signal.Set` calls into a single topological flush when `fn` returns.
- **`rx.Flush(ctx)`** forces any pending scheduled work to flush immediately.

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func effectAndBatch(ctx context.Context) {
	first := rx.New("Ada")
	last := rx.New("Lovelace")

	rx.Effect(ctx, func(effCtx context.Context, t *rx.Track) {
		full := first.Get(t) + " " + last.Get(t)
		rx.OnCleanup(effCtx, func() {
			// Runs before the next effect execution or on owner disposal.
			_ = full
		})
	})

	// Coalesces both writes into a single downstream flush:
	rx.Batch(ctx, func() {
		first.Set("Grace")
		last.Set("Hopper")
	})
}
```

### Guardrails

- **`FW-RX-CYCLE`:** If an `Effect` unconditionally mutates a signal it reads in an infinite loop, the scheduler aborts with `FW-RX-CYCLE`.
- **`FW-RX-NO-OWNER`:** Creating a `Memo`, `WatchSync`, `Effect`, `Resource`, or `Action` requires a `ctx` carrying an active `*rx.Owner` (provided automatically inside components, control-flow branches, `app.App`, and `testkit.New`; for standalone unit tests, call `ctx, root := rx.NewRootContext(context.Background())`).
- **`FW-VET-EFFECT-SSR`:** Writing component state that SSR needs on first paint inside `rx.Effect` is flagged by `fw vet`; use `rx.NewMemo` for derived values or `rx.WatchSync` for immediate synchronous updates.

---

## Cross-Goroutine Read-After-Write Semantics (`STATE-12`)

Every `*rx.Runtime` isolates its scheduler state while allowing concurrent `sig.Set(v)` calls from both the UI/runtime goroutine and background goroutines (`app.Go`, timers, or RPC callbacks). What a caller observes immediately after `sig.Set(v)` returns depends on where it runs:

| Caller Context | `sig.Peek()` / `sig.Get(t)` Immediately After `sig.Set(v)` | Derived `Memo` & `WatchSync` / `Effect` Propagation |
| --- | --- | --- |
| **UI / runtime goroutine (idle, unbatched)** | **Synchronous read-after-write:** `sig.Peek()` and `sig.Get(t)` immediately reflect `v` (unless superseded by a later concurrent write). | Dirty memos pull lazily on read or during flush; `WatchSync` / `Effect` flush synchronously in `(ownerDepth ASC, creationID ASC)` order before `Set` returns. |
| **Inside `rx.Batch(ctx, fn)`** | **Immediate on next line:** `sig.Peek()` and `sig.Get(t)` reflect `v` right away inside the batch callback. | Dirty memos evaluate lazily against the latest snapshot if pulled; downstream watchers and effects coalesce and flush **atomically when the outermost `Batch` exits**. |
| **Background goroutine (`app.Go`, timers, RPC callbacks)** | **Atomic signal commit:** `sig.Set(v)` updates the signal atomically and enqueues notifications FIFO into the target `*rx.Runtime` inbox (concurrent writers linearize per signal). | If the runtime is idle and unbatched, `Set` drains and flushes per runtime; if a flush or memo evaluation is active, notifications buffer in the FIFO runtime inbox and flush atomically before the flush completes (or when the active `Batch` exits). |

- **Formal invariants:** The cross-goroutine inbox is formally modeled in [formal/rxmodel/RxInbox.tla](../formal/rxmodel/RxInbox.tla) and documented in [formal/rxmodel/README.md](../formal/rxmodel/README.md), verifying `NoLostWrites`, `FIFOOrderingPerSender`, `ReadAfterWriteOnRuntime`, `GlitchFreeAfterInboxFlush`, and `DisposedOwnerSilence` (queued writes for a disposed `Owner` never execute disposed effects).

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func readAfterWriteAndInbox(ctx context.Context, load func(context.Context) string) {
	status := rx.New("idle")

	// 1. Synchronous read-after-write on the runtime goroutine:
	status.Set("loading")
	_ = status.Peek() // "loading" immediately

	// 2. Coalesced inside rx.Batch (Peek reflects writes immediately; effects flush on exit):
	count := rx.New(0)
	rx.Batch(ctx, func() {
		count.Set(1)
		_ = count.Peek() // 1 immediately
		count.Set(2)
	})

	// 3. Background goroutine write enqueues FIFO into the runtime inbox & flushes atomically:
	app.Go(ctx, func(bgCtx context.Context) {
		res := load(bgCtx)
		status.Set(res)
	})
}
```

---

## O(1) Keyed Collections (`rx.KeyedList[K, T]`)

`rx.KeyedList` separates **structural order changes** (`OrderVersion`) from **per-row content updates**. Updating a single row in a 1,000-row list mutates only that row's inline signal — `h.For` does **not** re-run list reconciliation or touch sibling rows.

```go
package example

import "github.com/monstercameron/GoWebFrameWerks/rx"

type Todo struct {
	ID    int
	Title string
	Done  bool
}

func manageTodos() *rx.KeyedList[int, Todo] {
	todos := rx.NewKeyedList([]Todo{
		{ID: 1, Title: "Write docs"},
		{ID: 2, Title: "Run fw doclint"},
	}, func(item Todo) int { return item.ID })

	// O(1) per-row update (does not trigger list reordering):
	todos.UpdateKey(1, func(item *Todo) {
		item.Done = true
	})

	// Structural operations (minimal LIS DOM moves when bound to h.For):
	todos.Append(Todo{ID: 3, Title: "Ship the release"})
	todos.Swap(0, 2)
	todos.MoveKey(2, 0)
	todos.RemoveKey(3)
	return todos
}
```

> **Unique keys (`FW-RX-DUP-KEY`):** Every element in a `KeyedList` must return a unique key from `keyFn`. Duplicate keys raise `FW-RX-DUP-KEY`.

Key `KeyedList` methods: `All`, `Keys`, `Len`, `At`, `Get`, `IndexOf`, `Append`, `Prepend`, `InsertAt`, `SetAt`, `SetAll`, `UpdateKey`, `MoveKey`, `Swap`, `RemoveKey`, `Clear`, `PeekAll`, `Peek`, `PeekLen`, `RowRead`, `RowsSnapshot`.

---

## O(1) Keyed Selection (`rx.Selector[K]`)

When highlighting a selected row in a 1,000-row table, calling `selectedID.Get(t) == row.ID` in every row causes all 1,000 rows to re-evaluate on every click. `rx.NewSelector` turns a single key signal into O(1) per-key boolean subscriptions so switching selection from row A to row B notifies **only** row A and row B:

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func setupSelection(ctx context.Context) (*rx.Signal[int], *rx.Selector[int]) {
	selectedID := rx.New(-1)
	isSelected := rx.NewSelector(ctx, selectedID.Get)
	return selectedID, isSelected
}
```

Inside a row view, bind `func(t *rx.Track) bool { return isSelected.IsSelected(t, rowID) }` to `css.When(...)` or `h.BindBoolAttr(...)`.

---

## Async Primitives (`rx.Resource[T]` & `rx.Action[In, Out]`)

Both primitives bind automatically to the enclosing `Owner` so in-flight requests cancel cleanly when a component or route unmounts.

### `rx.Resource[T]` (Reactive Async Reads)

Use `rx.NewResource` for one-shot loads or `rx.NewResourceSource` to automatically re-fetch whenever a reactive source signal changes (cancelling superseded in-flight calls):

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type User struct {
	ID   string
	Name string
}

func loadUser(ctx context.Context, userID *rx.Signal[string], fetch func(context.Context, string) (User, error)) *rx.Resource[User] {
	return rx.NewResourceSource(
		ctx,
		userID.Get,
		fetch,
		rx.WithKeepPrevious[User](),
		rx.WithKey[User]("active-user"),
		rx.WithCodec[User](rpc.JSONCodec()), // WithKey needs a codec to reuse the server's value
	)
}
```

Key options: `rx.WithInitial`, `rx.WithKeepPrevious`, `rx.WithKeepOnError`, `rx.WithKey`, `rx.WithCodec`, `rx.WithTypedCodec`, `rx.WithThrowError`.
Key methods: `Get(t)`, `Ready(t)`, `IsLoading(t)`, `IsReady(t)`, `Err(t)`, `State(t)`, `Peek()`, `Refetch()`, `Mutate(v)`, `Cancel()`.

#### Keep the old content when a refetch fails

`rx.WithKeepPrevious` keeps the value only while the refetch runs. If the refetch fails, `Data(t)` returns `ok == false` and `Err(t)` holds the error. A page that tests `Data` first and `Err` second therefore still shows the error.

`rx.WithKeepOnError` keeps the value after a failure too, next to `Err(t)`. It includes `rx.WithKeepPrevious`. Use it to show the old content with a message above it:

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func Notes(ctx context.Context, fetch func(context.Context) (string, error)) h.Node {
	res := rx.NewResource(ctx, fetch, rx.WithKeepOnError[string]())
	return h.Div(
		h.If(func(t *rx.Track) bool { return res.Err(t) != nil }, func(context.Context) h.Node {
			return h.P(h.Role("alert"), h.Text(func(t *rx.Track) string {
				if err := res.Err(t); err != nil {
					return "Could not refresh: " + err.Error()
				}
				return ""
			}))
		}),
		h.If(res.IsReady, func(context.Context) h.Node {
			return h.Div(
				h.P(h.Text(res.Get)),
				h.Input(h.Placeholder("Reply")), // keeps its text during the failure and the retry
			)
		}),
		h.Button(h.Type("button"), h.Click(res.Refetch), h.T("Refresh")),
	)
}
```

- **Read `Err` by itself.** With this option `Data` and `Err` can both be set. A `switch` that tests `Data` first would hide the error.
- **Retry.** `Err` is cleared when a refetch starts, and the value stays. `Cancel()` during a retry leaves the value without an error.
- **Source keys.** While the load for a new key runs, `Data` still returns the previous key's value and `IsLoading(t)` is true. If that load fails, the old value is dropped and only the error is left. This needs `rx.NewResourceSource`, an `rpc` query or a `parallel` task resource. `rx.NewResource` cannot tell that its input changed.
- **`Mutate(v)`.** The value it sets is kept like a loaded one, even if the server never accepted it.
- **Server rendering.** A value replayed at hydration is kept like a loaded one. A resource that failed on the server sends no value to the browser, so the browser fetches again.
- **`h.Await` and `rx.WithThrowError`.** They still pass the error to the `h.ErrorBoundary`, which replaces the content. Read `Data` and `Err` directly, as above, to keep it.

`rpc.UseQuery` has the same choice as `rpc.WithKeepDataOnError(true)`. `rpc.UseLiveQuery` and `rx.NewAsyncMemo` keep their value after a failed refetch by default.

### `rx.Action[In, Out]` (Imperative Async Mutations)

Use `rx.NewAction` for form submissions and mutations with built-in pending/error/value signals and concurrency policies (`rx.WithConcurrency`):

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func makeSaveAction(ctx context.Context, save func(context.Context, string) (int, error)) *rx.Action[string, int] {
	return rx.NewAction(ctx, save, rx.WithConcurrency(rx.ActionDrop))
}
```

Key methods: `Submit(in)`, `IsPending(t)`, `Value(t)`, `Err(t)`, `Reset()`.

---

## Timers and Chunked Work (`rx.After` / `rx.Every`)

`rx.Every(ctx, d, fn)` waits `d` after each call of `fn` returns before the next call, so calls never overlap and a slow `fn` stretches the period instead of making the next call due at once. In the browser the goroutine sleeps on a timer between calls, which hands control back to the event loop: the page paints and handles input between calls. Use it to split a long job into chunks, doing a bounded amount of work per call:

```go
package example

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func loadInChunks(ctx context.Context, total, chunk int, load func(from, to int)) {
	var cancel func()
	done := 0
	cancel = rx.Every(ctx, 20*time.Millisecond, func() {
		to := min(done+chunk, total)
		load(done, to)
		done = to
		if done >= total {
			cancel()
		}
	})
}
```

Keep each call short (well under 50 ms) and do not re-derive everything loaded so far after every chunk; merge the new chunk into the result instead. A callback that needs elapsed time must read the clock itself, because the period is `d` plus the time `fn` took.

---

## Scoped Context Dependency Injection (`Provide` / `Use`)

Share reactive stores across a subtree without global variables (`FW-VET-GLOBAL-SIGNAL`) using typed `rx.Key[T]`:

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type ThemeStore struct {
	Dark *rx.Signal[bool]
}

var themeKey = rx.NewKey[*ThemeStore]()

func provideTheme(ctx context.Context) context.Context {
	return rx.Provide(ctx, themeKey, &ThemeStore{Dark: rx.New(false)})
}

func readTheme(ctx context.Context) *ThemeStore {
	if store, ok := rx.Use(ctx, themeKey); ok {
		return store
	}
	return rx.MustUse(ctx, themeKey)
}
```

Because `ThemeStore` is attached to `ctx`, every SSR HTTP request receives its own isolated store while client components share the store down their component tree.

---

**Previous:** [&larr; 01 — Getting Started](01-getting-started.md) &middot; **Next:** [03 — HTML, Typed CSS &amp; Accessibility &rarr;](03-html-css-a11y.md)
