# API naming scheme

Every exported name in GoWebFrameWerks follows the rules on this page, so a
name and its parameter order can be written from memory. The rules are enforced
by `internal/apinames` (`go test ./internal/apinames/`), which parses the
exported surface and fails on any symbol that breaks a rule. The exception list
in that test is empty.

v1.6.0 applied the scheme to the whole surface in two passes. The renames are <!-- fw:history -->
listed in [Renamed in v1.6.0](#renamed-in-v160), and `fw update` rewrites <!-- fw:history -->
most of them.

## Reading reactive state

Read-only reactive state is always a method that takes the track and returns
the value. No method returns a getter, a `rx.Read` or a memo for you to call.

| You want | Write | Rule |
|---|---|---|
| The value of a signal, memo, store, field, resource or history | `x.Get(t)` | `Get` takes the `*rx.Track` |
| The same value without subscribing | `x.Peek()` | `Peek` takes no track |
| A yes/no fact about a reactive object | `x.IsLoading(t)`, `x.HasMore(t)`, `x.CanUndo(t)` | starts with `Is`, `Has` or `Can`, takes the track first, returns `bool` |
| A named value of a reactive object | `x.Err(t)`, `rc.Path(t)`, `list.Len(t)`, `spring.Position(t)` | a noun, takes the track first |
| A value looked up by an argument | `rc.PathValue(t, "id")`, `form.FieldError(t, "email")`, `sel.IsSelected(t, key)` | track first, then the argument |
| The untracked twin of a named read | `rc.PeekPathValue("id")`, `list.PeekAt(i)` | `Peek` + the tracked name; or pass `rx.Untracked()` as the track |
| A plain yes/no fact that is not reactive | `pool.IsUsingWebWorkers()`, `catalog.IsLoaded(locale)` | `Is`/`Has`/`Can`, no track |

A tracked read is itself an `rx.Getter`: pass the method value to a binder.

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
h.If(query.IsLoading, spinner)                       // no closure
h.DisabledIf(rx.Not(history.CanUndo))
h.Text(rx.At(rc.PathValue, "id"))                    // one argument: bind it with rx.At
h.Text(rx.At(form.FieldError, "email"))
h.Text(rx.View(item.Get, Book.Title))                // one field: project it with rx.View
```

Write a `func(t *rx.Track)` closure only when the binding combines several
sources or holds real logic.

### Projecting struct fields

Go does not have field expressions, so a reusable projection needs a function.
For row types, define small value-receiver accessors for fields that are used
as reactive projections. Value receivers also work when the row value is copied
into a list or read through an interface:

```go
type Book struct {
    Title string
}

func (b Book) TitleText() string { return b.Title }

func bookTitle(book *rx.Signal[Book]) rx.Getter[string] {
    return rx.View(book.Get, Book.TitleText)
}
```

Use `rx.View(source.Get, func(v T) U { ... })` directly when the projection is
local or needs more than returning one field. A generator is unnecessary for
this convention: the accessor is an ordinary method expression, checked by the
compiler and usable anywhere a `func(T) U` is accepted.

### Rows in `h.For` with `fwexp`

`h.For` passes each row as `rx.Read[T]`. Generic `.View` methods available on
concrete reactive handles under the `fwexp` build tag cannot be called through
that interface. Pass the row's `Get` method to `rx.RowOf` to get a concrete
`*rx.Row[T]` with `Get`, `Peek`, and the `fwexp` generic `.View` method.
`RowOf` accepts an `rx.Getter[T]`; it does not accept an `rx.Read[T]` directly.
A nil getter or nil wrapper reads as the zero value:

<!-- docsnippets:skip fragment continues from the previous section (Book is declared there) -->

```go
func bookRow(ctx context.Context, read rx.Read[Book], _ rx.Read[int]) h.Node {
    row := rx.RowOf(read.Get)
    return h.Text(row.View(Book.TitleText))
}
```

`rx.RowOf` works in ordinary builds too; `.View` is available under
`fwexp && go1.27`. Without that build tag, use `rx.View(row.Get, fn)`.

### Writable state

State you can set is a `*rx.Signal`. A type that owns one exposes it through an
accessor that ends in `Signal`, next to the tracked read of the same name:

| Read | Write |
|---|---|
| `dialog.IsOpen(t)` | `dialog.OpenSignal().Set(true)`, or the commands `dialog.Show()`, `dialog.Close()`, `dialog.Toggle()` |
| `tabs.ActiveIndex(t)` | `tabs.ActiveIndexSignal().Set(2)` |
| `slider.Value(t)` | `slider.ValueSignal().Set(0.5)` |
| `combobox.Query(t)` | `combobox.QuerySignal()` (pass it to `h.BindValue`) |

No other method returns a reactive handle. Functions follow the same idea:
only a `New…` constructor returns an object you call `.Get` on. Every other
function that produces a reactive value returns an `rx.Getter`, which you pass
as it is: `h.If(observers.PrefersDark(ctx), …)`, `h.Text(i18n.Locale(ctx))`,
`h.If(rx.TransitionPending(ctx), spinner)`. Read it once with
`g(rx.Untracked())`.

Two method spellings make a getter on purpose and say so in the name:

- `Bind…` is the reactive twin of a static lookup: `i18n.T(ctx, key)` returns a
  string, `i18n.BindT(ctx, key)` returns a getter that follows the locale;
  `flags.BindBool`, `route.BindParams(ctx)` work the same way.
- A method that takes `ctx` derives a new memo or getter that lives as long as
  that context: `timeline.Range(ctx, from, to)`,
  `timeline.Keyframes(ctx, stops)`.

### Async values

Every type that resolves later answers the same questions:

| Question | Method |
|---|---|
| current value, zero until resolved | `Get(t) T` |
| current value and whether there is one | `Data(t) (T, bool)` |
| last error | `Err(t) error` |
| in flight / first load / resolved | `IsLoading(t)`, `IsPending(t)`, `IsReady(t)` |
| all three at once (`AsyncMemo`) | `Result(t) (val, ready, err)` |
| untracked | `Peek() T`, `PeekData() (T, bool)` |

### Keyed lists

`rx.KeyedList` reads by key with the plain names and by position with `At`:
`list.Get(t, key)`, `list.Peek(key)`, `list.At(t, i)`, `list.PeekAt(i)`,
`list.InsertAt(i, v)`, `list.SetAt(i, v)`, `list.RemoveKey(key)`,
`list.UpdateKey(key, fn)`.

## Parameter order

1. `ctx context.Context`
2. `t *rx.Track`
3. the subject the function works on (a list, a source getter, a registry)
4. plain values (keys, names, indexes, durations, config structs)
5. callbacks, with the render or handler function last
6. `opts ...Option`

A reactive source counts as a subject, not a callback, so it comes before
plain values: `rx.At(read, arg)`, `rx.AutoSave(ctx, source, delay, save)`.
Sources are accepted as `rx.Getter[T]`, never `rx.Read[T]`: pass `sig.Get`,
`memo.Get`, `item.Get` or any tracked read.

## Binders, lists and events in `h`

| Family | Shape |
|---|---|
| Two-way input binding | `h.BindValue(w)`, `h.BindChecked(w)`, `h.BindSelect(w)`, `h.BindIntValue(w)`, `h.BindFloatValue(w)` take any `rx.Writable[T]` (a `*rx.Signal[T]`, a store field, a form field) |
| The same from two functions | `h.BindValueFn(get, set)`, `h.BindCheckedFn(get, set)`, `h.BindIntValueFn(get, set)`, `h.BindFloatValueFn(get, set)` |
| With input modifiers | `h.BindValueWith(w, mods...)`, `h.BindValueFnWith(get, set, mods...)`, `h.BindNumber(w, mods...)` |
| One-way attribute or property | `h.BindAttr(name, getter)`, `h.BindBoolAttr(name, getter)` |
| List rendering, always `For…` | `h.For(list, render)` (item and index reads), `h.ForEach(list, render)` (item read), `h.ForSlice(items, key, eq, render)` (a keyed plain slice), `h.ForValues(items, render)` (plain values, no key) |
| Event handler without the event | `h.Click(func())`, `h.DblClick(func())`, `h.RightClick(func())`, `h.Submit(func())`: exactly one `func()` |
| Event handler with the event and options | `h.OnClick(func(h.Event), opts...)`, `h.OnDblClick(…)`, `h.On("name", …)` |

## Row accessors

A keyed list hands each row to your code as a plain value. Read a field of a
row through an accessor method on the list, not through a generated view and
not by reaching into the row:

- The method is named after the field and takes the track first, then the row:
  `rows.Title(t, row)`.
- The untracked twin is `Peek` plus the field name, and takes no track:
  `rows.PeekTitle(row)`.
- A row accessor returns the field value only. It never returns a getter, so
  the same call works in a binder through `rx.At`.

<!-- docsnippets:skip fragment: BookRows and Book are the application's own types -->

```go
// Title reads the title of row and subscribes t to it.
func (rows *BookRows) Title(t *rx.Track, row Book) string {
	return rows.titles.Get(t)[row.ID]
}
```

The convention needs no generator. Generating a view is not part of it.

## Vocabulary

| Word | Meaning | Examples |
|---|---|---|
| `New…` | allocates a standalone object and returns a pointer | `rx.NewMemo`, `a11y.NewDialog` |
| bare noun or verb in `rx` | derives from an existing source | `rx.View`, `rx.Map`, `rx.Field`, `rx.Previous` |
| `…Equal` | the same function with a custom equality function | `rx.NewEqual`, `rx.MapEqual` |
| `…Fn` | the same function built from a getter and a setter | `h.BindValueFn` |
| `…With` | the same function plus modifiers | `h.BindValueWith` |
| `With…` | an option value, or a context decorator | `router.WithGuard`, `rx.WithOwner` |
| `…Signal` | accessor for the writable `*rx.Signal` behind a tracked read | `dialog.OpenSignal()` |
| `Bind…` (in `h`) | binds an attribute or property and returns an `h.Item` | `h.BindAttr`, `h.BindValue` |
| `Bind…` (elsewhere) | returns a getter that follows a reactive input | `i18n.BindT`, `flags.BindBool` |
| `Text`, `TextInt`, `If`, `For…`, `Key` (in `h`) | renders a reactive child and returns an `h.Node` | `h.Text(getter)`; `h.T("static")` is the static counterpart |
| `View` / `Map` | `rx.View` is the uncached projection; `rx.Map` is memoised and needs a `ctx` | |
| `Show` / `Close` / `Toggle` | commands of every widget that opens | `dialog.Show()`, `tooltip.Toggle()`, `contextMenu.ShowAt(x, y)` |
| `Expand` / `Collapse` | commands of widgets whose state is "expanded" | `accordion.Expand(i)` |
| `Peek…` | the untracked twin of a tracked read | `rc.PeekQuery("q")` |

**Widget parts** (`a11y`) are named for the part alone and return one `h.Item`
to place on your element: `menu.Trigger()`, `tabs.Tab(i)`, `tabs.Panel(i)`,
`dialog.Title()`, `datePicker.Cell(d)`. No `Item` or `Attrs` suffix, and no
method returns `[]h.Item`.

**Event accessors** on `h.Event` use the DOM property name in PascalCase with
no `Target` prefix: `e.Value()`, `e.Checked()`, `e.Key()`.

**Plain key-value types** that hold no reactive state keep the standard
library spelling `Get(key)`: `router.Params`, `flags.MemorySource`,
`rx.Lens`.

## Rules checked by `internal/apinames`

| Rule | Statement |
|---|---|
| R1 | `context.Context` is the first parameter |
| R2 | `*rx.Track` is the first parameter (second after a context) |
| R3 | a name starting with `Is`, `Has` or `Can` does not return a reactive handle |
| R4 | a tracked read that returns `bool` starts with `Is`, `Has` or `Can` |
| R5 | reactive sources are accepted as `rx.Getter`, not `rx.Read` |
| R6 | no `Get` prefix (`Get` itself is the tracked read) |
| R7 | on a type with reactive state, `Get` takes the track first |
| R8 | callbacks come after plain values and before variadic options; a function that takes the track is a source, not a callback |
| R9 | a variadic option parameter is named `opts` |
| R10 | a method that returns one `h.Item` for a part has no `Item` or `Attrs` suffix, in any package |
| R11 | a `Bind…` function in `h` returns an `h.Item` |
| R12 | a method does not return a read-only handle (`rx.Getter`, `rx.Read`, `*rx.Memo`) unless it is named `Bind…` or takes a `ctx` |
| R13 | a method that returns a `*rx.Signal` is named `…Signal` |
| R14 | an event helper in `h` whose first parameter is `func()` takes nothing else |
| R15 | a function that is not a `New…` constructor never returns `rx.Read`, `*rx.Memo` or `*rx.Signal`; a derived value is an `rx.Getter` |

The test reads functions, methods and the methods of exported interfaces, so
an implementation spells the same names. It covers every public package: the core (`rx`, `h`, `css`, `router`,
`app`, `rpc`, `a11y`, `validate`, `anim`, `i18n`, `flags`, `virtual`,
`parallel`, `sanitize`, `head`, `testkit`) and the rest (`auth`, `column`,
`content`, `db`, `devtools`, `fwerr`, `fwlog`, `replay`, `rpc/grpcws`, `sim`
and all of `web/*`).

Three symbols marked `Deprecated:` are not checked and go away in v2:
`rx.NewRuntime`, `Runtime.Flush` and `app.OnBeforeUnload`. The `fwexp`
experimental tier is not checked either.

## What the rules cost and what they do not

Uniform names interact with the Go linker. A method called on a generic
interface inside a generic function is kept by name on every type in the
program, so one such call on `Peek` kept every `Peek` method and added 86 KB
to the documentation site. Binders therefore take `rx.Writable[T]` only in
non-generic functions, and helpers that probe a writable are not generic.
`scripts/ci size-report` guards the budget.

## Renamed in v1.6.0 <!-- fw:history -->

This release changed exported names and signatures. The old spellings were
removed, not deprecated. The first table is the first pass; the second table
is the second pass, which reshaped every remaining handle-returning method.

| Package | Before | After |
|---|---|---|
| `rx` | `sel.Is(t, k)`, `sel.Peek(k)` | `sel.IsSelected(t, k)`, `sel.PeekSelected(k)` |
| `rx` | `hist.CanUndo()(t)`, `hist.CanRedo()(t)`, `cmds.HasUndo(t)`, `cmds.HasRedo(t)` | `CanUndo(t)`, `CanRedo(t)` on both `History` and `CommandHistory` |
| `rx` | `hist.Get()` | `hist.Peek()`; `hist.Get(t)` is now the tracked read |
| `rx` | `Loading(t)`, `Pending(t)`, `PendingInitial(t)`, `Ready(t) bool` on `Action`, `AsyncMemo`, `AsyncTaskController`, `OptimisticValue`, `Resource`, `SuspenseBoundary` | `IsLoading(t)`, `IsPending(t)`, `IsPendingInitial(t)`, `IsReady(t)`; `Resource.Ready(t)` still returns `(T, bool)` |
| `rx` | `autoSave.Dirty()` | `autoSave.IsDirty(t)` |
| `rx` | `tc.IsPending()` (a `Read[bool]`), `rx.IsPending(ctx)` | `tc.IsPending(t)`, `rx.TransitionPending(ctx)` |
| `rx` | `list.Insert`, `list.RemoveByKey`, `list.UpdateByKey`, `res.Value(t)` | `list.InsertAt`, `list.RemoveKey`, `list.UpdateKey`, `res.Get(t)` |
| `rx` | `rx.MapGetter(g, fn)`, `rx.MapRead(src, fn)` | `rx.View(g, fn)`, `rx.View(src.Get, fn)` |
| `rx` | (new) | `rx.At(read, arg)`, `rx.View`, `rx.Eq`, `rx.Choose`, `Resource.IsReady(t)` |
| `h` | `h.BindText(g)`, `h.BindInt(g)` | `h.Text(g)`, `h.TextInt(g)` |
| `h` | `h.Show(cond, then)`, `h.ShowSignal(src, then)` | `h.If(cond, then)`, `h.If(src.Get, then)` |
| `h` | `h.TextOf(src)`, `h.IntOf(src)`, `h.KeySignal(src, render)` | `h.Text(src.Get)`, `h.TextInt(src.Get)`, `h.Key(src.Get, render)` |
| `h` | `h.TextMap(src, fn)`, `h.FieldText(src, fn)` | `h.Text(rx.View(src.Get, fn))` |
| `rpc` | `Loading(t)`, `Pending(t)`, `Ready(t)`, `Submitted(t)`, `Connected(t)` on the query, mutation, form and live-query handles | `IsLoading(t)`, `IsPending(t)`, `IsReady(t)`, `IsSubmitted(t)`, `IsConnected(t)` |
| `rpc` | `pq.HasMore()`, `pq.Loading()`, `pq.LoadingMore()`, `pq.Error()` (getters) | `pq.HasMore(t)`, `pq.IsLoading(t)`, `pq.IsLoadingMore(t)`, `pq.Err(t)` |
| `router` | `rc.Navigating(t)`, `router.IsActive(ctx, path, exact)`, `router.LastNavTiming(rc, t)` | `rc.IsNavigating(t)`, `router.Active(ctx, path, exact)`, `rc.NavTiming(t)` |
| `a11y` | `stepper.Completed(i, t)`, `tree.Expanded(id, t)`, `tree.Selected(id, t)` | `stepper.IsCompleted(t, i)`, `tree.IsExpanded(t, id)`, `tree.IsSelected(t, id)` |
| `a11y` | `menubar.AnyOpen(t)`; `Open()` getter on `ContextMenu` and `DatePicker` | `menubar.IsAnyOpen(t)`; `IsOpen(t)` (also added to `Combobox`, `Dialog`, `Drawer`, `Menu`, `Tooltip`) |
| `a11y` | `acc.IsOpen(i)` (getter), `acc.Open(i)`, `acc.Close(i)` | `acc.IsExpanded(t, i)`, `acc.Expand(i)`, `acc.Collapse(i)` |
| `a11y` | `tooltip.Hide()`, `datePicker.OpenPopup()` | `tooltip.Close()`, `datePicker.Show()` |
| `a11y` | `acc.PanelItem(i)`, `acc.TriggerItem(i)` | `acc.Panel(i)`, `acc.Trigger(i)` |
| `a11y` | `chips.ChipAttrs(i)`, `chips.InputAttrs(draft)`, `chips.RemoveBtnAttrs(i)` | `chips.Chip(i)`, `chips.Input(draft)`, `chips.RemoveButton(i)` |
| `a11y` | `cm.ItemAttrs(i)`, `cm.MenuItem()`, `cm.TriggerItem()` | `cm.Item(i)`, `cm.List()`, `cm.Trigger()` |
| `a11y` | `dp.CellItem(d)`, `dp.DialogItem()`, `dp.GridItem()`, `dp.TriggerItem()` | `dp.Cell(d)`, `dp.Dialog()`, `dp.Grid()`, `dp.Trigger()` |
| `a11y` | `sortable.ListItem()`, `sortable.RowItem(i)`, `stepper.StepItem(i)`, `toasts.RegionItem()`, `toasts.ToastItemAttrs(item)` | `sortable.List()`, `sortable.Row(i)`, `stepper.Step(i)`, `toasts.Region()`, `toasts.Toast(item)` |
| `anim` | `spring.Settled(t)`, `drag.Dragging()`, `drag.Settled()` | `spring.IsSettled(t)`, `drag.IsDragging(t)`, `drag.IsSettled(t)` |
| `validate` | `form.Valid(t)`, `form.Validating(field)`, `form.AnyValidating()` (also on `AsyncValidator`), `fieldArray.Valid()` | `IsValid(t)`, `IsValidating(t, field)`, `IsAnyValidating(t)`, `fieldArray.IsValid(t)` |
| `validate` | `typed.Dirty()`, `typed.Submitting()`, `typed.Valid()` (each a `Read[bool]`) | `typed.IsDirty(t)`, `typed.IsSubmitting(t)`, `typed.IsValid(t)` |
| `i18n`, `parallel`, `virtual` | `catalog.Loading()`, `pool.FallbackSignal()`, `grid.SortDesc()` | `catalog.IsLoading(t)`, `pool.IsFallback(t)`, `grid.IsSortDesc(t)` |

### Second pass

| Package | Before | After |
|---|---|---|
| `rx` | `hist.Current()` (a getter) | `hist.Get(t)` |
| `rx` | `autoSave.Err()`, `autoSave.SavedAt()`, `autoSave.Status()` (signals) | `autoSave.Err(t)`, `autoSave.SavedAt(t)`, `autoSave.Status(t)` |
| `rx` | `res.Ready(t)` returning `(T, bool)`, `res.Peek()` returning `(T, bool)` | `res.Data(t)`, `res.PeekData()`; `res.Peek()` now returns `T` |
| `rx` | `asyncMemo.Get(t)` returning `(val, ready, err)`, `asyncMemo.Value(t)` | `asyncMemo.Result(t)`, `asyncMemo.Get(t)` |
| `rx` | `task.Value(t)`, `action.Value(t)` | `task.Get(t)`, `action.Data(t)` |
| `rx` | `list.GetKey(t, k)`, `list.PeekKey(k)`, `list.Set(i, v)` | `list.Get(t, k)`, `list.Peek(k)`, `list.SetAt(i, v)` |
| `rx` | `bag.GetRaw(key)` | `bag.Raw(key)` |
| `rx` | `rx.AutoSave(ctx, source, save, delay, opts...)` | `rx.AutoSave(ctx, source, delay, save, opts...)` |
| `rx` | `rx.Optimistic(ctx, base, apply)` with `base` an `rx.Read[T]` | `base` is an `rx.Getter[T]`: pass `sig.Get` (same for `rx.OptimisticEqual`) |
| `rx` | (new) | `Resource.Peek()`; `IsNil()` on `Store`, `FieldSignal`, `KeyedFieldSignal` |
| `h` | `h.BindValue(sig)`, `h.BindValueTo(w)` | `h.BindValue(w)` for any `rx.Writable[string]`, a signal included |
| `h` | `h.BindCheckedTo`, `h.BindSelectTo`, `h.BindIntValueTo`, `h.BindFloatValueTo` | `h.BindChecked`, `h.BindSelect`, `h.BindIntValue`, `h.BindFloatValue` |
| `h` | `h.BindValueToWith(get, set, mods...)` | `h.BindValueFnWith(get, set, mods...)` |
| `h` | `h.BindValueWith(sig, mods...)`, `h.BindNumber(sig, mods...)` | the same names, taking any `rx.Writable` |
| `h` | `h.Each(items, render)` | `h.ForValues(items, render)` |
| `h` | `h.DblClick(fn, opts...)`, `h.RightClick(fn, opts...)` | `h.DblClick(fn)`, `h.RightClick(fn)`; options go on `h.OnDblClick`, `h.OnRightClick` |
| `h` | `BoundField` with `Value()`, `Error()`, `Touched()` handles | `BoundField` is an `rx.Writable[string]` with `Error(t)`, `IsTouched(t)`, `MarkTouched()`, `ErrorID()` |
| `router` | `rc.PathValue(k)`, `rc.Query(k)` (untracked) | `rc.PeekPathValue(k)`, `rc.PeekQuery(k)` |
| `router` | `rc.PathValueSignal(k)`, `rc.QuerySignal(k)`, `rc.QueryAllSignal(k)` | `rc.PathValue(t, k)`, `rc.Query(t, k)`, `rc.QueryAll(t, k)` |
| `router` | `route.ParamsSignal(ctx)`, `route.ParamsResultSignal(ctx)` | `route.BindParams(ctx)`, `route.BindParamsResult(ctx)` |
| `rpc` | `pq.Pages()` (a getter) | `pq.Pages(t)` |
| `rpc` | `rpc.NewOptimisticAction(fn, cfg)` | `rpc.NewOptimisticAction(cfg, fn)` |
| `rpc` | `rpc.NewPagedQueryFunc(fetch, initialParam, nextParam)` | `rpc.NewPagedQueryFunc(initialParam, fetch, nextParam)` |
| `rpc` | `rpc.NewRecordWireCodecWithLimit(encode, decode, maxBytes)` | `rpc.NewRecordWireCodecWithLimit(maxBytes, encode, decode)` |
| `app` | `app.NewProxyMiddleware(fn, next)` | `app.NewProxyMiddleware(next, fn)` |
| `virtual` | `virtual.NewDataGrid(ctx, rows, keyFn, cols, opts...)` | `virtual.NewDataGrid(ctx, rows, cols, keyFn, opts...)` |
| `virtual` | `grid.ColumnWidth(col)`, `grid.Selected()`, `grid.SortColumn()`, `grid.TotalWidth()`, `grid.VisibleRows()`, `Grid.Window()`, `TableSort.State()` (handles) | the same names taking the track: `grid.Selected(t)`, `grid.ColumnWidth(t, col)` |
| `validate` | `field.Value()`, `field.Error()`, `field.Touched()` on `TypedField` and `StringFieldAdapter` | the field is the `rx.Writable[string]` itself (`h.BindValue(field)`); `field.Error(t)`, `field.IsTouched(t)` |
| `validate` | `form.FieldValue(name)`, `form.FieldError(name)`, `form.FieldTouched(name)` (handles) | `form.FieldValue(t, name)`, `form.FieldError(t, name)`, `form.IsFieldTouched(t, name)` |
| `validate` | `typed.SubmitError()`, `asyncValidator.FieldError(field)`, `fieldArray.Errors()`, `fieldArray.ItemError(i)`, `fieldArray.Items()`, `fieldArray.Len()` (handles) | the same names taking the track first |
| `virtual`, `rpc` | `grid.HeaderCellAttrs(col)`, `grid.StickyHeaderAttrs()`, `tableSort.HeaderAttrs(col)`, `formHandle.Attrs()` | `grid.HeaderCell(col)`, `grid.StickyHeader()`, `tableSort.Header(col)`, `formHandle.Form()` |
| `anim` | `drag.Position()`, `drag.Velocity()`, `timeline.Progress()` (getters) | `drag.Position(t)`, `drag.Velocity(t)`, `timeline.Progress(t)` |
| `i18n` | `lazy.Error()`, `lazy.Locale()` (handles), `lazy.Loaded(locale)`, `lazy.RouteLoaded(prefix, locale)` | `lazy.Err(t)`, `lazy.Locale(t)`, `lazy.IsLoaded(locale)`, `lazy.IsRouteLoaded(prefix, locale)` |
| `parallel` | `pool.FallbackActive()`, `pool.UsingWebWorkers()` | `pool.IsFallbackActive()`, `pool.IsUsingWebWorkers()` |
| `a11y` | read-only handles: `accordion.FocusedIndex()`, `contextMenu.ActiveIndex()`, `contextMenu.Position()`, `datePicker.Focused()`, `datePicker.MonthGrid()`, `datePicker.Selected()`, `datePicker.ViewMonth()`, `overlay.Placement()`, `overlay.X()`, `overlay.Y()`, `sortable.FocusedIndex()`, `sortable.GrabbedIndex()`, `toasts.Items()`, `combobox.Filtered()` | the same names taking the track: `datePicker.Selected(t)` |
| `a11y` | writable handles `Open()` on `Combobox`, `Dialog`, `Drawer`, `Menu`, `Tooltip` | `OpenSignal()` next to `IsOpen(t)` |
| `a11y` | `combobox.ActiveIndex()`, `combobox.Query()`, `combobox.Selected()`, `listbox.FocusedIndex()`, `listbox.Selected()`, `menu.ActiveIndex()`, `toolbar.FocusedIndex()`, `slider.Value()`, `progress.Value()`, `chips.Chips()` | `…Signal()` next to the tracked read: `combobox.QuerySignal()` and `combobox.Query(t)` |
| `a11y` | `tabs.Active()`, `tabs.Focused()`, `stepper.Active()`, `menubar.ActiveMenu()`, `tree.Focused()`, `progress.Indeterminate()` | `tabs.ActiveIndexSignal()` / `tabs.ActiveIndex(t)`, `tabs.FocusedIndexSignal()` / `tabs.FocusedIndex(t)`, `stepper.ActiveIndexSignal()` / `stepper.ActiveIndex(t)`, `menubar.ActiveIndexSignal()` / `menubar.ActiveIndex(t)`, `tree.FocusedIDSignal()` / `tree.FocusedID(t)`, `progress.IndeterminateSignal()` / `progress.IsIndeterminate(t)` |
| `a11y` | `contextMenu.OpenAt(x, y)` | `contextMenu.ShowAt(x, y)` |
| `a11y` | the 21 methods returning `[]h.Item`: `dialog.TriggerAttrs()`, `dialog.DialogAttrs()`, `dialog.TitleAttrs()`, `dialog.DescAttrs()`, `dialog.BackdropAttrs()`, `menu.TriggerAttrs()`, `menu.MenuAttrs()`, `menu.ItemAttrs(i)`, `menubar.BarAttrs()`, `tabs.ListAttrs()`, `tabs.TabAttrs(i)`, `tabs.PanelAttrs(i)`, `toolbar.ToolbarAttrs()`, `toolbar.ItemAttrs(i)`, `tooltip.TriggerAttrs()`, `tooltip.TooltipAttrs()`, `combobox.InputAttrs()`, `combobox.ListboxAttrs()`, `combobox.OptionAttrs(i)`, `listbox.ListboxAttrs()`, `listbox.OptionAttrs(i)` | the single-item part: `dialog.Trigger()`, `tabs.Tab(i)`, `combobox.Option(i)`; write `h.Button(dialog.Trigger(), …)` instead of spreading a slice |
| `a11y` | (new) | `tooltip.Toggle()`, `combobox.Show()`, `combobox.Close()`, `combobox.Toggle()` |

### Third pass: the remaining packages and function results

| Package | Before | After |
|---|---|---|
| `rx` | `rx.Const(v)`, `rx.Deferred(ctx, src)`, `rx.DeferredEqual(…)`, `rx.TransitionPending(ctx)` returning `rx.Read[T]` | the same names returning `rx.Getter[T]`: drop `.Get`, write `g(rx.Untracked())` for `.Peek()` |
| `anim`, `h`, `i18n`, `app` | `anim.MotionPreference(ctx)`, `h.ActivityVisible(ctx)`, `i18n.Locale(ctx)` returning `rx.Read`; `app.WatchMemoryPressure(ctx, opts)` returning `*rx.Signal` | the same names returning `rx.Getter` |
| `web/observers` | `MediaQuery`, `MatchMedia`, `PrefersDark`, `PrefersHighContrast`, `ReducedMotion`, `PageVisibility`, `WindowFocused`, `ViewportSize`, `ElementSize`, `ObserveResize`, `ObserveIntersection` returning `rx.Read` | the same names returning `rx.Getter` |
| `web/observers` | `breakpoints.AtLeast(name)`, `breakpoints.Below(name)` (handles) | `breakpoints.IsAtLeast(t, name)`, `breakpoints.IsBelow(t, name)` |
| `web/device`, `web/pwa` | `device.ObserveMotion(ctx)`, `device.ObserveOrientation(ctx)` returning `*rx.Signal`; `pwa.Online(ctx)` returning `rx.Read` | the same names returning `rx.Getter` |
| `web/device`, `web/media`, `web/push`, `web/storage` | `device.GetCurrentPosition(ctx)`, `device.GetNetworkInfo(ctx)`, `media.GetUserMedia(ctx, c)`, `push.GetSubscription(ctx)`, `storage.GetCookie(ctx, name)` | `device.CurrentPosition(ctx)`, `device.Network(ctx)`, `media.UserMedia(ctx, c)`, `push.Subscription(ctx)`, `storage.Cookie(ctx, name)` |
| `web/pwa` | `prompt.CanInstall()`, `registration.UpdateAvailable()` (handles), `queue.Paused(t)` | `prompt.CanInstall(t)`, `registration.IsUpdateAvailable(t)`, `queue.IsPaused(t)` |
| `web/realtime` | `election.IsLeader()`, `election.LeaderID()`, `presence.Peers()` (signals) | `election.IsLeader(t)`, `election.LeaderID(t)`, `presence.Peers(t)` |
| `web/storage/idb` | `idb.GetAll`, `idb.GetAllKeys`, `idb.GetRange`, `idb.TxGetRange`, `idb.TxGetByIndex` | `idb.All`, `idb.AllKeys`, `idb.Range`, `idb.TxRange`, `idb.TxByIndex` (`idb.Get` and `idb.TxGet` keep their names) |
| `web/storage/idb` | `coll.Err()`, `coll.Loading()` (signals), `db.VersionOutdated()` (handle) | `coll.Err(t)`, `coll.IsLoading(t)`, `db.IsVersionOutdated(t)` |
| `web/storage/idb` | `idb.NewVersionedCodec(currentVersion, encode, decoders, legacyDecoder)` | `idb.NewVersionedCodec(currentVersion, decoders, encode, legacyDecoder)` |
| `web/storage/idb/sync` | `Err()`, `Status()`, `PendingCount()`, `IsLeader()`, `Presence()`, `Ready()` (signals) on `Collection`, `Engine`, `SyncedList` | `Err(t)`, `Status(t)`, `PendingCount(t)`, `IsLeader(t)`, `Presence(t)`, `IsReady(t)` |
| `auth` | `session.Get()`, `session.Track(t)`, `session.Authenticated()` (getter), `auth.GetPasskey(ctx, opts)` | `session.Peek()`, `session.Get(t)`, `session.IsAuthenticated(t)`, `auth.RequestPasskey(ctx, opts)` |
| `column` | `dict.GetString(row)`, `dict.SetString(row, s)`, `dict.GetID(row)` | `dict.Get(row)`, `dict.Set(row, s)`, `dict.ID(row)` |
| `web/media` (interface) | `Provider.GetUserMedia(ctx, constraints)` | `Provider.UserMedia(ctx, constraints)` |
| `web/storage/idb/sync` (interface) | `LeaderElection.IsLeader() *rx.Signal[bool]` | `LeaderElection.IsLeader(t) bool`, which `*realtime.LeaderElection` satisfies |
| `i18n` | reaching the writable locale through a type assertion on `i18n.Locale(ctx)` | `i18n.WithLocaleSignal(ctx, sig)` binds a signal you keep (new) |
