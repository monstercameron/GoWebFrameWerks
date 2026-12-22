# 15 — Component Patterns & Architecture

This guide is the canonical, opinionated playbook for structuring GoWebFrameWerks components, choosing props and state primitives, splitting large views, and composing headless widgets. Follow these rules by default — whether you are writing components by hand or generating them with a coding agent.

---

## 1. Props Decision Table (The Golden Rule)

Because components run **once on mount** (see [00 — Core Concepts](00-concepts.md)), your prop types define the exact reactivity contract between parent and child:

| Prop Kind | Go Type | Use When | Avoid When |
| --- | --- | --- | --- |
| **Static config** | `string`, `int`, `bool` | Value never changes after mount (`id`, `label`, `placeholder`). | Value can change after mount (static reads freeze forever). |
| **Reactive read (default)** | `rx.Getter[T]` | **Default for reactive read-only props** (`title rx.Getter[string]`, `open rx.Getter[bool]`). Accepts `sig.Get`, `memo.Get`, `rx.Not(...)`, or an inline closure without coupling the child to signal storage. | Child also needs untracked `Peek()` inside event handlers. |
| **Tracked + untracked read** | `rx.Read[T]` | Child needs **both** reactive `Get(t)` in bindings and untracked `Peek()` in handlers (e.g., `h.For` row items or reading current state on click). | Child only binds reactive DOM output (`rx.Getter[T]` is simpler). |
| **Events / mutations** | `func()`, `func(T)` | Data-down, events-up callbacks (`onSave func()`, `onSelect func(id string)`). Parent owns mutation logic and batching. | Controlled two-way input editing where `rx.Writable[T]` is cleaner. |
| **Two-way field binding** | `*rx.Signal[T]` or `rx.Writable[T]` | **ONLY** for controlled input/field bindings (`h.BindValue` / `h.BindValue`, `h.BindChecked`, `h.BindSelect`) where the child owns editing a signal, store field, or keyed lens. | Read-only display props — accepting `*rx.Signal[T]` locks callers out of `Memo`, `rx.Not`, or derived closures. |

Prefer `rx.Writable[T]` over `*rx.Signal[T]` in reusable inputs: it is satisfied automatically by `*rx.Signal[T]`, `*rx.Store[T]`, `*rx.FieldSignal[T]`, `*rx.KeyedFieldSignal[T]`, and `*storage.StoredSignal[T]`.

---

## 2. Choosing the Right State Primitive

| State Shape | Primitive | Why |
| --- | --- | --- |
| **Single scalar** | `rx.New(v)` (`*rx.Signal[T]`) | Zero overhead for flags, active IDs, search queries, counts. |
| **Structured record / editor form** | `rx.NewStore(initial)` + `rx.NewLens` + `rx.Field` (and `rx.ComposeLens`) | Zero-reflection fine-grained field updates: mutating one field notifies only its subscribers; whole-record `Set`/`Update` fans out atomically without glitches. |
| **Editing the active list row** | `rx.KeyedField(ctx, list, selectedID.Get, lens)` | Binds an `<input>`/`<textarea>` via `h.BindValue` straight into the selected `KeyedList` row — **no hand-synced mirror signals or `WatchSync` glue**. |
| **Keyed list + selection** | `rx.NewKeyedList` + `rx.NewSelector` | O(1) keyed DOM reconciliation in `h.For` and O(1) selection updates (`sel.IsSelected(t, id)` updates only the 2 changing rows). |
| **Persisted UI preferences** | `storage.LocalSignal` | Reactive `localStorage`-backed `*storage.StoredSignal[T]` (`rx.Writable[T]`) with zero-reflection codecs and cross-tab sync. |
| **Crash-safe unsaved draft** | `storage.NewDraft` | Synchronous `localStorage` draft buffer that survives reloads and tab crashes until committed. |
| **Offline-first collections** | `idb.OpenWithFallback` + `idb.NewCollection` | Typed IndexedDB store with graceful in-memory fallback (private browsing / native tests), serialized write queues, and live reactive `KeyedList` projection. |

```go
package patterns

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Profile struct{ Name, Email string }

var (
	nameLens  = rx.NewLens(func(p Profile) string { return p.Name }, func(p *Profile, v string) { p.Name = v })
	emailLens = rx.NewLens(func(p Profile) string { return p.Email }, func(p *Profile, v string) { p.Email = v })
)

func ProfileForm(store *rx.Store[Profile]) h.Node {
	return h.Form(
		h.Input(h.Type("text"), h.BindValue(rx.Field(store, nameLens))),
		h.Input(h.Type("email"), h.BindValue(rx.Field(store, emailLens))),
	)
}
```

---

## 3. Where State Should Live (The 3-Tier Rule)

1. **Local to one component -> local variables inside the component function.**
   Because components never re-run, local `rx.New(...)`, `rx.NewMemo(...)`, and `a11y.NewDialog(...)` values live for the exact lifetime of that component's `*rx.Owner`. Never allocate a struct just to wrap 2 local signals.
2. **Shared across 2–4 sibling sub-components -> a thin parent coordinator struct.**
   The parent owns source-of-truth state (`KeyedList`, `selectedID`, `Store`, persistence handles) and passes `rx.Getter[T]`, `rx.Writable[T]` (for controlled inputs), and callbacks down to stateless child views.
3. **App- or route-wide cross-cutting services -> `rx.Provide` / `rx.Use` (or `rx.MustUse`).**
   Use typed `rx.NewKey[T]()` keys for theme, auth, worker pools, or RPC clients. **Never declare package-level mutable signals** — they bleed state across concurrent SSR requests and are blocked by `fw vet` (`FW-VET-GLOBAL-SIGNAL`).
   Values a component adds with `rx.Provide`, `i18n.WithLocale` or `context.WithValue` reach a conditional or list branch only when the branch's node is wrapped: `h.WithContext(ctx, h.If(open, func(ctx context.Context) h.Node { ... }))`. Without the wrapper the branch callback gets the renderer's context and falls back to the defaults; `fw vet` reports the shadowed `ctx` as `FW-VET-BRANCH-CTX`.

```go
package patterns

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type ThemeService struct{ Dark *rx.Signal[bool] }

var themeKey = rx.NewKey[*ThemeService]()

func WithTheme(ctx context.Context) context.Context {
	return rx.Provide(ctx, themeKey, &ThemeService{Dark: rx.New(false)})
}

func IsDarkMode(ctx context.Context) rx.Getter[bool] {
	if svc, ok := rx.Use(ctx, themeKey); ok {
		return svc.Dark.Get
	}
	return func(_ *rx.Track) bool { return false }
}
```

---

## 4. Splitting a Large Component (Before -> After)

**Rule of thumb:** Split a component when its struct exceeds **~6 fields** or mixes distinct UI zones (Menubar, List, Editor, StatusBar, Dialogs).

- **Before (anti-pattern):** One 15-field struct with mirror `titleSig`/`bodySig` signals hand-synced back into a `KeyedList` via `rx.WatchSync`, and every toolbar, list row, editor, and modal crammed into one render method.
- **After (idiomatic):** A thin `journalApp` coordinator holds only the source-of-truth primitives and `rx.KeyedField` lenses, passing `rx.Getter`, callbacks, and `rx.Writable[string]` to focused sub-views:

```go
package patterns

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Note struct{ ID, Title, Body string }

var (
	noteTitleLens = rx.NewLens(func(n Note) string { return n.Title }, func(n *Note, v string) { n.Title = v })
	noteBodyLens  = rx.NewLens(func(n Note) string { return n.Body }, func(n *Note, v string) { n.Body = v })
)

type journalApp struct {
	entries    *rx.KeyedList[string, Note]
	selectedID *rx.Signal[string]
	selected   *rx.Selector[string]
	titleField *rx.KeyedFieldSignal[string]
	bodyField  *rx.KeyedFieldSignal[string]
}

func JournalView(ctx context.Context) h.Node {
	entries := rx.NewKeyedList([]Note{{ID: "1", Title: "Welcome"}}, func(n Note) string { return n.ID })
	selectedID := rx.New("1")
	j := &journalApp{
		entries:    entries,
		selectedID: selectedID,
		selected:   rx.NewSelector(ctx, selectedID.Get),
		titleField: rx.KeyedField(ctx, entries, selectedID.Get, noteTitleLens),
		bodyField:  rx.KeyedField(ctx, entries, selectedID.Get, noteBodyLens),
	}
	charCount := rx.NewMemo(ctx, func(t *rx.Track) int { return len(j.bodyField.Get(t)) })

	return h.Div(
		tw.Class("flex h-full"),
		entryListView(j.entries, j.selected, j.selectedID.Set),
		editorView(j.titleField, j.bodyField),
		statusBarView(j.entries.Len, charCount.Get),
	)
}

func entryListView(entries *rx.KeyedList[string, Note], selected *rx.Selector[string], onSelect func(string)) h.Node {
	return h.Aside(
		tw.Class("w-60 border-r"),
		h.Ul(h.For(entries, func(_ context.Context, item rx.Read[Note], _ rx.Read[int]) h.Node {
			id := item.Peek().ID
			return h.Li(h.Button(
				h.Type("button"),
				h.BindAttr("aria-current", func(t *rx.Track) string {
					if selected.IsSelected(t, id) {
						return "true"
					}
					return ""
				}),
				h.Click(func() { onSelect(id) }),
				h.Text(func(t *rx.Track) string { return item.Get(t).Title }),
			))
		})),
	)
}

func editorView(title, body rx.Writable[string]) h.Node {
	return h.Main(
		tw.Class("flex flex-1 flex-col gap-2"),
		css.Padding(css.Px(16)),
		h.Input(h.Type("text"), h.Placeholder("Title"), h.BindValue(title)),
		h.Textarea(h.Placeholder("Write here..."), h.BindValue(body)),
	)
}

func statusBarView(noteCount, charCount rx.Getter[int]) h.Node {
	return h.Footer(
		tw.Class("flex gap-4 text-xs"),
		h.Span(h.T("Notes: "), h.TextInt(noteCount)),
		h.Span(h.Text(func(t *rx.Track) string { return "Chars: " + strconv.Itoa(charCount(t)) })),
	)
}
```

---

## 5. Composition, Mount Timing & Headless Widgets

- **Single-item `a11y` & `h.Group`:** Pass `d.Dialog()`, `d.Backdrop()`, `d.Title()`, `m.Trigger()`, `m.Menu()`, `m.Item(i)`, and `h.Group(...)` inline — never write slice concatenation helpers around `[]h.Item` `*Attrs()` results.
- **Mix `tw` and `css` freely:** `tw.Class(...)`, `tw.Md(...)`, `css.Style(...)`, and bare `css.Rule` (`css.Padding(...)`, `css.Bg("linear-gradient(...)")`, `css.FontFamily(...)`) all implement `h.Item` and merge last-write-wins across deterministic `@layer` buckets.
- **Focus after conditional mount (`h.If`):** Mount dialogs and popovers conditionally with `h.If`, then focus via `h.OnMount` or `rx.AfterCommit(ctx, el.Focus)` — never keep hidden DOM trees mounted just to preserve `*h.ElRef`.
- **Global shortcuts, autosave & cleanup:** Use `h.Shortcut("Mod+S", ...)`, `h.OnDocument`, `rx.NewDebouncer` / `rx.AutoSave`, and `app.OnBeforeUnload` — all clean up automatically when the owning `*rx.Owner` disposes. Always wrap `auto.SaveNow()` and `auto.Flush()` inside `app.Go(ctx, func(context.Context) { ... })` when called from DOM event handlers (`h.Click`, `h.Shortcut`, `h.OnDocument`) so blocking saves never deadlock the JS/Wasm event loop. Because `app.OnBeforeUnload` runs synchronously on `beforeunload`, only wire `auto.Flush` to `app.OnBeforeUnload` when `save` performs strictly synchronous writes (such as `storage.NewDraft` / `localStorage`) — never async IndexedDB or network calls.

```go
package patterns

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func QuickFindAndAutoSave(ctx context.Context, draft rx.Getter[string], save func(context.Context, string) error) h.Node {
	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true})
	query := rx.New("")
	auto := rx.AutoSave(ctx, draft, 400*time.Millisecond, save)
	// OnBeforeUnload executes synchronously during beforeunload: only wire Flush
	// here when save is strictly synchronous (e.g., storage.NewDraft / localStorage).
	app.OnBeforeUnload(ctx, auto.Flush)

	surface := h.Group(
		tw.Class("rounded-lg p-4 shadow-lg"),
		tw.Md(css.Padding(css.Px(24))),
		css.Bg("linear-gradient(180deg, #ffffff 0%, #f8fafc 100%)"),
		css.FontFamily("system-ui, sans-serif"),
	)

	return h.Div(
		h.Shortcut("Mod+S", func(_ h.Event) {
			app.Go(ctx, func(context.Context) { auto.SaveNow() })
		}),
		h.Shortcut("Mod+K", func(_ h.Event) { dlg.Show() }),
		h.OnDocument("visibilitychange", func(_ h.Event) {
			app.Go(ctx, func(context.Context) { auto.Flush() })
		}),
		h.Button(
			h.Type("button"),
			h.DisabledIf(rx.Not(auto.IsDirty)),
			h.Click(func() { app.Go(ctx, func(context.Context) { auto.SaveNow() }) }),
			h.T("Save"),
		),
		h.If(dlg.IsOpen, func(_ context.Context) h.Node {
			return h.Div(
				dlg.Backdrop(),
				h.Div(
					dlg.Dialog(),
					surface,
					h.H2(dlg.Title(), h.T("Quick Find")),
					h.Input(
						h.Type("search"),
						h.BindValue(query),
						h.OnMount(func(mCtx context.Context, el *h.ElRef) { rx.AfterCommit(mCtx, el.Focus) }),
					),
				),
			)
		}),
	)
}
```

---

## 6. Children & Named Slots Convention (`CMP-14`)

Because GoWebFrameWerks has no JSX/template compiler, choose one of three canonical Go signatures depending on whether a component forwards static nodes, mixed `h.Item`s, or owner-scoped lazy content:

1. **Single or variadic children (`children ...h.Node` or `items ...h.Item`):**
   - Use `items ...h.Item` when callers should be able to pass styles (`css.Rule`, `tw.Class`), attributes (`h.TestID`), event handlers, and child nodes together; wrap them with `h.Group(items...)`.
   - Use `children ...h.Node` (or `child h.Node`) when the wrapper accepts strictly child elements/text and convert or spread via `h.Group(...)` / `h.Fragment(...)`.
2. **Lazy / owner-scoped child factories (`func(ctx context.Context) h.Node`):**
   - Essential whenever children mount conditionally or inside a **child `*rx.Owner`** — such as modal bodies (`h.If`), tab panels (`h.Switch`), `h.ErrorBoundary`, `h.Suspense`, or `h.Portal`. Passing a factory guarantees signals, memos, effects, and `rx.OnCleanup` inside the slot bind to the child owner and dispose cleanly on unmount.
3. **Named slots struct (`Header`, `Footer`, `Actions`, `Body`):**
   - Group multi-region layouts (dialogs, cards, drawers, page shells) into a plain Go props struct with optional `h.Node` slots, `[]h.Item` action slices, and `func(context.Context) h.Node` lazy bodies, defaulting nil slots to `h.None()`.

```go
package patterns

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// 1. Variadic h.Item wrapper (accepts styles, attrs, events, and child nodes):
func Panel(items ...h.Item) h.Node {
	return h.Section(
		tw.Class("rounded-lg border p-4"),
		h.Group(items...),
	)
}

// 2. Variadic h.Node children wrapper:
func Stack(gap css.Length, children ...h.Node) h.Node {
	items := make([]h.Item, len(children))
	for i, c := range children {
		items[i] = c
	}
	return h.Div(css.DisplayFlex(), css.FlexCol(), css.Gap(gap), h.Group(items...))
}

// 3. Named slots + lazy owner-scoped Body factory:
type ModalCardProps struct {
	Title   string
	Open    rx.Getter[bool]
	Header  h.Node
	Footer  h.Node
	Actions []h.Item
	Body    func(ctx context.Context) h.Node
}

func ModalCard(p ModalCardProps) h.Node {
	header := p.Header
	if header == nil {
		header = h.H3(tw.Class("font-semibold"), h.T(p.Title))
	}
	footer := p.Footer
	if footer == nil {
		footer = h.None()
	}
	return h.If(p.Open, func(slotCtx context.Context) h.Node {
		var body h.Node = h.None()
		if p.Body != nil {
			// Body receives slotCtx so child effects/cleanups dispose when Open becomes false.
			body = p.Body(slotCtx)
		}
		return Panel(
			h.Header(tw.Class("flex items-center justify-between"), header, h.Div(h.Group(p.Actions...))),
			h.Div(body),
			h.Footer(footer),
		)
	})
}
```

---

**Previous:** [&larr; 14 — Chrome DevTools, Replay &amp; Debugging Guide](14-devtools-and-debugging.md) &middot; **Up:** [Documentation Index](README.md)
