# API Design Policy

This document defines the normative API design rules for GoWebFrameWerks across `v1.x` minor releases and the planned `v2.0.0` (`/v2`) convergence pass. It complements [COMPATIBILITY.md](../COMPATIBILITY.md) (SemVer 2.0.0 guarantees, Tier-1 vs. Tier-2 stability tiers, and the Go 1.25 minimum toolchain decision) and [AGENTS.md](../AGENTS.md).

---

## 1. Unified Option Style Guide (`API-5`)

Every constructor and configuration entry point in new `v1.x` and `v2` APIs MUST follow one of exactly **two** configuration styles:

| Pattern | When to Use | Canonical Examples |
| --- | --- | --- |
| **Functional Options (`With*`)** | Extensible, multi-option constructors with open-ended optional behaviors where callers usually pass `0–3` options and future minor releases may add new options without breaking callers. | `app.New(mux, opts...)`, `a.Handler(opts...)`, `app.NewServer(addr, h, opts...)`, `router.New(opts...)`, `rx.NewResource(ctx, fn, opts...)`, `rx.NewAction(ctx, fn, opts...)`, `rpc.Query(reg, name, opts...)`, `parallel.NewPool(reg, opts...)`, `testkit.New(t, opts...)`, `a11y.NewToastManager(ctx, opts...)`, `realtime.OpenTypedChannel(ctx, name, codec, opts...)` |
| **Plain Config Struct (`*Config` / `*Options`)** | Required or tightly grouped parameters for headless widgets, storage/IndexedDB schemas, JS interop bridges, route split boundaries, or animation physics where named fields and zero-value defaults are clearer than many option functions. | `a11y.DialogOptions`, `a11y.TabsOptions`, `a11y.MenuOptions`, `a11y.ComboboxOptions`, `a11y.TooltipOptions`, `a11y.FocusTrapOpts`, `interop.WidgetConfig[P]`, `router.LazyBinaryConfig`, `idb.OpenOpts`, `idb.CollectionOptions[T]`, `anim.SpringConfig`, `anim.FLIPOpts` |

### Hard Rules for New APIs

1. **Never use variadic config structs (`opts ...FooOptions`) in new APIs.** Passing `opts ...FooOptions` so callers can omit the struct creates ambiguous multi-arg call sites (`NewX(ctx, a, b)` where only `opts[0]` is read). Either take a single value struct `opts FooOptions` (zero value = defaults) or use typed functional options `opts ...Option`.
2. **Functional option types are sealed interfaces or unexported-config funcs.** Exported `Option` types (e.g., `app.Option`, `router.MuxOption`, `rx.ResourceOption[T]`, `rpc.QueryOption`) allow additive option expansion in `v1.x` with zero risk of struct field breakage.
3. **Zero values of `*Config` / `*Options` structs MUST be safe and sensible** whenever fields are optional; required fields are documented and validated deterministically.

### `v2.0.0` Convergence Plan

Existing `v1.x` exceptions retained strictly for SemVer 2.0.0 backwards compatibility—such as variadic struct/enum shims (`realtime.NewLeaderElection(..., opts ...LeaderOptions)`, `app.WithCrossOriginIsolation(mode ...COEPMode)`) and mixed `*Opts` vs. `*Options` suffixes (`a11y.FocusTrapOpts`, `idb.OpenOpts`, `anim.FLIPOpts`)—will remain functional throughout `v1.x` and converge to the two-pattern rule (`With*` functional options vs. single `*Config`/`*Options` struct) in `v2.0.0`.

---

## 2. Panic-vs-Error Policy (`API-6`)

GoWebFrameWerks enforces a strict boundary between **programmer setup/wiring bugs** and **runtime data/environment failures** across every package:

| Failure Category | Required Behavior | Examples & Canonical Codes |
| --- | --- | --- |
| **Setup / Wiring Misuse** *(static programmer error)* | **Deterministic panic** (or startup-fatal coded diagnostic) carrying a canonical `FW-*` code from `internal/errcode`. | Conflicting route patterns (`FW-ROUTER-CONFLICT`), Hash mode with SSR (`FW-ROUTER-HASH-WITH-SSR`), duplicate or invalid RPC procedure names (`FW-RPC-DUP-NAME`, `FW-RPC-INVALID-NAME`), unregistered server RPC handler at `a.Handler()` startup (`FW-RPC-UNREGISTERED`), duplicate `parallel` task name (`FW-PARALLEL-DUP-TASK`), missing required `*rx.Owner` (`FW-RX-NO-OWNER`), `nil` or escaped `*rx.Track` (`FW-RX-STALE-TRACK`), calling `Signal.Set` inside `rx.Memo` (`FW-RX-MEMO-WRITE`), reactive cycle limit (`FW-RX-CYCLE`), missing dependency in `rx.MustUse`, blocked dangerous attributes/elements in strict mode (`FW-SEC-UNSAFE-ATTR`). |
| **Runtime / User / Network / Storage Data Errors** *(recoverable condition)* | **Always returned as `error`** (or stored in reactive `.Err(t)` / routed to the owning `rx.Owner` error boundary & `h.ErrorBoundary`). Never panic on untrusted input, failed I/O, or browser restrictions. | RPC transport, timeout, CSRF, payload limit, and validation errors (`*rpc.StatusError`, `FW-RPC-TIMEOUT`, `FW-RPC-TOO-LARGE`, `FW-RPC-CSRF`, `FW-RPC-BAD-REQUEST`, `FW-RPC-INTERNAL`), IndexedDB / `localStorage` quota or private-mode restrictions (`storage.StoredSignal.Err(t)`, `idb.OpenWithFallback`), `parallel` worker crashes or missing COI (`parallel.ErrWorkerDied`, `FW-PARALLEL-COI-REQUIRED`), `rx.Resource.Err(t)`, `rx.Action.Err(t)`, and user panics caught during render/flush/events/`app.Go` (recovered into `*app.PanicError` with `FW-CONC-PANIC` and routed to `h.ErrorBoundary` / `app.WithOnError`). |
| **Static Misuse Caught Pre-Runtime** | **Reported by `fw vet`** at lint/CI time with zero runtime overhead. | Invalid `tw.Class` utility tokens, duplicate keys in keyed collections, package-global mutable signals in shared/SSR packages (`FW-VET-GLOBAL-SIGNAL`), `rx.Effect` writing SSR-visible state (`FW-VET-EFFECT-SSR`), unserialized `parallel` closures, `init()` DOM access, missing `h.Tbody` inside `h.Table`. |

### Build-Tag Parity Invariant

> **`-tags fwdev` adds diagnostic detail and telemetry—it MUST NEVER alter control flow compared to default or `-tags production` builds.**

Specifically:

- **`-tags fwdev`** enables Chrome DevTools tracks (`devtools`), `SignalRegistry` hot-swap hooks, the reactive causal ring buffer, and `Owner` breadcrumb strings via `internal/devhook`. It MUST NOT introduce different return paths, fallback logic, or new panics that alter application execution flow.
- **Default vs. `-tags production`**: Where `v1.x` trims expensive runtime validation checks under `-tags production` (such as `FW-RX-DUP-KEY` deduping last-wins in production or stripping verbose remediation strings), every such difference is explicitly documented in [spec.md](../spec.md) and backed by static `fw vet` checks so bugs are caught in development and CI rather than diverging silently in production.
- Every new error or panic added to framework packages MUST register a canonical `FW-*` code in `internal/errcode/errcode.go` (enforced by CI AST ratchets `TestNoNewUncodedPanics` and `TestNoNewUncodedErrors`).

---

## 3. `Resource` vs. `Action` value reads (`API-4`)

In `v1.x`, `rx.Resource[T]` and `rx.Action[In, Out]` had a historical signature difference on `Value(t)`. `v1.6.0` removed the `Resource.Value` alias, so the two types now differ only in `Action.Data(t)`, which keeps its `(Out, bool)` shape: <!-- fw:history -->

| Type | Canonical `v1.x` Read | Presence-Checked `v1.x` Read | Notes |
| --- | --- | --- | --- |
| `*rx.Resource[T]` | `res.Get(t *rx.Track) T` | `res.Data(t *rx.Track) (T, bool)` | `res.Get` satisfies `rx.Getter[T]` directly (pass to `h.Text`, `rx.NewMemo`, etc.). The `v1.0` alias `res.Value(t)` was removed in `v1.6.0`; use `res.Get(t)`. | <!-- fw:history -->
| `*rx.Action[In, Out]` | `act.Value(t *rx.Track) (Out, bool)` | `act.Value(t *rx.Track) (Out, bool)` | Returns `(Out, bool)` indicating whether a submission has completed with a result. |

### `v2.0.0` Unification Plan

In `v2.0.0`, both `rx.Resource[T]` and `rx.Action[In, Out]` will converge on the exact same method pair everywhere:

- `Get(t *rx.Track) T` — returns `T` (zero value when unresolved), directly assignable to `rx.Getter[T]`.
- `Ready(t *rx.Track) (T, bool)` — returns `(T, bool)` when callers need to distinguish an unresolved state from a legitimate zero value.

---

## 4. `New` / `NewEqual` Constructor Pairing (`API-7`)

Go's `comparable` type constraint excludes slices, maps, functions, and structs containing non-comparable fields. Because fine-grained reactivity suppresses redundant downstream notifications via equality checks, `v1.x` uses a consistent **`<Name>` / `<Name>Equal`** constructor pairing across `rx`:

| Primitive | Default Constructor | Custom-Equality Pair | Why Both Exist in `v1.x` |
| --- | --- | --- | --- |
| **Signal** | `rx.New[T comparable](initial T)` | `rx.NewEqual[T any](initial T, eq func(a, b T) bool)` | Fast built-in `==` for `comparable` types; explicit `eq` for slices/maps/non-comparable structs. |
| **Memo** | `rx.NewMemo[T comparable](ctx, fn)` | `rx.NewMemoEqual[T any](ctx, eq, fn)` | Enables early-cutoff glitch suppression for non-comparable derived outputs. |
| **KeyedList** | `rx.NewKeyedList[K, T comparable](items, keyFn)` | `rx.NewKeyedListEqual[K comparable, T any](items, keyFn, eq)` | Row keys `K` must be `comparable`; row payloads `T` may contain slices/maps via `eq`. |
| **Store** | `rx.NewStore[T any](initial T)` | `rx.NewStoreEqual[T any](initial T, eq func(T, T) bool)` | `NewStore` accepts any struct `T`; `NewStoreEqual` adds whole-record equality suppression. |
| **Store / Keyed Lenses** | `rx.Field`, `rx.FieldScoped`, `rx.KeyedField` | `rx.FieldEqual`, `rx.FieldEqualScoped`, `rx.KeyedFieldEqual` | Matches field-level `comparable` vs. custom `eq` equality suppression. |
| **History (Undo/Redo)** | `rx.NewHistory[T any](ctx, initial, opts...)` | `rx.NewHistoryEqual[T any](ctx, initial, eq, opts...)` | Optional equality deduplication on `Push` for arbitrary snapshot types `T`. |
| **Previous Value** | `rx.Previous[T any](ctx, g)` | `rx.PreviousEqual[T any](ctx, g, eq)` | Suppresses duplicate previous-value updates when `eq` reports unchanged values. |

### `v2.0.0` Consolidation Plan

In `v2.0.0`, GoWebFrameWerks plans to consolidate `*Equal` constructor variants behind functional options (for example, `rx.WithEqual(eq)`) where type constraints permit, while preserving a zero-allocation `==` fast path for `comparable` types. See [COMPATIBILITY.md §3](../COMPATIBILITY.md) for the related Go 1.25 toolchain decision (`API-9`) regarding generic free functions vs. future generic methods.

---

## 5. Deprecated Aliases & Canonical Names (`API-3`)

The table lists each canonical name with the `v1.0` spelling it replaced. The `v1.6.0` release removed the spellings marked "removed in `v1.6.0`"; see [Renamed in v1.6.0](api-naming.md#renamed-in-v160) for the full table. All new code, documentation, examples, and LLM-generated snippets MUST use the **Canonical (`v1.1+`)** column exclusively: <!-- fw:history -->

| Concept | Canonical (`v1.1+`) | Deprecated / Legacy Alias (`v1.0`) | Guidance | <!-- fw:history -->
| --- | --- | --- | --- |
| KeyedList insert by index | `list.InsertAt(idx, item)` | `list.Insert(idx, item)` (removed in `v1.6.0`) | Always use `InsertAt`. | <!-- fw:history -->
| KeyedList update by key | `list.UpdateKey(k, fn)` | `list.UpdateByKey(k, fn)` (removed in `v1.6.0`) | Always use `UpdateKey`. | <!-- fw:history -->
| KeyedList remove by key | `list.RemoveKey(k)` | `list.RemoveByKey(k)` (removed in `v1.6.0`) | Always use `RemoveKey`. | <!-- fw:history -->
| Resource tracked value read | `res.Get(t)` *(or `res.Data(t)` for `(T, bool)`)* | `res.Value(t)` (removed in `v1.6.0`) | Always use `res.Get(t)`; matches `rx.Getter[T]` and avoids confusion with `Action.Data(t) (Out, bool)`. | <!-- fw:history -->
| `a11y` widget bindings | Single-item `h.Item` methods: `dlg.Trigger()`, `dlg.Dialog()`, `dlg.Title()`, `dlg.Desc()`, `dlg.Backdrop()`, `tabs.List()`, `tabs.Tab(i)`, `tabs.Panel(i)`, `menu.Trigger()`, `menu.Menu()`, `menu.Item(i)`, `cb.Input()`, `cb.Listbox()`, `cb.Option(i)`, `tp.Trigger()`, `tp.Tooltip()`, plus `Trigger()`/`Panel()`/`MenuItem()` on newer widgets | Slice-returning `[]h.Item` `*Attrs()` methods (`TriggerAttrs()`, `DialogAttrs()`, `TabAttrs(i)`, `ItemAttrs(i)`, etc.) | Pass single-item methods directly inside `h.Button(dlg.Trigger(), ...)` — zero `append(...)` slice boilerplate. |
| Grouping reusable `h.Item` bundles | `h.Group(items...)` | Manual `[]h.Item` + `append(...)` helpers, or the deprecated alias `h.Items(...)` | Compose reusable classes, attributes, and handlers as a single `h.Item`. `h.Items` is identical to `h.Group` and kept only for compatibility. |
| CSS font-family & background | `css.FontFamily("...")`, `css.Background("...")` *(and `css.Bg("...")`)* | `css.RawDecl("font-family", ...)` / `css.RawDecl("background", ...)` | Prefer typed `css` rules over `css.RawDecl`. |

---

## 6. Core vs. Advanced Surface Matrix (`API-8`)

Roughly **20% of GoWebFrameWerks' exported API surface covers ~90% of everyday applications**. Start with the **Core Surface** column; reach into **Advanced / Power-User** only when you specifically need custom equality, SSR-sync bridges, low-level transactions, multi-core workers, or custom transport codecs.

| Area | Core Surface *(90% of apps — start here)* | Advanced / Power-User Sub-APIs |
| --- | --- | --- |
| **Reactivity (`rx`)** | `rx.New`, `rx.NewMemo`, `rx.NewStore`, `rx.NewLens`, `rx.Field`, `rx.NewKeyedList`, `rx.NewSelector`, `rx.Effect`, `rx.AfterCommit`, `rx.Batch`, `rx.OnCleanup`, `rx.NewKey` / `rx.Provide` / `rx.Use` | `rx.NewEqual`, `rx.NewMemoEqual`, `rx.NewStoreEqual`, `rx.NewKeyedListEqual`, `rx.FieldEqual`, `rx.FieldScoped`, `rx.KeyedField`, `rx.ComposeLens`, `rx.WatchSync`, `rx.Flush`, `rx.Untracked`, `rx.NewResource` / `NewResourceSource`, `rx.NewAction`, `rx.NewHistory` / `NewHistoryEqual`, `rx.AutoSave`, `rx.NewDebouncer` / `NewThrottler`, `rx.WithOwner` |
| **HTML & Events (`h`)** | `h.Div`, `h.Main`, `h.Section`, `h.Button`, `h.Form`, `h.Input`, `h.Textarea`, `h.Select`, `h.T`, `h.Text`, `h.TextInt`, `h.BindValue`, `h.Click`, `h.Submit`, `h.If`, `h.IfElse`, `h.For`, `h.Group`, `h.Shortcut`, `h.Ref`, `h.OnMount` | `h.ForSlice`, `h.Switch`, `h.Maybe`, `h.Await`, `h.Suspense`, `h.ErrorBoundary`, `h.Portal`, `h.On`, `h.OnDocument`, `h.RawHTML`, `h.Elem`, `h.UnsafeURL`, `ElRef.JS()`, `Event.Raw()` |
| **Styling (`css`, `css/tw`)** | `tw.Class`, `tw.ClassWhen`, `tw.Md` / `tw.Dark`, `css.Style`, `css.When`, `css.FontFamily`, `css.Background` / `css.Bg`, `css.Padding` | `css.BindPx`, `css.BindPercent`, `css.BindProp`, `css.Reset`, `css.RootVars`, `css.Theme`, `css.Keyframes`, `css.FontFace`, `css.ImportLayered`, `css.RawDecl`, `css.UnsafeExternalClass`, `tw.Use`, `tw.Parse` |
| **Accessibility (`a11y`)** | Single-item widget methods (`NewDialog`, `NewTabs`, `NewMenu`, `NewTooltip` with `.Trigger()`, `.Dialog()`, `.Title()`, `.Tab(i)`, `.Panel(i)`, `.Item(i)`), `a11y.UseID`, `a11y.Announce` | `a11y.FocusTrap`, `a11y.SkipLink`, `a11y.MoveFocusOnRoute`, `a11y.NewCombobox`, `a11y.NewAccordion`, `a11y.NewContextMenu`, `a11y.NewToastManager`, `a11y.NewSortableList`, legacy `*Attrs()` slice methods |
| **Routing (`router`)** | `router.New`, `router.NewTypedRoute`, `TypedRoute.Handle` / `.Link` / `.Go`, `router.Link`, `router.From`, `mux.Handle`, `mux.Layout` | `router.Loaded`, `router.LoadedPage`, `router.WithGuard`, `router.SafeLocalRedirect`, `router.KeepAlive`, `router.RevalidateOnQuery`, `router.OnBeforeLeave`, `router.LazyBinary`, `router.PrefetchBinary`, `router.WriteHandoff` / `ConsumeHandoff`, `router.WithHashMode` |
| **RPC (`rpc`, `rpc/grpcws`)** | `rpc.NewRegistry`, `rpc.Query`, `rpc.Action`, `rpc.Handle`, `QueryDef.Resource`, `ActionDef.Bind`, `rpc.Error` | `rpc.Stream`, `rpc.HandleStream`, `rpc.WithMiddleware`, `rpc.WithCodec`, `rpc.WithSWR`, `rpc.WithRetry`, `rpc.Upload`, `rpc.SetCookie`, `rpc.IdempotencyMiddleware`, `rpc/grpcws` |
| **Persistence & Platform (`web/*`, `parallel`)** | `storage.LocalSignal`, `idb.OpenWithFallback`, `idb.NewCollection` | `idb.ReadTx` / `WriteTx` / `Then`, `storage.NewDraft`, `web/cache`, `web/pwa`, `web/realtime`, `web/observers`, `web/device`, `web/graphics`, `web/crypto`, `web/intl`, `web/workers`, `web/interop`, `parallel` |
| **Testing (`testkit`, `replay`)** | `testkit.Mount`, `testkit.New`, `testkit.RenderSSR`, `testkit.RoundTripHydrate` | `testkit.RoundTripHydrateMismatch`, `testkit.DeferredQuery` / `DeferredAction`, `testkit.MockTask`, `env.Clock()`, `env.AssertNoLeaks()`, `replay.NewRecorder` / `Run` / `GenerateRegressionTest` |

---

## Companion References

- [COMPATIBILITY.md](../COMPATIBILITY.md) — SemVer 2.0.0 rules, Tier-1 vs. Tier-2 stability tiers, and the Go 1.25 minimum toolchain decision (`API-9`).
- [llms.txt](../llms.txt) — Compact Core vs. Advanced quick-start and canonical symbol table for coding agents.
- [15 — Component Patterns & Architecture](15-component-patterns.md) — Props decision table, state placement, and composition examples.
- [error-codes.md](error-codes.md) — Complete catalog of canonical `FW-*` error and panic codes.
