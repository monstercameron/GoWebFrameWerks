# Building an Average Web App: One Blessed API Per Job

GoWebFrameWerks ships a large platform surface, but most everyday applications only need **one canonical API per job**. Start with the blessed defaults below so humans and LLM agents pick the right primitive on the first try.

- See [Core Concepts](00-concepts.md) for the mental model (`Get(t)` vs. `Peek()`, components run once, `Owner` cleanup).
- See [API Design Policy](API_DESIGN_POLICY.md) for the full Core vs. Advanced matrix and SemVer stability tiers.
- See [Component Patterns](15-component-patterns.md), [Cookbook](16-cookbook.md), and [llms.txt](../llms.txt) for deeper recipes.
- See [API naming scheme](api-naming.md) to predict a name and its parameter order from the rules.

## Quick-Lookup Table

| Job | One Blessed API | Step Up Only When... |
| --- | --- | --- |
| **1. App State & DI** | `app.WithProvideFactory(key, func(ctx) *AppState)` + `rx.MustUse(ctx, key)` | You need per-route overrides (`rx.Provide`) or optional lookups (`rx.Use`) |
| **2. Typed Forms & Validation** | `validate.NewTypedForm` + `validate.RegisterField` + `h.BindField` + `h.FieldError` + `form.Submit` | You need cross-field async debounced validators (`validate.NewAsyncValidator`) |
| **3. Fetching & Mutations** | `rpc.ProvideQueryCache` + `rpc.UseQuery` + `rpc.UseMutation` (`WithInvalidates`, `WithOptimistic`) | You need cursor pagination (`rpc.UsePagedQuery`), uploads (`rpc.RegisterUpload`), or streams |
| **4. Conditions & Lists** | `h.If`, `h.ForEach` (keyed) / `h.ForValues` (plain slice), `rx.NewDerivedListWithState` | 1,000+ rows: `virtual.List` (`Height: css.Px(...)`); 100k–1M tabular rows: `column.NewTable` |
| **5. Reactive Text & Projections** | `h.Text(fn)`, `h.TextInt(g)`, `rx.View(g, fn)` | Go 1.27+ generic methods under `-tags fwexp` ([Experimental APIs](EXPERIMENTAL_GO_APIS.md)) |
| **6. Overlays (Dialogs, Menus, Selects)** | `a11y.NewDialog` + `dlg.Panel(...)`, `a11y.NewMenu` + `menu.Panel(...)` / `a11y.MenuButton`, `a11y.NewCombobox` + `cb.Panel(...)` / `a11y.Select` | Custom focus traps or nested context menus (`a11y.FocusTrap`, `a11y.NewContextMenu`) |
| **7. Undo / Redo** | `rx.NewCommandHistory(ctx)` (default 1,000 entries, `WithMaxHistory(0)` for unlimited, `Batch(label, fn)`, `CanUndo`/`CanRedo` as method values) | Small whole-value snapshots (`rx.NewHistory`) |
| **8. Offline Persistence & Multi-Tab Sync** | `idbsync.NewSyncedList` | Custom transactions or existing stores (`idb.NewKeyedCollection` with `ExistingList` + `PutMany`/`Replace`) |
| **9. Typed Layout & Styling** | `css/tw` (`tw.Class`) + typed `css.GridColsTracks(css.PxTrack(240), css.MinMax(css.PxTrack(0), css.Fr(1)))` | Custom `@layer` themes, keyframes, or dynamic CSS custom properties (`css.BindPx`/`BindProp`) |
| **10. Exposing Hooks to JS / Tests** | `app.ExposeNamespace(ctx, "myapp", "status", fn)` | Flat global hook (`app.Expose(ctx, name, fn)` on `window.__FW_EXPOSED__`) |

---

## 1. App State & Dependency Injection

Allocate app-wide state once per app instance (or once per SSR request) using `app.WithProvideFactory` so constructors that need an `rx.Owner`-backed context (`rx.NewMemo`, `rx.NewDerivedList`, `rx.NewCommandHistory`, `rx.OnCleanup`) work in one call. Read it anywhere with `rx.MustUse`.

```go
package myapp

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type AppState struct {
	UserName *rx.Signal[string]
	History  *rx.CommandHistory
}

var AppStateKey = rx.NewKey[*AppState]()

func NewApp(mux *router.Mux) *app.App {
	return app.New(
		mux,
		app.WithProvideFactory(AppStateKey, func(ctx context.Context) *AppState {
			return &AppState{
				UserName: rx.New("Guest"),
				History:  rx.NewCommandHistory(ctx),
			}
		}),
	)
}

func useState(ctx context.Context) *AppState {
	return rx.MustUse(ctx, AppStateKey)
}
```

## 2. Typed Forms & Validation

Use `validate.NewTypedForm` with `validate.RegisterField`, bind inputs with `h.BindField`, render inline errors with `h.FieldError`, and handle validated submissions through `form.Submit`.

```go
type ProfileInput struct {
	Name  string
	Email string
}

var (
	nameLens = rx.NewLens(
		func(p ProfileInput) string { return p.Name },
		func(p *ProfileInput, v string) { p.Name = v },
	)
	emailLens = rx.NewLens(
		func(p ProfileInput) string { return p.Email },
		func(p *ProfileInput, v string) { p.Email = v },
	)
)

func ProfileForm(ctx context.Context, onSave func(context.Context, ProfileInput) error) h.Node {
	form := validate.NewTypedForm(ctx, ProfileInput{})
	nameField := validate.RegisterField(form, "name", nameLens, validate.Required("Name is required"))
	emailField := validate.RegisterField(form, "email", emailLens, validate.Email("Enter a valid email"))

	return h.Form(
		h.Submit(form.Submit(ctx, onSave)),
		h.Label(h.T("Name"), h.Input(h.Type("text"), h.BindField(nameField))),
		h.FieldError(nameField),
		h.Label(h.T("Email"), h.Input(h.Type("email"), h.BindField(emailField))),
		h.FieldError(emailField),
		h.Button(h.Type("submit"), h.T("Save")),
	)
}
```

## 3. Fetching & Mutations

Provide a request- or app-scoped query cache with `rpc.ProvideQueryCache`, fetch data with `rpc.UseQuery`, and mutate server state with `rpc.UseMutation` using `rpc.WithInvalidates` and `rpc.WithOptimistic` so dependent queries refresh cleanly without manual refetch boilerplate.

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
var (
	TasksQuery = rpc.Query[struct{}, []Task](api, "tasks.list", rpc.WithTags("tasks"))
	AddTask    = rpc.Action[TaskInput, Task](api, "tasks.add")
)

func TasksPanel(ctx context.Context) h.Node {
	ctx = rpc.ProvideQueryCache(ctx, rpc.NewQueryCache())
	tasks := rpc.UseQuery(ctx, TasksQuery, func(*rx.Track) struct{} { return struct{}{} })
	add := rpc.UseMutation(
		ctx,
		AddTask,
		rpc.WithInvalidates("tasks"),
		rpc.WithOptimistic[TaskInput, Task](func(in TaskInput) func() {
			// Apply optimistic update and return rollback closure on failure.
			return func() {}
		}),
	)

	return h.Div(
		h.Button(
			h.Type("button"),
			h.Click(func() { add.Run(TaskInput{Title: "Write docs"}) }),
			h.T("Add Task"),
		),
		h.Text(func(t *rx.Track) string {
			if tasks.IsLoading(t) {
				return "Loading..."
			}
			return "Loaded"
		}),
	)
}
```

## 4. Conditions & Lists

Pick the single right primitive for each scale tier:

- **Conditional UI:** `h.If`
- **Keyed reactive lists (`*rx.KeyedList`):** `h.ForEach`
- **Plain slices / derived slices:** `h.ForValues`
- **Filtered or sorted views:** `rx.NewDerivedListWithState` (incremental, avoids full `WatchSync` rebuilds)
- **1,000+ rows:** `virtual.List` with `Height: css.Px(...)` (pixel `Height` also initializes the initial viewport range when `ViewportHeight` is `0`)
- **100k–1M compact tabular datasets:** `column.NewTable` (`*column.Table` Struct-of-Arrays flat pointer-free slices for zero per-row GC scanning)

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
// Conditions, keyed lists, derived views, and plain slices.
func TaskListView(ctx context.Context, all *rx.KeyedList[int, Task], query *rx.Signal[string], tags []string) h.Node {
	visible := rx.NewDerivedListWithState(ctx, all, rx.DerivedListStateOptions[Task, string]{
		State: query.Get,
		Filter: func(item Task, q string) bool {
			return q == "" || strings.Contains(item.Title, q)
		},
	})
	return h.Div(
		h.If(func(t *rx.Track) bool { return visible.Len(t) == 0 }, func(_ context.Context) h.Node {
			return h.P(h.T("No matching tasks."))
		}),
		h.Ul(
			h.ForEach(visible, func(_ context.Context, item rx.Read[Task]) h.Node {
				return h.Li(h.Text(rx.View(item.Get, func(tk Task) string { return tk.Title })))
			}),
		),
		h.Div(
			h.ForValues(func(*rx.Track) []string { return tags }, func(_ context.Context, tag string) h.Node {
				return h.Span(h.T(tag))
			}),
		),
	)
}
```

For **1,000+ rows**, drop the list into `virtual.List` with a pixel `Height`:

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
func VirtualTasks(ctx context.Context, rows *rx.KeyedList[int, Task]) h.Node {
	return virtual.List(ctx, rows, virtual.Options{
		ItemHeight: 40,
		Height:     css.Px(480),
	}, func(_ context.Context, item rx.Read[Task], _ rx.Read[int]) h.Node {
		return h.Div(h.Text(rx.View(item.Get, func(tk Task) string { return tk.Title })))
	})
}
```

For **100k–1M compact tabular rows**, store flat columns in `column.NewTable`:

```go
tbl := column.NewTable(250_000)
ids := tbl.AddIntCol("id")
scores := tbl.AddFloatCol("score")
active := tbl.AddBoolCol("active")
row := tbl.AppendRow()
ids.Set(row, 1)
scores.Set(row, 98.5)
active.Set(row, true)
```

## 5. Reactive Text & Projections

Use the shortest reactive text helper that matches your source:

- `h.Text(g)` binds any `rx.Getter[string]`; a signal or memo is passed as `sig.Get`
- `h.TextInt(g)` binds any `rx.Getter` of an integer type, formatted without `fmt`
- `rx.View(g, fn)` derives a getter from another getter, for one field of a row, a formatter, or a method expression

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
func Header(name *rx.Signal[string], count *rx.Signal[int], item rx.Read[Task]) h.Node {
	return h.Header(
		h.H1(h.Text(name.Get)),
		h.Span(h.T("Items: "), h.TextInt(count.Get)),
		h.Span(h.Text(rx.View(item.Get, func(tk Task) string { return tk.Title }))),
	)
}
```

### Projections instead of closures

Components run once, so every live binding is a `func(t *rx.Track) T` closure. Most of them only show one field of a row. Writing `item.Peek()` where `item.Get(t)` is needed compiles and silently never updates, so prefer a projection, which cannot make that mistake.

Before:

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
h.Li(
	h.Span(h.Text(func(t *rx.Track) string { return item.Get(t).Author })),
	h.Span(h.Text(func(t *rx.Track) string {
		if item.Get(t).Fav {
			return "★"
		}
		return "☆"
	})),
	h.Button(h.BindBoolAttr("disabled", func(t *rx.Track) bool { return item.Get(t).Status == Finished })),
)
```

After:

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
fav := rx.View(item.Get, Book.IsFav)

h.Li(
	h.Span(h.Text(rx.View(item.Get, Book.Author))),
	h.Span(h.Text(rx.Choose(fav, "★", "☆"))),
	h.Button(h.BindBoolAttr("disabled", rx.Eq(rx.View(item.Get, Book.Status), Finished))),
)
```

The rule: write a closure only when you combine several sources or need real logic. One field, a choice between two values, a comparison, or a formatter is a projection.

| You want | Write |
|---|---|
| One field of a row | `rx.View(item.Get, Book.Author)` (method expression or small named function) |
| One field through a lens | `rx.View(item.Get, bookAuthor.Get)` (`rx.Lens.Get` is already a `func(T) F`) |
| A value equal to a constant | `rx.Eq(status.Get, Finished)` |
| One of two constants | `rx.Choose(cond, "★", "☆")` |
| A Stringer | `h.Text(rx.View(g, Status.String))` |
| Several numbers in a sentence | `h.Span(h.TextInt(a), h.T(" of "), h.TextInt(b), h.T(" books"))` instead of a format string |
| A float with precision | `h.Text(rx.View(g, func(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }))` |

`rx.View` allocates nothing per read and keeps no cache. Use `rx.Map(ctx, src, fn)` instead when `fn` is expensive or many bindings read the same result, because `Map` memoises. A projection re-runs whenever its source changes, as a closure does; the client text binding compares the new string with the last one before touching the DOM.

> **Go 1.27+ opt-in (`-tags fwexp`):** Under `fwexp && go1.27`, reactive types also provide generic projection methods (`Signal.Map`, `Signal.Derive`, `Memo.Map`, `Memo.Derive`, `Store.Select`, `KeyedList.MapSlice`). See [Experimental Go APIs](EXPERIMENTAL_GO_APIS.md).

## 6. Overlays (Dialogs, Menus, Selects)

Always use the headless WAI-ARIA controllers in `a11y` instead of hand-rolling focus traps, Escape handling, or ARIA attributes. Use `Panel(...)` and `PanelAttrs` for positioning classes and attributes.

```go
func OverlaysDemo(ctx context.Context) h.Node {
	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true})
	menu := a11y.NewMenu(ctx, a11y.MenuOptions{
		Items:      []a11y.MenuItem{{Label: "Edit"}, {Label: "Delete"}},
		PanelAttrs: []h.Item{tw.Class("absolute right-0 mt-2 rounded border bg-white shadow")},
	})
	cb := a11y.NewCombobox(ctx, a11y.ComboboxOptions{
		Options:    []a11y.ComboboxOption{{Value: "us", Label: "United States"}, {Value: "ca", Label: "Canada"}},
		PanelAttrs: []h.Item{tw.Class("absolute z-10 mt-1 w-full rounded border bg-white shadow")},
	})

	return h.Div(
		h.Button(h.Type("button"), dlg.Trigger(), h.T("Open Dialog")),
		dlg.Panel("Confirm action", func(context.Context) h.Node {
			return h.Button(h.Type("button"), h.Click(dlg.Close), h.T("Close"))
		}),
		h.Button(h.Type("button"), menu.Trigger(), h.T("Actions")),
		menu.Panel(nil),
		h.Input(cb.Input()),
		cb.Panel(nil),
		// Zero-boilerplate single-call shorthands:
		a11y.MenuButton(ctx, "More", a11y.MenuOptions{
			Items:      []a11y.MenuItem{{Label: "Duplicate"}, {Label: "Archive"}},
			PanelAttrs: []h.Item{tw.Class("absolute mt-1 rounded border bg-white shadow")},
		}),
		a11y.Select(ctx, a11y.ComboboxOptions{
			Options:    []a11y.ComboboxOption{{Value: "sm", Label: "Small"}, {Value: "lg", Label: "Large"}},
			PanelAttrs: []h.Item{tw.Class("absolute mt-1 rounded border bg-white shadow")},
		}),
	)
}
```

## 7. Undo / Redo

Use `rx.NewCommandHistory(ctx)` for scalable command-based undo/redo (defaults to **1,000 entries**; pass `rx.WithMaxHistory(0)` for unlimited history). Group multi-step edits into one undo entry with `Batch(label, fn)` and bind button disabled state to the method values `hist.CanUndo` and `hist.CanRedo`.

```go
func EditorToolbar(ctx context.Context, title *rx.Signal[string]) h.Node {
	hist := rx.NewCommandHistory(ctx) // default 1,000 entries; pass rx.WithMaxHistory(0) for unlimited
	rename := func(next string) {
		prev := title.Peek()
		hist.Batch("Rename", func() {
			hist.Execute(rx.Command{
				Label: "Rename",
				Do:    func() { title.Set(next) },
				Undo:  func() { title.Set(prev) },
			})
		})
	}

	return h.Div(
		h.Button(
			h.Type("button"),
			h.DisabledIf(rx.Not(hist.CanUndo)),
			h.Click(func() { _ = hist.Undo() }),
			h.T("Undo"),
		),
		h.Button(
			h.Type("button"),
			h.DisabledIf(rx.Not(hist.CanRedo)),
			h.Click(func() { _ = hist.Redo() }),
			h.T("Redo"),
		),
		h.Button(
			h.Type("button"),
			h.Click(func() { rename("Untitled 2") }),
			h.T("Rename"),
		),
	)
}
```

## 8. Offline Persistence & Multi-Tab Sync

Use `idbsync.NewSyncedList` (import `"github.com/monstercameron/GoWebFrameWerks/web/storage/idb/sync"` — package `idbsync`, no alias needed alongside stdlib `sync`) for one-call IndexedDB persistence + `BroadcastChannel` cross-tab sync with automatic `Owner` cleanup.

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
tasks, err := idbsync.NewSyncedList(ctx, idbsync.SyncedListOptions[int, Task]{
	DBName:    "myapp",
	StoreName: "tasks",
	Key:       func(tk Task) int { return tk.ID },
	Codec:     taskCodec,
})
```

If you already manage an `*idb.DB` or an existing `*rx.KeyedList`, attach `idb.NewKeyedCollection` in place with `ExistingList` and batch writes with `PutMany` / `Replace`:

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
col := idb.NewKeyedCollection(ctx, db, idb.KeyedCollectionOptions[int, Task]{
	Store:        "tasks",
	Key:          func(tk Task) int { return tk.ID },
	Codec:        taskCodec,
	ExistingList: existingList,
})
col.PutMany(batch)
```

## 9. Typed Layout & Styling

Use `css/tw` (`tw.Class`) for everyday utility styling and typed `css.GridColsTracks` for grid templates instead of hand-typed CSS track strings.

```go
var shellLayout = css.Style(
	css.DisplayGrid(),
	css.GridColsTracks(css.PxTrack(240), css.MinMax(css.PxTrack(0), css.Fr(1))),
	css.Gap(css.Rem(1)),
)

func AppShell(sidebar, content h.Node) h.Node {
	return h.Div(
		shellLayout,
		tw.Class("min-h-screen bg-slate-50 text-slate-900"),
		h.Aside(tw.Class("p-4 border-r border-slate-200"), sidebar),
		h.Main(tw.Class("p-6 min-w-0"), content),
	)
}
```

## 10. Exposing Hooks to JS / Tests

Expose read-only diagnostics or test helpers safely with `app.ExposeNamespace`, which creates/reuses `window[namespace]`, wraps Go callbacks with panic containment and automatic cleanup on `Owner` disposal, and always mirrors them to `window.__FW_EXPOSED__[namespace+"."+name]`. For a single flat entry on `window.__FW_EXPOSED__`, use `app.Expose`.

```go
release := app.ExposeNamespace(ctx, "myapp", "status", func() any {
	return map[string]any{"ready": true}
})
defer release()

// Or flat on window.__FW_EXPOSED__["health"]:
_ = app.Expose(ctx, "health", func(args []any) any { return "ok" })
```

---

## Where to Go Next

- Need SSR vs. client rules or `Owner` debugging? Read [00 — Core Concepts](00-concepts.md).
- Need scaling budgets, Web Workers, or binary splitting? Read [13 — Performance & Scaling Playbook](13-performance-and-scaling-playbook.md).
- Need the complete Core vs. Advanced API matrix? Read [API Design Policy](API_DESIGN_POLICY.md).
