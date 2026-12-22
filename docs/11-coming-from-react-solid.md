# 11 — Coming from React 19 or SolidJS

If you already know React 19 or SolidJS, you can transfer almost all of your frontend intuition to GoWebFrameWerks in minutes. Architecturally, GoWebFrameWerks is closest to **SolidJS** (components run once, fine-grained signals mutate cached DOM nodes directly with zero Virtual DOM diffing), adapted to idiomatic **Go** with explicit `*rx.Track` dependency tracking, `context.Context`-scoped lifetimes, and zero-codegen full-stack RPC.

---

## Complete Concept Mapping Table

| Concept | React 19 | SolidJS | GoWebFrameWerks |
| --- | --- | --- | --- |
| **Component execution** | Re-runs on every state change (VDOM diff) | Runs once on mount | Runs once on mount (`func(context.Context) h.Node`) |
| **State** | `useState(init)` | `createSignal(init)` | `rx.New(init)` / `rx.NewEqual(init, eq)` |
| **Nested / structured store** | `useReducer` / Zustand / Immer | `createStore(init)` | `rx.NewStore(init)` + `rx.NewLens` + `rx.Field` / `rx.KeyedField` |
| **Reading state** | `count` (plain value) | `count()` (hidden global observer) | `count.Get(t)` (explicit `*rx.Track`) / `count.Peek()` (untracked) |
| **Updating state** | `setCount(v)` / `setCount(n => n + 1)` | `setCount(v)` / `setCount(n => n + 1)` | `count.Set(v)` / `count.Update(func(n int) int { ... })` |
| **Derived state** | `useMemo(() => ..., [deps])` | `createMemo(() => ...)` | `rx.NewMemo(ctx, func(t *rx.Track) T { ... })` |
| **Post-mount side effect** | `useEffect(() => { ... return cleanup }, [deps])` | `createEffect(() => { onCleanup(...) })` | `rx.Effect(ctx, func(effCtx context.Context, t *rx.Track) { t.OnCleanup(...) })` (client-only, skipped on SSR) |
| **Sync DOM / SSR watcher** | `useLayoutEffect` (client-only) | `createRenderEffect` | `rx.WatchSync(ctx, func(t *rx.Track) { ... })` (runs on both SSR and client) |
| **Batching** | Automatic in React 18+ | `batch(() => ...)` | `rx.Batch(ctx, func() { ... })` (automatic inside DOM event handlers) |
| **Keyed lists** | `items.map(x => <Row key={x.id} />)` | `<For each={items()}>{...}</For>` | `rx.NewKeyedList(items, keyFn)` + `h.For(list, func(rowCtx, item, idx) h.Node)` |
| **O(1) list selection** | Manual `React.memo` + prop drilling | `createSelector(selectedId)` | `sel := rx.NewSelector(ctx, selected.Get)` + `sel.IsSelected(t, rowID)` |
| **Conditional rendering** | `{ok ? <A /> : <B />}` | `<Show when={ok()} fallback={<B />}><A /></Show>` | `h.If(cond, thenFn)` / `h.IfElse(cond, thenFn, elseFn)` / `h.Switch(...)` |
| **Context / DI** | `createContext` + `<Ctx.Provider>` + `use(Ctx)` | `createContext` + `useContext` | `rx.NewKey[T]()` + `rx.Provide(ctx, key, val)` + `rx.Use(ctx, key)` |
| **Refs & DOM mount** | `useRef` + `ref={r}` + `useEffect` | `let el; <div ref={el} />` + `onMount` | `var ref h.ElRef` + `h.Ref(&ref)` + `h.OnMount(func(mCtx, el) { ... })` |
| **Portals & Error boundaries** | `createPortal` / class `ErrorBoundary` | `<Portal>` / `<ErrorBoundary>` | `h.Portal(selector, child)` / `h.ErrorBoundary(fallback, child)` |
| **Routing** | React Router / Next.js App Router | `@solidjs/router` | `router.New()` (`ServeMux` precedence, `Layout`, `Prefix`, `WithGuard`, `Loaded`, `KeepAlive`, `LazyBinary`) |
| **Forms & validation** | `useActionState` / React Hook Form + Zod | Custom / Modular Forms | `validate.NewSchema[T]` (shared client+server) + `validate.NewForm` + `form.ApplyRPCError(err)` |
| **Data fetching & Suspense** | `use(promise)` + `<Suspense>` / TanStack Query | `createResource` + `<Suspense>` | `rpc.Query.Resource` / `rx.NewResourceSource` + `h.Suspense` + `h.Await` |
| **Mutations** | `useActionState` / `useTransition` | `useAction` / `action` | `rx.NewAction` / `rpc.Action.Bind(ctx)` (`Submit`, `IsPending(t)`, `Value(t)`, `Err(t)`) |
| **Styling** | CSS Modules / Tailwind / StyleX | Tailwind / Vanilla Extract | 7-layer `css.Style` + `css.When` + `css.BindPx` or Strict-CSP `css/tw` (`tw.Use`, `tw.Class`) |
| **Accessibility** | Radix UI / React Aria | Kobalte / Corvu | Built-in `a11y` (`UseID`, `Announce`, `FocusTrap`, `NewDialog`, `NewTabs`, `NewMenu`, `NewCombobox`, `NewTooltip`) |
| **Testing** | Vitest + React Testing Library | Vitest + `@solidjs/testing-library` | Built-in `testkit` (`ByRole`, `ByLabel`, `ByTestID`, `HydrateSSR`, `MockQuery`, `DeferredAction`, `AssertNoLeaks`) |

---

## Key Mental Shifts

1. **No dependency arrays (`[a, b]`) and no stale closures:** `rx.NewMemo`, `rx.WatchSync`, and `rx.Effect` automatically subscribe to every signal read via `sig.Get(t)` on each run.
2. **No `React.memo` boilerplate:** Because parent components never re-render when child signals change, fine-grained updates are O(1) by default.
3. **Explicit `t *rx.Track` instead of magic ambient tracking:** Unlike SolidJS's global signal stack, Go passes `t *rx.Track` explicitly. This eliminates accidental tracking across goroutines or concurrent SSR requests.
4. **One language across server, client, and tests:** Your validation schemas, RPC types, and UI components are plain Go packages with zero JSON schema drift and zero `node_modules` bundler pipeline.

---

## Side-by-Side Code Comparisons

### 1. Counter with Derived Value

**React 19 (TSX):**

```tsx
import { useState, useMemo } from "react";

export function Counter() {
  const [count, setCount] = useState(0);
  const doubled = useMemo(() => count * 2, [count]);

  return (
    <section>
      <p>
        Count: {count} (2x = {doubled})
      </p>
      <button type="button" onClick={() => setCount((n) => n + 1)}>
        +1
      </button>
    </section>
  );
}
```

**SolidJS (TSX):**

```tsx
import { createSignal, createMemo } from "solid-js";

export function Counter() {
  const [count, setCount] = createSignal(0);
  const doubled = createMemo(() => count() * 2);

  return (
    <section>
      <p>
        Count: {count()} (2x = {doubled()})
      </p>
      <button type="button" onClick={() => setCount((n) => n + 1)}>
        +1
      </button>
    </section>
  );
}
```

**GoWebFrameWerks (Go):**

```go
package compare

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func Counter(ctx context.Context) h.Node {
	count := rx.New(0)
	doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
		return count.Get(t) * 2
	})

	return h.Section(
		h.P(
			h.T("Count: "),
			h.Span(h.TextInt(count.Get)),
			h.T(" (2x = "),
			h.Span(h.TextInt(doubled.Get)),
			h.T(")"),
		),
		h.Button(
			h.Type("button"),
			h.Click(func() { count.Update(func(n int) int { return n + 1 }) }),
			h.T("+1"),
		),
	)
}
```

---

### 2. Keyed Filtered List with O(1) Row Selection

**React 19 (TSX):**

```tsx
import { memo, useMemo, useState } from "react";

type Item = { id: number; name: string };

const Row = memo(function Row({
  item,
  selected,
  onSelect,
}: {
  item: Item;
  selected: boolean;
  onSelect: (id: number) => void;
}) {
  return (
    <li aria-selected={selected} onClick={() => onSelect(item.id)}>
      {item.name}
    </li>
  );
});

export function FilterableList({ items }: { items: Item[] }) {
  const [query, setQuery] = useState("");
  const [selectedId, setSelectedId] = useState(-1);

  const visible = useMemo(
    () => items.filter((it) => it.name.toLowerCase().includes(query.toLowerCase())),
    [items, query],
  );

  return (
    <div>
      <input value={query} onChange={(e) => setQuery(e.target.value)} />
      <ul>
        {visible.map((item) => (
          <Row
            key={item.id}
            item={item}
            selected={selectedId === item.id}
            onSelect={setSelectedId}
          />
        ))}
      </ul>
    </div>
  );
}
```

**GoWebFrameWerks (Go):**

```go
package compare

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type ListItem struct {
	ID   int
	Name string
}

func FilterableList(ctx context.Context, all []ListItem) h.Node {
	query := rx.New("")
	selectedID := rx.New(-1)
	isSelected := rx.NewSelector(ctx, selectedID.Get) // O(1): only old & new row update
	visible := rx.NewKeyedList(all, func(it ListItem) int { return it.ID })

	rx.WatchSync(ctx, func(t *rx.Track) {
		q := strings.ToLower(query.Get(t))
		if q == "" {
			visible.SetAll(all)
			return
		}
		filtered := make([]ListItem, 0, len(all))
		for _, it := range all {
			if strings.Contains(strings.ToLower(it.Name), q) {
				filtered = append(filtered, it)
			}
		}
		visible.SetAll(filtered)
	})

	return h.Div(
		h.Input(h.Type("search"), h.BindValue(query)),
		h.Ul(
			h.For(visible, func(_ context.Context, item rx.Read[ListItem], _ rx.Read[int]) h.Node {
				id := item.Peek().ID
				return h.Li(
					css.When(func(t *rx.Track) bool { return isSelected.IsSelected(t, id) }, css.Bg("#dbeafe")),
					h.BindAttr("aria-selected", func(t *rx.Track) string {
						if isSelected.IsSelected(t, id) {
							return "true"
						}
						return "false"
					}),
					h.Click(func() { selectedID.Set(id) }),
					h.Text(func(t *rx.Track) string { return item.Get(t).Name }),
				)
			}),
		),
	)
}
```

---

### 3. Async Resource + Suspense + Error Boundary

**SolidJS (TSX):**

```tsx
import { createSignal, createResource, Suspense, ErrorBoundary } from "solid-js";

async function fetchProfile(id: string): Promise<{ name: string }> {
  const res = await fetch(`/api/users/${id}`);
  if (!res.ok) throw new Error("failed to load profile");
  return res.json();
}

export function ProfileCard() {
  const [userId, setUserId] = createSignal("ada");
  const [profile] = createResource(userId, fetchProfile);

  return (
    <ErrorBoundary fallback={(err, reset) => <button onClick={reset}>Retry: {err.message}</button>}>
      <button onClick={() => setUserId("grace")}>Switch to Grace</button>
      <Suspense fallback={<p>Loading profile...</p>}>
        <h2>{profile()?.name}</h2>
      </Suspense>
    </ErrorBoundary>
  );
}
```

**GoWebFrameWerks (Go):**

```go
package compare

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Profile struct {
	Name string
}

func ProfileCard(ctx context.Context, fetchProfile func(context.Context, string) (Profile, error)) h.Node {
	userID := rx.New("ada")
	profile := rx.NewResourceSource(
		ctx,
		userID.Get,
		fetchProfile,
		rx.WithKey[Profile]("active-profile"),  // reused at hydration from __fw_boot
		rx.WithCodec[Profile](rpc.JSONCodec()), // how the value is stored there
	)

	return h.ErrorBoundary(
		func(err error, reset func()) h.Node {
			return h.Button(h.Type("button"), h.Click(reset), h.T("Retry: "+err.Error()))
		},
		func(_ context.Context) h.Node {
			return h.Section(
				h.Button(h.Type("button"), h.Click(func() { userID.Set("grace") }), h.T("Switch to Grace")),
				h.Suspense(
					h.P(h.T("Loading profile...")),
					func(_ context.Context) h.Node {
						return h.Await(profile, func(_ context.Context, p rx.Read[Profile]) h.Node {
							return h.H2(h.Text(rx.View(p.Get, func(pr Profile) string { return pr.Name })))
						})
					},
				),
			)
		},
	)
}
```

When rendered under `app.SSRStream`, `h.Suspense` + `h.Await` automatically streams the resolved HTML chunk over the open HTTP response as soon as `fetchProfile` completes, and `rx.WithKey` with a codec embeds the result in `__fw_boot` so the client skips re-fetching on hydration.

---

**Previous:** [&larr; 10 — End-to-End Full-Stack Tutorial](10-end-to-end-tutorial.md) &middot; **Next:** [12 — Security Threat Model &rarr;](12-security-threat-model.md) &middot; **Naming:** [API naming scheme](api-naming.md) &middot; **Up:** [Documentation Index](README.md)
