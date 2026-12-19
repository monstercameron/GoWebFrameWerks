# Migrating from GoWebComponents v8 to GoWebFrameWerks

This guide helps developers moving from **GoWebComponents v8** (React-style re-rendering hooks over `syscall/js`) to **GoWebFrameWerks (`v1.3.0`)** (Solid-style fine-grained reactivity, sealed typed HTML builders, and full-stack Go).

For React 19 or SolidJS comparisons, see [11 — Coming from React or Solid](11-coming-from-react-solid.md). For the full canonical `v1.3.0` API surface, see [llms.txt](../llms.txt).

---

## Side-by-Side API Mapping

| Concept | GoWebComponents v8 | GoWebFrameWerks (`v1.3.0`) | Notes |
| --- | --- | --- | --- |
| **Local state** | `ui.UseState(init)` | `rx.New(init)` / `rx.NewEqual(init, eq)` | Update with `.Set(v)` or `.Update(func(T) T)`. |
| **Derived value** | `ui.UseMemo(fn, deps...)` | `rx.NewMemo(ctx, func(t *rx.Track) T { ... })` | No dependency array; tracks every `sig.Get(t)` automatically. |
| **Side effect** | `ui.UseEffect(fn, deps...)` | `rx.Effect(ctx, func(effCtx context.Context, t *rx.Track) { ... })` (client-only) / `rx.WatchSync(ctx, func(t *rx.Track) { ... })` (SSR + client) | Use `rx.Effect` for timers, focus, and browser listeners; use `rx.WatchSync` or `rx.NewMemo` for SSR-visible state (`FW-VET-EFFECT-SSR`). |
| **Context / DI** | `ui.UseContext(ctx)` | `rx.NewKey[T]()` + `rx.Provide(ctx, key, val)` + `rx.Use(ctx, key)` | Request-isolated on SSR; replaces package-level mutable globals (`FW-VET-GLOBAL-SIGNAL`). |
| **Structured / reducer state** | `ui.UseReducer(reducer, init)` | `rx.NewStore(init)` + `rx.NewLens` + `rx.Field` | Fine-grained per-field updates without rebuilding the entire state tree. |
| **HTML builders** | `html.Div(props, children...)` | `h.Div(items...)` | Sealed `...h.Item` builders; wrap static text in `h.T("...")` and reusable item bundles in `h.Group(...)`. |
| **Events** | `ui.UseEvent(...)` / `Props{OnClick: ...}` | `h.Click(func())`, `h.Submit(func())`, `h.OnClick(func(h.Event))` | `h.Submit` and `h.RightClick` auto-prevent default; 99 typed DOM event helpers. |
| **Keyed lists** | `[]ui.Node` loop with `Key` prop | `rx.NewKeyedList(items, keyFn)` + `h.For(list, fn)` | O(1) keyed mutations; pair with `rx.NewSelector` for O(1) row selection. |
| **Conditional rendering** | `if cond { return ... }` on every render | `h.If(condFn, thenFn)` / `h.IfElse(condFn, thenFn, elseFn)` | Because components run once, reactive branches use `h.If` instead of bare Go `if`. |
| **Data fetching & mutations** | `fetch.UseFetch(...)` / manual `fetch` | `rpc.Query` (`q.Resource(ctx, in)`) / `rpc.Action` (`act.Bind(ctx)`) | Zero-codegen shared client/server contracts with CSRF protection and SSR hydration. |
| **Routing** | `router` (`router.HashRouter` / `router.BrowserRouter`) | `router.New()` (`mux.Handle`, `router.From(ctx)`, `router.Link`) | Go 1.22+ `net/http.ServeMux` precedence, layouts, guards, `KeepAlive`, and `LazyBinary`. |
| **Styling** | Raw CSS strings / `class` prop | `css.Style(...)` / `css/tw` (`tw.Class(...)`, `tw.ClassWhen(...)`) | Deterministic 7-layer `@layer` stylesheets; Strict-CSP safe with zero inline `style="..."`. |
| **Testing** | `Test` / component render helpers | `testkit.New(t)` and `testkit.Mount(t, render)` | Includes ARIA queries, `RoundTripHydrate`, RPC mocks, and `env.AssertNoLeaks()`. |

---

## The Key Mental-Model Shift

Moving from GoWebComponents v8 to GoWebFrameWerks is a shift from **re-rendering hook components** to **run-once reactive graphs**:

1. **Components run ONCE on mount.**
   Your component function (`func(context.Context) h.Node`) sets up signals, memos, and DOM structure exactly once. When state changes, GoWebFrameWerks mutates only the bound text node, attribute, CSS class, or list row — the component body does not re-execute.
2. **No hook ordering rules.**
   Because there is no hook-index array across re-renders, you can allocate `rx.New` signals inside helpers, conditional branches, or loops without risking state corruption.
3. **No stale closures or dependency arrays.**
   `rx.NewMemo`, `rx.WatchSync`, and `rx.Effect` record dependencies dynamically whenever you call `sig.Get(t)`. You never maintain manual `deps...` slices and never read stale captured values from a previous render.
4. **Explicit `*rx.Track` reads.**
   Inside a reactive closure, pass `t` into `sig.Get(t)` to subscribe. Outside a reactive closure (for example inside `h.Click` or `h.Submit`), call `sig.Peek()` or `sig.Get(rx.Untracked())`. Passing `nil` or letting `t` escape triggers `FW-RX-STALE-TRACK`.
5. **Context-scoped lifetimes (`rx.Owner`).**
   Pass the component or branch `ctx` into `rx.NewMemo`, `rx.Effect`, `rx.WatchSync`, and `rx.OnCleanup`. When a branch unmounts or a route changes, timers, subscriptions, and listeners clean up automatically.
6. **SSR-safe effects.**
   `rx.Effect` never runs during server-side rendering. Use `rx.NewMemo` for derived values and `rx.WatchSync` for synchronous state/DOM projections that must match on SSR and client hydration (`FW-HYDRATE-MISMATCH`).

---

## Before & After: Counter + Form + List

The **Before** snippet illustrates the typical GoWebComponents v8 hook style (re-running component body, `UseState`/`UseMemo`/`UseEffect`, dependency arrays, and `html.*` props). The **After** snippet uses verified, canonical **GoWebFrameWerks `v1.3.0`** APIs.

### Before (GoWebComponents v8 — illustrative hook style)

<!-- docsnippets:skip illustrative code from another framework (GoWebComponents v8), not this API -->

```go
package before

// Illustrative GoWebComponents v8 component pattern (conceptual comparison).
func TaskBoard(props any) any {
	count := ui.UseState(0)
	draft := ui.UseState("")
	items := ui.UseState([]string{"Write docs", "Run tests"})

	// Recomputed only when the dependency slice changes.
	doubled := ui.UseMemo(func() int {
		return count.Get() * 2
	}, count.Get())

	// Hook order and dependency slice must stay aligned across re-renders.
	ui.UseEffect(func() func() {
		logTitle("Tasks: " + itoa(len(items.Get())))
		return nil
	}, len(items.Get()))

	onAdd := ui.UseEvent(func(e Event) {
		e.PreventDefault()
		if draft.Get() == "" {
			return
		}
		next := append(append([]string(nil), items.Get()...), draft.Get())
		items.Set(next)
		draft.Set("")
	})

	rows := make([]any, 0, len(items.Get()))
	for i, title := range items.Get() {
		rows = append(rows, html.Li(html.Props{Key: i}, html.Text(title)))
	}

	return html.Div(html.Props{},
		html.P(html.Props{}, html.Text("Count: "+itoa(count.Get())+" (2x = "+itoa(doubled)+")")),
		html.Button(html.Props{OnClick: func() { count.Set(count.Get() + 1) }}, html.Text("+1")),
		html.Form(html.Props{OnSubmit: onAdd},
			html.Input(html.Props{
				Value:   draft.Get(),
				OnInput: func(v string) { draft.Set(v) },
			}),
			html.Button(html.Props{Type: "submit"}, html.Text("Add")),
		),
		html.Ul(html.Props{}, rows...),
	)
}
```

### After (GoWebFrameWerks `v1.3.0` — canonical run-once reactive UI)

```go
package after

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type TaskItem struct {
	ID    int
	Title string
}

func TaskBoard(ctx context.Context) h.Node {
	// Allocated once on mount — no hook ordering rules.
	count := rx.New(0)
	doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
		return count.Get(t) * 2
	})
	draft := rx.New("")
	nextID := rx.New(3)
	tasks := rx.NewKeyedList(
		[]TaskItem{
			{ID: 1, Title: "Write docs"},
			{ID: 2, Title: "Run tests"},
		},
		func(item TaskItem) int { return item.ID },
	)

	// Client-only side effect: tracks tasks.Len(t) automatically (no deps slice).
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		_ = strconv.Itoa(tasks.Len(t))
		// Update document.title or trigger analytics here.
	})

	// h.Submit auto-prevents default form navigation.
	addTask := func() {
		title := draft.Peek()
		if title == "" {
			return
		}
		id := nextID.Peek()
		nextID.Set(id + 1)
		tasks.Append(TaskItem{ID: id, Title: title})
		draft.Set("")
	}

	return h.Main(
		tw.Class("flex flex-col gap-4 p-6 max-w-lg"),
		h.P(
			h.T("Count: "),
			h.Span(h.TextInt(count.Get)),
			h.T(" (2x = "),
			h.Span(h.TextInt(doubled.Get)),
			h.T(")"),
		),
		h.Button(
			tw.Class("px-3 py-1 rounded bg-blue-600 text-white cursor-pointer"),
			h.Type("button"),
			h.Click(func() { count.Update(func(n int) int { return n + 1 }) }),
			h.T("+1"),
		),
		h.Form(
			tw.Class("flex gap-2"),
			h.Submit(addTask),
			h.Input(
				tw.Class("border rounded px-2 py-1 flex-1"),
				h.Type("text"),
				h.BindValue(draft),
			),
			h.Button(
				tw.Class("px-3 py-1 rounded bg-slate-800 text-white cursor-pointer"),
				h.Type("submit"),
				h.T("Add"),
			),
		),
		h.Ul(
			tw.Class("flex flex-col gap-1"),
			h.For(tasks, func(_ context.Context, item rx.Read[TaskItem], _ rx.Read[int]) h.Node {
				id := item.Peek().ID
				return h.Li(
					tw.Class("flex justify-between items-center"),
					h.Span(h.Text(func(t *rx.Track) string { return item.Get(t).Title })),
					h.Button(
						h.Type("button"),
						h.Click(func() { tasks.RemoveKey(id) }),
						h.T("Remove"),
					),
				)
			}),
		),
	)
}
```

### Bonus: Migrating Reducer State to `rx.NewStore` + `rx.Field`

Replace `UseReducer` switch boilerplate with a typed store and field lenses so updating one field notifies only readers of that field:

```go
package after

import "github.com/monstercameron/GoWebFrameWerks/rx"

type FilterState struct {
	Query      string
	OnlyActive bool
}

var queryLens = rx.NewLens(
	func(s FilterState) string { return s.Query },
	func(s *FilterState, v string) { s.Query = v },
)

func NewFilterFields() (*rx.Store[FilterState], *rx.FieldSignal[string]) {
	store := rx.NewStore(FilterState{})
	query := rx.Field(store, queryLens)
	return store, query
}
```

---

## Incremental Migration Checklist

1. **Scaffold & check toolchain:** Run `fw doctor` and inspect [docs/01-getting-started.md](01-getting-started.md).
2. **Replace state & memos first:** Convert `UseState` → `rx.New`, `UseMemo` → `rx.NewMemo`, and `UseReducer` → `rx.NewStore` + `rx.Field`. Remove all manual dependency arrays.
3. **Convert effects & context:** Replace `UseEffect` with `rx.Effect` (client-only) or `rx.WatchSync` (SSR + client). Move global state into `rx.NewKey[T]()` + `rx.Provide`/`rx.Use`.
4. **Update view builders:** Replace `html.*` with `h.*`, wrap text in `h.T(...)`, switch lists to `rx.NewKeyedList` + `h.For`, and replace bare Go `if` on reactive values with `h.If`.
5. **Move network calls to typed RPC:** Replace manual `fetch` wrappers with `rpc.Query` / `rpc.Action` and `ActionDef.Bind(ctx)`.
6. **Verify with tests and static checks:** Write component tests with `testkit.New(t)` / `testkit.Mount(t, render)` plus `env.AssertNoLeaks()`, then run `fw vet --json` and `fw doclint --json`.
