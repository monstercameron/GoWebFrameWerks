# Building an Average Web App: One Blessed API Per Job

GoWebFrameWerks ships a large platform surface, but most everyday applications only need **one canonical API per job**. Start with the blessed defaults below so humans and LLM agents pick the right primitive on the first try.

- See [Core Concepts](00-concepts.md) for the mental model (`Get(t)` vs. `Peek()`, components run once, `Owner` cleanup).
- See [API Design Policy](API_DESIGN_POLICY.md) for the full Core vs. Advanced matrix and SemVer stability tiers.
- See [Component Patterns](15-component-patterns.md), [Cookbook](16-cookbook.md), and [llms.txt](../llms.txt) for deeper recipes.

## Quick-Lookup Table

| Job | One Blessed API | Step Up Only When... |
| --- | --- | --- |
| **1. App State & DI** | `app.WithProvideFactory(key, func(ctx) *AppState)` + `rx.MustUse(ctx, key)` | You need per-route overrides (`rx.Provide`) or optional lookups (`rx.Use`) |
| **2. Typed Forms & Validation** | `validate.NewTypedForm` + `validate.RegisterField` + `h.BindField` + `h.FieldError` + `form.Submit` | You need cross-field async debounced validators (`validate.NewAsyncValidator`) |
| **3. Fetching & Mutations** | `rpc.ProvideQueryCache` + `rpc.UseQuery` + `rpc.UseMutation` (`WithInvalidates`, `WithOptimistic`) | You need cursor pagination (`rpc.UsePagedQuery`), uploads (`rpc.RegisterUpload`), or streams |
| **4. Conditions & Lists** | `h.If`, `h.ForEach` (keyed) / `h.Each` (plain slice), `rx.NewDerivedListWithState` | 1,000+ rows: `virtual.List` (`Height: css.Px(...)`); 100k–1M tabular rows: `column.NewTable` |
| **5. Reactive Text & Projections** | `h.Text(fn)`, `h.TextOf(sig)`, `h.FieldText(item, get)` | Go 1.27+ generic methods under `-tags fwexp` ([Experimental APIs](EXPERIMENTAL_GO_APIS.md)) |
| **6. Overlays (Dialogs, Menus, Selects)** | `a11y.NewDialog` + `dlg.Panel(...)`, `a11y.NewMenu` + `menu.Panel(...)` / `a11y.MenuButton`, `a11y.NewCombobox` + `cb.Panel(...)` / `a11y.Select` | Custom focus traps or nested context menus (`a11y.FocusTrap`, `a11y.NewContextMenu`) |
| **7. Undo / Redo** | `rx.NewCommandHistory(ctx)` (default 1,000 entries, `WithMaxHistory(0)` for unlimited, `Batch(label, fn)`, `CanUndo()`/`CanRedo()`) | Small whole-value snapshots (`rx.NewHistory`) |
| **8. Offline Persistence & Multi-Tab Sync** | `idbsync.NewSyncedList` | Custom transactions or existing stores (`idb.NewKeyedCollection` with `ExistingList` + `PutMany`/`Replace`) |
| **9. Typed Layout & Styling** | `css/tw` (`tw.Class`) + typed `css.GridColsTracks(css.PxTrack(240), css.MinMax(css.PxTrack(0), css.Fr(1)))` | Custom `@layer` themes, keyframes, or dynamic CSS custom properties (`css.BindPx`/`BindProp`) |
| **10. Exposing Hooks to JS / Tests** | `app.ExposeNamespace("myapp", "status", fn)` | Flat global hook (`app.Expose` on `window.__FW_EXPOSED__`) |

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

func ProfileForm(ctx context.Context, onSave func(ProfileInput)) h.Node {
	form := validate.NewTypedForm(ctx, ProfileInput{})
	nameField := validate.RegisterField(form, "name", func(p *ProfileInput) *string { return &p.Name }, validate.Required("Name is required"))
	emailField := validate.RegisterField(form, "email", func(p *ProfileInput) *string { return &p.Email }, validate.Email("Enter a valid email"))

	return h.Form(
		h.Submit(func() {
			form.Submit(onSave)
		}),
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

```go
var (
	TasksQuery = rpc.Query[struct{}, []Task](api, "tasks.list")
	AddTask    = rpc.Action[TaskInput, Task](api, "tasks.add")
)

func TasksPanel(ctx context.Context) h.Node {
	ctx = rpc.ProvideQueryCache(ctx)
	tasks := rpc.UseQuery(ctx, TasksQuery, struct{}{})
	add := rpc.UseMutation(
		ctx,
		AddTask,
		rpc.WithInvalidates(TasksQuery),
		rpc.WithOptimistic(func(in TaskInput) func() {
			// Apply optimistic update and return rollback closure on failure.
			return func() {}
		}),
	)

	return h.Div(
		h.Button(
			h.Type("button"),
			h.Click(func() { add.Mutate(TaskInput{Title: "Write docs"}) }),
			h.T("Add Task"),
		),
		h.Text(func(t *rx.Track) string {
			if tasks.Loading(t) {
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
- **Plain slices / derived slices:** `h.Each`
- **Filtered or sorted views:** `rx.NewDerivedListWithState` (incremental, avoids full `WatchSync` rebuilds)
- **1,000+ rows:** `virtual.List` with `Height: css.Px(...)` (pixel `Height` also initializes the initial viewport range when `ViewportHeight` is `0`)
- **100k–1M compact tabular datasets:** `column.NewTable` (`*column.Table` Struct-of-Arrays flat pointer-free slices for zero per-row GC scanning)

```go
// Conditions, keyed lists, derived views, and plain slices.
func TaskListView(ctx context.Context, all *rx.KeyedList[int, Task], query *rx.Signal[string], tags []string) h.Node {
	visible := rx.NewDerivedListWithState(ctx, all, query, func(item Task, q string) bool {
		return q == "" || strings.Contains(item.Title, q)
	})
	return h.Div(
		h.If(func(t *rx.Track) bool { return visible.Len(t) == 0 }, func(_ context.Context) h.Node {
			return h.P(h.T("No matching tasks."))
		}),
		h.Ul(
			h.ForEach(visible, func(_ context.Context, item rx.Read[Task], _ rx.Read[int]) h.Node {
				return h.Li(h.FieldText(item, func(tk Task) string { return tk.Title }))
			}),
		),
		h.Div(
			h.Each(tags, func(_ context.Context, tag string) h.Node {
				return h.Span(h.T(tag))
			}),
		),
	)
}
```

For **1,000+ rows**, drop the list into `virtual.List` with a pixel `Height`:

```go
func VirtualTasks(ctx context.Context, rows *rx.KeyedList[int, Task]) h.Node {
	return virtual.List(ctx, rows, virtual.Options{
		ItemHeight: 40,
		Height:     css.Px(480),
	}, func(_ context.Context, item rx.Read[Task], _ rx.Read[int]) h.Node {
		return h.Div(h.FieldText(item, func(tk Task) string { return tk.Title }))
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

- `h.Text(fn)` for a reactive `func(*rx.Track) string` closure
- `h.TextOf(sig)` for any `rx.Read[string]` signal or memo
- `h.FieldText(item, get)` for projecting a single string field from a reactive struct item

```go
func Header(name *rx.Signal[string], count *rx.Signal[int], item rx.Read[Task]) h.Node {
	return h.Header(
		h.H1(h.TextOf(name)),
		h.Span(h.Text(func(t *rx.Track) string { return "Items: " + strconv.Itoa(count.Get(t)) })),
		h.Span(h.FieldText(item, func(tk Task) string { return tk.Title })),
	)
}
```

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
		dlg.Panel(
			h.H2(dlg.Title(), h.T("Confirm action")),
			h.Button(h.Type("button"), h.Click(dlg.Close), h.T("Close")),
		),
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

Use `rx.NewCommandHistory(ctx)` for scalable command-based undo/redo (defaults to **1,000 entries**; pass `rx.WithMaxHistory(0)` for unlimited history). Group multi-step edits into one undo entry with `Batch(label, fn)` and bind button disabled state to `CanUndo()` / `CanRedo()`.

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
			h.DisabledIf(rx.Not(hist.CanUndo())),
			h.Click(func() { _ = hist.Undo() }),
			h.T("Undo"),
		),
		h.Button(
			h.Type("button"),
			h.DisabledIf(rx.Not(hist.CanRedo())),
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

```go
tasks, err := idbsync.NewSyncedList(ctx, idbsync.SyncedListOptions[int, Task]{
	DBName:    "myapp",
	StoreName: "tasks",
	Key:       func(tk Task) int { return tk.ID },
	Codec:     taskCodec,
})
```

If you already manage an `*idb.DB` or an existing `*rx.KeyedList`, attach `idb.NewKeyedCollection` in place with `ExistingList` and batch writes with `PutMany` / `Replace`:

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
_ = app.Expose(ctx, "health", func() any { return "ok" })
```

---

## Where to Go Next

- Need SSR vs. client rules or `Owner` debugging? Read [00 — Core Concepts](00-concepts.md).
- Need scaling budgets, Web Workers, or binary splitting? Read [13 — Performance & Scaling Playbook](13-performance-and-scaling-playbook.md).
- Need the complete Core vs. Advanced API matrix? Read [API Design Policy](API_DESIGN_POLICY.md).
