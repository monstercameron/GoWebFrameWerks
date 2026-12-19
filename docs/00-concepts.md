# 00 — Core Concepts & Mental Model

Read this guide **before** diving into individual packages. GoWebFrameWerks looks like plain Go, compiles to both native server binaries and WebAssembly (`js/wasm`), and uses **Solid-style fine-grained reactivity** instead of a Virtual DOM. Understanding six core mental models up front prevents almost every beginner bug.

---

## 1. Components Run Once

In Virtual DOM frameworks, your component function re-executes on every state change to build a new element tree and diff it against the previous one.

In GoWebFrameWerks, **a component function runs exactly once when it mounts**. Inside that single call you:

1. Allocate reactive state (`rx.New`, `rx.NewMemo`, `rx.NewKeyedList`).
2. Return a static `h.Node` tree containing fine-grained reactive closures (`h.Text`, `h.TextInt`, `h.BindAttr`, `h.If`, `h.For`, `css.When`).

When a signal later changes, the component function does **not** re-run. Only the exact DOM text node, attribute, CSS class, or control-flow branch subscribed to that signal updates in place.

```go
package concepts

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func CounterCard(ctx context.Context) h.Node {
	// Runs ONCE on mount:
	count := rx.New(0)
	doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
		return count.Get(t) * 2
	})

	// Only the two bound <span> nodes update when count changes.
	return h.Section(
		h.H2(h.T("Fine-Grained Counter")),
		h.P(
			h.T("Count: "),
			h.Span(h.TextInt(count.Get)),
			h.T(" | Doubled: "),
			h.Span(h.TextInt(doubled.Get)),
		),
		h.Button(
			h.Type("button"),
			h.Click(func() {
				count.Update(func(n int) int { return n + 1 })
			}),
			h.T("+1"),
		),
	)
}
```

Because components never re-execute, there are no hook ordering rules, no `useCallback`/`useMemo` dependency arrays, and no stale-closure re-render cascades.

---

## 2. Explicit `*rx.Track`: `Get(t)` vs. `Peek()` vs. `rx.Untracked()`

GoWebFrameWerks has **no hidden global "current observer" stack**. Instead, every reactive closure receives an explicit `t *rx.Track` parameter. Dependency tracking is visible right in the Go type signature:

| Call | Tracks Dependency? | When to Use |
| --- | --- | --- |
| `sig.Get(t)` | **Yes** | Inside a reactive closure (`rx.NewMemo`, `rx.WatchSync`, `rx.Effect`, `h.Text`, `h.If`, `css.When`) using the `t` passed to that closure. |
| `sig.Peek()` | **No** | Outside reactive closures (event handlers, goroutines, initial setup), or inside a reactive closure when you intentionally want to read a value without subscribing to future changes. |
| `sig.Get(rx.Untracked())` | **No** | When calling a generic `rx.Read[T]` or `rx.Getter[T]` (`func(*rx.Track) T`) outside a reactive closure where `.Peek()` is not on the interface or function type. `rx.Untracked()` is a zero-allocation sentinel function. |

**Rule:** Never call `sig.Get(nil)`, and never store or pass `t *rx.Track` to another goroutine or callback after the reactive closure returns. Escaping or misusing `t` triggers `FW-RX-STALE-TRACK`.

---

## 3. Owners & Synchronous Lifetimes (`rx.Owner`, `rx.OnCleanup`, `t.OnCleanup`)

Every reactive scope in GoWebFrameWerks is governed by an intrusive `*rx.Owner` tree carried on `context.Context`:

- Root mounts (`app.Mount`, `app.New`, SSR requests, `testkit.New`) create a root `*rx.Owner`.
- Control-flow branches (`h.If`, `h.IfElse`, `h.Switch`, each row of `h.For`, `h.ErrorBoundary`, `h.Suspense`) and routes create child `*rx.Owner` scopes attached to the `ctx` passed to their render callback.
- When a branch unmounts or a route leaves, its `Owner` **disposes synchronously**:
  1. Child owners dispose recursively.
  2. All memos, watchers, effects, DOM bindings, and in-flight `Resource`/`Action` contexts cancel.
  3. Registered cleanup callbacks execute in LIFO order.

Register teardown logic in two ways:

- **`rx.OnCleanup(ctx, fn)`:** Ties cleanup to the enclosing component, branch, or `rx.Effect` child `effCtx` lifetime.
- **`t.OnCleanup(fn)`:** Ties cleanup to the **current execution** of a reactive closure (`rx.WatchSync` or `rx.Effect`). It runs immediately before the closure re-executes and once more when the owning scope disposes.

```go
package concepts

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func WatchWithCleanup(ctx context.Context, topic *rx.Signal[string], subscribe func(string) func()) {
	rx.Effect(ctx, func(effCtx context.Context, t *rx.Track) {
		currentTopic := topic.Get(t)
		unsubscribe := subscribe(currentTopic)

		// Runs before the next topic change AND when the component unmounts.
		t.OnCleanup(unsubscribe)
		_ = effCtx
	})
}
```

Because lifetimes are strictly scoped to `ctx`, GoWebFrameWerks has **zero global mutable runtime state**, concurrent SSR requests never bleed data across users, and `testkit`'s `env.AssertNoLeaks()` verifies zero leaked owners or goroutines (`FW-CONC-LEAK`).

---

## 4. `rx.Effect` vs. `rx.WatchSync` vs. `rx.NewMemo`

Choose the right reactive primitive for the job:

| Primitive | Execution Timing | Runs During SSR? | Fresh Child `Owner` Per Run? | Best For |
| --- | --- | --- | --- | --- |
| **`rx.NewMemo`** | Lazy, glitch-free, cached derived value | **Yes** | No (re-tracks deps per eval) | Pure derived values (`fullName`, totals, filtered counts). Never mutates signals (`FW-RX-MEMO-WRITE`). |
| **`rx.WatchSync`** | Immediate & synchronous on creation and on every flush | **Yes** (SSR + client) | No (use `t.OnCleanup` for per-run teardown) | Immediate DOM/SSR state synchronization, keeping derived `KeyedList` views in sync, and pushing props into JS widgets inside `h.OnMount`. |
| **`rx.Effect`** | Deferred **post-mount** | **No** (skipped on SSR) | **Yes** (`effCtx` cancels before each re-run and on disposal) | Client-only browser side effects: logging, analytics, timers, focus, `window` listeners, triggering navigation. |

If you write SSR-visible component state inside `rx.Effect`, the server skips that effect on initial HTML render, causing hydration mismatches (`FW-HYDRATE-MISMATCH`). Static analysis catches this automatically via `fw vet` (`FW-VET-EFFECT-SSR`).

---

## 5. Event Handlers Run Synchronously and Must Never Block

On `js/wasm`, Go shares the browser's single main UI thread with DOM event dispatch. GoWebFrameWerks uses root event delegation (`h.Click`, `h.Submit`, `h.OnInput`, `h.On`, etc.) and executes handlers **synchronously inside `rx.Batch`** so multiple signal updates coalesce into a single DOM flush and `h.Prevent()` / `h.Stop()` execute in the native JS tick.

**Never block inside a DOM event handler** (no network RPC calls, no awaiting JS Promises, no blocking channel receives). Blocking a synchronous `syscall/js` callback deadlocks the Go/Wasm scheduler and panics immediately in `-tags fwdev` builds with `FW-APP-BLOCKING-HANDLER`.

Instead, always use one of two patterns for async work triggered by user input:

1. **`Action.Submit(input)`** (`rx.NewAction` or `rpc.Action.Bind(ctx)`) — managed pending/error/value state, cancellation on unmount, and concurrency policies (`rx.ActionDrop`, `rx.ActionLatest`, `rx.ActionQueue`).
2. **`app.Go(ctx, func(gCtx context.Context) { ... })`** — spawns an owner-scoped goroutine that cancels automatically on unmount and routes any panic into the nearest `h.ErrorBoundary` (`FW-CONC-PANIC`).

---

## 6. The 6 Classic Mistakes Everyone Makes

Every snippet below is valid Go so you can compare the anti-pattern side by side with the idiomatic fix.

### Mistake 1: Forgetting `t` (calling `Peek()` or reading a signal outside a reactive closure)

Because components run once, reading `count.Peek()` directly in the returned tree freezes the initial value forever.

```go
package concepts

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// WRONG: count.Peek() runs once on mount; the DOM never updates when count changes.
func WrongStaticRead(count *rx.Signal[int]) h.Node {
	return h.Span(h.T("Count: " + strconv.Itoa(count.Peek())))
}

// RIGHT: Pass the tracked read via h.TextInt(count.Get) (or h.Text with a closure that calls count.Get(t)).
func RightReactiveRead(count *rx.Signal[int]) h.Node {
	return h.Span(h.T("Count: "), h.TextInt(count.Get))
}
```

### Mistake 2: Calling `Peek()` inside a reactive closure (`NewMemo`, `WatchSync`, `Text`)

Calling `Peek()` inside a tracked closure returns the current value **without subscribing** to future changes, leaving derived UI silently stale.

```go
package concepts

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// WRONG: taxRate.Peek() is untracked; changing taxRate never recomputes total.
func WrongPeekInMemo(ctx context.Context, price, taxRate *rx.Signal[float64]) *rx.Memo[float64] {
	return rx.NewMemo(ctx, func(t *rx.Track) float64 {
		return price.Get(t) * (1.0 + taxRate.Peek())
	})
}

// RIGHT: Pass t to every reactive input that should trigger recomputation.
func RightTrackedMemo(ctx context.Context, price, taxRate *rx.Signal[float64]) *rx.Memo[float64] {
	return rx.NewMemo(ctx, func(t *rx.Track) float64 {
		return price.Get(t) * (1.0 + taxRate.Get(t))
	})
}
```

### Mistake 3: Blocking inside `h.Click` (triggers `FW-APP-BLOCKING-HANDLER`)

Calling a blocking RPC or async operation synchronously inside `h.Click` freezes or deadlocks the `js/wasm` event loop.

```go
package concepts

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// WRONG: Blocking synchronous work inside h.Click risks FW-APP-BLOCKING-HANDLER.
func WrongBlockingClick(ctx context.Context, save func(context.Context) error, status *rx.Signal[string]) h.Node {
	return h.Button(
		h.Type("button"),
		h.Click(func() {
			if err := save(ctx); err != nil {
				status.Set(err.Error())
			}
		}),
		h.T("Save"),
	)
}

// RIGHT: Offload async work via app.Go(ctx, ...) or an rx.Action.Submit(...).
func RightAsyncClick(ctx context.Context, save func(context.Context) error, status *rx.Signal[string]) h.Node {
	return h.Button(
		h.Type("button"),
		h.Click(func() {
			status.Set("Saving...")
			app.Go(ctx, func(gCtx context.Context) {
				if err := save(gCtx); err != nil {
					status.Set(err.Error())
					return
				}
				status.Set("Saved")
			})
		}),
		h.T("Save"),
	)
}
```

### Mistake 4: Mutating signals inside `rx.NewMemo` (triggers `FW-RX-MEMO-WRITE`)

Memos must be pure derived computations. Mutating another signal while a memo is evaluating breaks topological glitch-freedom and panics with `FW-RX-MEMO-WRITE`.

```go
package concepts

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// WRONG: Mutating warning.Set(...) inside a Memo triggers FW-RX-MEMO-WRITE.
func WrongMemoWrite(ctx context.Context, count *rx.Signal[int], warning *rx.Signal[bool]) *rx.Memo[int] {
	return rx.NewMemo(ctx, func(t *rx.Track) int {
		v := count.Get(t)
		warning.Set(v > 10)
		return v * 2
	})
}

// RIGHT: Derive the boolean as its own pure Memo (or use rx.Effect for side effects).
func RightPureMemos(ctx context.Context, count *rx.Signal[int]) (*rx.Memo[int], *rx.Memo[bool]) {
	doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
		return count.Get(t) * 2
	})
	warning := rx.NewMemo(ctx, func(t *rx.Track) bool {
		return count.Get(t) > 10
	})
	return doubled, warning
}
```

### Mistake 5: Passing an unstringable struct key to `h.For` (triggers `FW-FOR-UNSTRINGABLE-KEY`)

Because core Wasm packages link zero `fmt` or `reflect`, `h.For` needs a reflection-free way to encode SSR hydration markers for list keys. Primitive comparable keys (`string`, `int`, `int64`, `uint`, `float64`, `bool`) work automatically. Custom struct keys **must** implement `KeyString() string` (or `String() string`), otherwise `h.For` panics with `FW-FOR-UNSTRINGABLE-KEY`.

```go
package concepts

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// WRONG: Composite struct key has neither KeyString() nor String() -> FW-FOR-UNSTRINGABLE-KEY.
type BadCellKey struct {
	Row int
	Col int
}

// RIGHT: Implement KeyString() string without fmt or reflect.
type GoodCellKey struct {
	Row int
	Col int
}

func (k GoodCellKey) KeyString() string {
	return strconv.Itoa(k.Row) + ":" + strconv.Itoa(k.Col)
}

type Cell struct {
	Key  GoodCellKey
	Text string
}

func RenderCells(cells *rx.KeyedList[GoodCellKey, Cell]) h.Node {
	return h.Ul(
		h.For(cells, func(_ context.Context, item rx.Read[Cell], _ rx.Read[int]) h.Node {
			return h.Li(h.Text(func(t *rx.Track) string { return item.Get(t).Text }))
		}),
	)
}
```

### Mistake 6: Using `rx.Effect` expecting it to populate SSR HTML (triggers `FW-VET-EFFECT-SSR`)

`rx.Effect` runs **only on the client after mount**. Any state initialized inside `rx.Effect` is missing from server-rendered HTML and causes a hydration mismatch when Wasm boots.

```go
package concepts

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// WRONG: rx.Effect is skipped on SSR, so initial HTML renders an empty heading (FW-VET-EFFECT-SSR).
func WrongEffectForInitialState(ctx context.Context, first, last *rx.Signal[string]) h.Node {
	fullName := rx.New("")
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		fullName.Set(first.Get(t) + " " + last.Get(t))
	})
	return h.H1(h.Text(fullName.Get))
}

// RIGHT: Use rx.NewMemo for derived SSR+CSR state (or rx.WatchSync for sync side-bridging).
func RightMemoForInitialState(ctx context.Context, first, last *rx.Signal[string]) h.Node {
	fullName := rx.NewMemo(ctx, func(t *rx.Track) string {
		return first.Get(t) + " " + last.Get(t)
	})
	return h.H1(h.Text(fullName.Get))
}
```

---

## Mental Model Summary

- **Components run once** — put reactive work inside closures (`Bind*`, `If`, `For`, `Memo`, `WatchSync`).
- **Always pass `t`** inside reactive closures; use `Peek()` or `rx.Untracked()` outside them.
- **Scope everything to `ctx`** — zero global mutable signals (`FW-VET-GLOBAL-SIGNAL`), deterministic synchronous cleanup via `rx.OnCleanup` / `t.OnCleanup`.
- **Keep SSR pure and synchronous** — `Memo` and `WatchSync` run on SSR and client; `Effect` is client post-mount only.
- **Never block DOM handlers** — use `Action.Submit` or `app.Go(ctx, ...)`.

---

**Next:** [01 — Getting Started &rarr;](01-getting-started.md) &middot; **Coming from JS?** [11 — Coming from React 19 or SolidJS](11-coming-from-react-solid.md) &middot; **Naming:** [API naming scheme](api-naming.md) (how to predict a name and its parameter order) &middot; **Up:** [Documentation Index](README.md)
