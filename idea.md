# GoWebFrameWerks — Refined Architecture & Vision (Post-Adversarial Review)

> **Status:** Refined Design Spec (Adversarial Review Incorporated)  
> **Date:** December 17, 2026  
> **Companion Research:** [research/GOLANG.md](./research/GOLANG.md) (Go 1.19–1.28 features, G–M–P concurrency, and WebAssembly realities)  
> **Prior Art Audited:** `C:\Users\mreca\Desktop\GoWebComponents` (v8.0.0 — including `PRODUCTION_READINESS.md`, `V5_SIZE_STORY.md`, `UPSTREAM_TOOLCHAIN_ASKS.md`, and `html/sugar.go`)

---

## 1. The Core Vision

Build a **Next.js-inspired, CSR-first full-stack web framework in explicit pure Go** combining:

1. **Solid.js-style fine-grained atomic reactivity** — components run **once** on mount; state changes mutate only the exact bound DOM text/attribute/class/list slots with zero VDOM diffing and zero Rules of Hooks.
2. **100% idiomatic, explicit pure Go** — struct+method components, `h.` element builders (no `.templ`, no dot-imports, no file-system routing codegen, no `//magic:comment` RPC codegen), explicit `*rx.Track` dependency tracking, and `context.Context` integration.
3. **Compile-checked Typed CSS (`css`)** — deterministic atomic/layered CSS with `@layer`-guaranteed `css.When` overrides, zero raw `h.Class(string)` sprawl, and explicit auditable escape hatches for the unavoidable 5% (third-party CSS, `@keyframes`, `::before`/`::after`, arbitrary grid templates).
4. **Go stdlib-aligned routing + Next.js full-stack ergonomics** — Go 1.22+ `net/http.ServeMux` path patterns (`{id}`, `{slug...}`, `{$}`) + conflict panics, orthogonal persistent nested layouts, CSR-first SPA with first-class SSR / streaming SSR / resilient hydration, typed zero-codegen RPC, and single-binary deployment.
5. **LLM-first authoring ergonomics** — ~7 lean core packages, one canonical way to do everything, regular naming grammar, compile-time guardrails, `go/analysis` static checks (`fw vet`), and sub-second headless `go test`.

---

## 2. Hard-Won Lessons from `GoWebComponents` (v8)

Empirical benchmarks from `GoWebComponents` (`PRODUCTION_READINESS.md`, `V5_SIZE_STORY.md`, `UPSTREAM_TOOLCHAIN_ASKS.md`) guide every non-negotiable engineering rule here:

### Carry Forward
- **Single-language, single-binary deploy** serving precompressed `.wasm.br`, SSR HTML, and typed RPC with zero Node.js/npm.
- **Type-safe end-to-end RPC** sharing Go structs between client and server with built-in `http.CrossOriginProtection` (CSRF).
- **Compile-checked CSS** carried seamlessly through per-request SSR `<style>` + client hydration seeding.
- **Crash containment & structured diagnostics** at every Wasm/event/goroutine boundary.
- **Real-browser measurement hygiene** (headed Chromium LoAF / Event Timing + checksum-verified `.wasm` artifacts) alongside pure-Go `go test`.

### Leave Behind
- **React Fiber VDOM reconciler in single-threaded Wasm** — caused real-browser `oninput` long frames and 9–11 ms single-threaded Wasm GC pauses.
- **Hooks & `any`/reflection state (`AtomRegistry`, `sameFunctionIdentity`, `UseEvent`, `MapKeyedComponent`)** — un-idiomatic in Go, fights memoization, bloats Wasm, breaks TinyGo.
- **`encoding/json/v2` inside client `.wasm`** — empirically proven in GWC v7 (`V5_SIZE_STORY.md`) to add **+976 KB raw / +248 KB gzip** to a minimal counter binary.
- **Surface-area sprawl** — 40+ packages in one `go.mod`, dual HTML APIs (`html` vs `html/shorthand`), dual CSS layers, and 8 overlapping list helpers.

---

## 3. Locked-In Architectural Decisions

| Area | Decision | Key Engineering Safeguard |
| :--- | :--- | :--- |
| **HTML Surface** | Unified `h` package (`h.Div`, `h.Button`, `h.If`, `h.For`) with sealed `...h.Item` (no dot-imports, no `.templ`) | Zero `any` boxing, zero reflection, zero namespace collisions, compile-checked for LLMs. |
| **Component Pattern** | Plain Go **structs + methods** (`func (c *Clicker) View(ctx context.Context) h.Node`) | Flat, scannable, directly unit-testable in `go test`; avoids JS closure pyramids. |
| **Reactivity Engine (`rx`)** | Solid-style push-pull (`Clean/Check/Dirty`) with **explicit `*rx.Track`** (`sig.Get(t)` / `sig.Peek()`) | Zero hidden global state; race-safe under `t.Parallel()`; generation-stamped `*rx.Track` panics on escape/stale use in dev/test. |
| **Ownership & Disposal** | Synchronous intrusive **`rx.Owner` tree** backing `ctx` (**NOT** `context.AfterFunc`) | Zero goroutine storms on list teardown; shallowest-depth disposal runs *before* descendant updates (eliminates zombie-child nil panics). |
| **Reactive Collections** | `rx.KeyedList[K, T]` (keyed store with per-row `*rx.Signal[T]`) | Plain JSON DTOs load via `SetAll(items)` while `UpdateKey(k, fn)` updates O(1) DOM nodes without cloning/diffing the whole slice. |
| **Typed CSS (`css`)** | Compile-checked typed CSS default with **`@layer fw-base` / `@layer fw-when`** + regular naming | Cascade layers guarantee `css.When` always overrides base styles regardless of stylesheet insertion order; explicit `css.UnsafeExternalClass` / `css.RawDecl` / `css.Keyframes` / `css.Before`/`After` cover the last 5%. |
| **Wasm↔DOM Connector** | **100% pure Go `syscall/js`** (zero custom framework JS, zero `eval`, strict CSP safe—inspired by GWC's `internal/platform/jsdom/adapters.go`) | Caches bound `document` methods (`createElement`, `createElementNS` for SVG, `createTextNode`, `createComment`, `createDocumentFragment`). Because Solid-style reactivity mutates only 1–3 DOM nodes per interaction, direct `syscall/js` stays fast while keeping `preventDefault()`, `stopPropagation()`, `focus()`, `<dialog>.showModal()`, and IME `compositionstart`/`compositionend` guards 100% synchronous with zero JS runtime! Bulk list mounts use native `<template>` / `DocumentFragment` through `syscall/js`. |
| **Hydration (No Compiler)** | **Anchor-ID (`data-fw="N"`) + Comment-Marker (`<!--$N-->...<!--/N-->`)** walked purely from Go `syscall/js` | Immune to HTML5 text-node merging, auto-`<tbody>`, and browser-extension DOM injection; adopts live user-typed `<input>` values directly from DOM on mount; zero custom JS pre-hydration shims. |
| **Router (`router.Mux`)** | Go 1.22+ `net/http.ServeMux` path syntax (`{id}`, `{path...}`, `{$}`) + conflict panics | Orthogonal `Layout` vs. `Prefix` (supports pathless layouts like `AuthLayout`); normalized group index routes (no `/dashboard` vs `/dashboard/` loop); monotonic `navID` cancellation; fresh mount on param change (`KeepAlive()` opt-in); History API default + Hash opt-in. |
| **SSR vs. Streaming Loaders** | Explicit split: **blocking route loaders** (`WithLoader`) vs. **deferred streaming resources** (`rx.NewResource` + `h.Suspense`) | Blocking loaders resolve before HTTP headers flush so `WithHead` emits real SEO `<title>`/`<meta>` and returns real HTTP `404`/`302`; deferred resources stream out-of-order after `200 OK`. One canonical Suspense mechanism (`h.Suspense`). |
| **RPC (`rpc`)** | Zero-codegen `rpc.Query` / `rpc.Action` + `rpc.Handle` + `rpc.Error` + `rpc.SetCookie` | Startup check panics if any registered RPC contract lacks a server handler; in-process dispatch during SSR with shared auth `ctx`; `net/http` / `rpc.Stream` handles SSE & multipart uploads. |
| **Go + TinyGo Split** | **Client core** on clean reflection-free Go subset (`GOEXPERIMENT=nojsonv2` + pluggable `rpc.Codec`); **Server & CLI** exploit full Go 1.27/1.28 | Avoids the +976 KB `encoding/json/v2` Wasm bloat and keeps TinyGo 0.45+ compatibility on client builds while using `json/v2`, `os.Root`, `go/analysis`, `testing/synctest`, `procmem`, and HTTP/2 parking on the server/CLI. |
| **Concurrency** | Structured panic-contained `app.Go(ctx, fn)` | Never crashes Wasm on goroutine panics; tied to owner cancellation. |

---

## 4. Package Architecture: Lean Core + Full Native Browser Suite (`web/*`)

Go's linker dead-code-eliminates unimported packages completely—so we get **both** a tiny ~7-package core (easy for LLMs & minimal Wasm binaries) **and** complete first-class coverage of native browser APIs & GWC's companion features with **zero** bytes paid for anything you don't import:

```text
github.com/monstercameron/GoWebFrameWerks/
  # --- Core Framework (~7 packages, zero external deps) ---
  rx/             # Owner tree, Signal[T], Memo[T], Effect, Batch, KeyedList[K,T], Resource[T], Provide/Use
  h/              # Sealed ...h.Item builders, reactive text/attrs, If/IfElse/Unless/Switch/For/Suspense/ErrorBoundary
  css/            # Compile-checked typed CSS (@layer fw-base / fw-when), When, Bind*, Keyframes, SSR sink + hydration
  router/         # ServeMux-aligned Mux, orthogonal Layout/Prefix, blocking WithLoader, Guard, Head, Link, History/Hash
  rpc/            # Zero-codegen Query/Action, Handle, Error(status), SetCookie, pluggable Codec, SSR in-process dispatch
  app/            # CSR Mount(), Anchor/Marker Hydration, SSR/Streaming Handler(), app.Go(), Crash Containment
  testkit/        # Pure-Go headless reactive TestDOM + router + rpc + browser API mocks + testing/synctest helpers

  # --- Full Native Browser Platform Suite (100% pure Go syscall/js + native test seams, reactive where natural) ---
  web/cache/      # Native Cache Storage API (window.caches): Open, Match, Put, Delete, Cache-First / SWR / Network-First
  web/storage/    # localStorage/sessionStorage (reactive LocalSignal[T] + cross-tab sync), IndexedDB, OPFS, document.cookie
  web/pwa/        # Service Workers, UpdateAvailable signal, Web App Manifest, InstallPrompt, Online signal, offline replay queue
  web/realtime/   # WebSocket, EventSource (SSE), BroadcastChannel, MessageChannel, WebRTC
  web/observers/  # Reactive IntersectionObserver, ResizeObserver, MutationObserver, MediaQuery, PageVisibility
  web/device/     # Clipboard, Notifications, Geolocation, File System Access / File Picker / Drag-Drop / Blob, Web Share, Fullscreen, WakeLock, Permissions, Gamepad
  web/graphics/   # Canvas 2D, WebGL, WebGPU, requestAnimationFrame loop, View Transitions API, Web Animations API
  web/crypto/     # Web Crypto (crypto.subtle) + pure-Go native parity
  web/intl/       # Browser Intl (dates, numbers, currency, pluralization, locale)
  web/workers/    # Dedicated & Shared Web Workers, worker pools, Transferable ArrayBuffers

  # --- Modular App Companions (zero heavy deps in root go.mod) ---
  a11y/           # Focus traps, roving tabindex, ARIA live regions, modal/dialog/radiogroup helpers
  anim/           # Springs, View Transitions, WAAPI, prefers-reduced-motion aware
  head/           # SEO <title>, <meta>, OpenGraph, JSON-LD, preload/preconnect hints
  i18n/           # Typed locales, plural rules, SSR-aligned locale bootstrap
  validate/       # Shared client + server typed struct/form validation
  sanitize/       # HTML & URL sanitization
  flags/          # Feature flags & deterministic experiments
  virtual/        # Windowed list virtualization powered by web/observers
  devtools/       # Signal/Owner graph inspector, hydration diagnostics, timeline

  # --- Isolated Separate Modules (own go.mod — never bloat root dependency graph) ---
  cmd/fw/         # Dev server, live reload, fw vet (go/analysis), dual Go/TinyGo build & brotli release
  ext/sqlite/     # Optional local-first SQLite over OPFS/Wasm
  ext/desktop/    # Optional native desktop host adapter (WebView2/Wails)
  ext/otel/       # Optional OpenTelemetry tracing exporter
```

> **GWC Golden Rule Preserved Across `web/*`:** *One exported Go API, two implementations (`_wasm.go` and `_native.go`).* Every `web/*` package runs against the real browser API in Wasm and compiles cleanly against deterministic in-memory fakes in `go test` and native SSR!

---

## 5. Refined API Sketches (Fully Consistent Across All Packages)

### 5.1 Reactivity & Ownership (`rx`)
```go
// Explicit *rx.Track — zero hidden globals, compile-checked reactive reads.
count := rx.New(0)
doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
    return count.Get(t) * 2
})

// Reactive side effect — attached synchronously to ctx's rx.Owner (zero goroutines on teardown).
rx.Effect(ctx, func(t *rx.Track) {
    app.SetTitle("Count: " + strconv.Itoa(count.Get(t)))
})

// Event handler reads via Peek() and batches multi-signal writes.
rx.Batch(func() {
    count.Set(count.Peek() + 1)
})
```

### 5.2 Components, Props, Slots & Context Injection (The Solid-in-Go Model)

Because components run **once** on mount (never re-rendering on prop changes like React), Go's type system makes the exact reactivity contract of every prop **compile-time explicit**:

| Prop Field Type | Meaning | Caller Passes |
| :--- | :--- | :--- |
| `T` (e.g., `Title string`) | **Static** — set once at mount | `"Settings"` |
| `rx.Read[T]` | **Reactive read-only** — parent owns writes, child subscribes surgically | `count` (`*rx.Signal[int]` or `*rx.Memo[int]`) |
| `func(*rx.Track) T` | **Reactive expression** — accepts both bare `sig.Get` or derived closures | `isOpen.Get` or `func(t *rx.Track) bool { ... }` |
| `*rx.Signal[T]` | **Explicit two-way binding** — child may also mutate (e.g., `Modal.Open`, `SearchBox.Query`) | `modalOpen` |
| `func(...)` | **Callback** — plain Go func/method, never stale, zero `UseEvent` needed | `p.onSave` |
| `...h.Item` / `h.Node` / `func(context.Context) h.Node` | **Children & named slots** (eager or lazy scoped slots) | Child nodes and/or extra typed `css.Style` items |

```go
// 1. Stateless/lightweight function component with explicit static + reactive props
type BadgeProps struct {
    Label  string                 // Static
    Count  rx.Read[int]           // Reactive read-only (Signal or Memo)
    Active func(*rx.Track) bool   // Reactive predicate (sig.Get or closure)
    OnTap  func()                 // Plain callback
}

func Badge(ctx context.Context, p BadgeProps) h.Node {
    return h.Button(
        badgeStyle,
        css.When(p.Active, badgeActiveStyle),
        h.OnClick(p.OnTap),
        h.Text(p.Label),
        h.Span(h.BindInt(p.Count.Get)),
    )
}

// 2. Wrapper component with variadic children (accepts nodes + caller typed CSS!)
func Card(title string, children ...h.Item) h.Node {
    return h.Section(
        cardStyle,
        h.H2(cardTitleStyle, h.Text(title)),
        h.Div(append([]h.Item{cardBodyStyle}, children...)...),
    )
}

// 3. Deep subtree state without prop-drilling via typed context.Context keys
var AuthKey = rx.NewKey[*AuthStore]()

// In RootLayout:
ctx = rx.Provide(ctx, AuthKey, NewAuthStore(ctx))

// 6 levels deep (zero wrapper Provider nodes, zero `any` casts):
auth := rx.MustUse(ctx, AuthKey)
```

### 5.3 Struct + Method Component with Typed CSS & Conditional Helpers (`h` + `css`)
```go
var (
    cardStyle = css.Define(
        css.DisplayFlex, css.FlexCol, css.Gap(css.Space4),
        css.Padding(css.Space6), css.Radius(css.RadiusXL),
        css.Bg(css.White), css.Border(css.Px(1), css.Solid, css.Slate200),
        css.Dark(css.Bg(css.Slate900), css.BorderColor(css.Slate700)),
    )
    activeBorder = css.Define(css.BorderColor(css.Blue500))
)

type Counter struct {
    count   *rx.Signal[int]
    doubled *rx.Memo[int]
}

func NewCounter(ctx context.Context, initial int) *Counter {
    c := &Counter{count: rx.New(initial)}
    c.doubled = rx.NewMemo(ctx, func(t *rx.Track) int { return c.count.Get(t) * 2 })
    return c
}

func (c *Counter) Increment() { c.count.Update(func(n int) int { return n + 1 }) }

func (c *Counter) View(ctx context.Context) h.Node {
    return h.Section(
        cardStyle,
        // Emitted in @layer fw-when — guaranteed to override cardStyle's border color!
        css.When(func(t *rx.Track) bool { return c.count.Get(t) >= 10 }, activeBorder),
        h.P(h.Text("Count: "), h.BindInt(c.count.Get)),
        h.P(h.Text("Doubled: "), h.BindInt(c.doubled.Get)),
        h.If(
            func(t *rx.Track) bool { return c.count.Get(t) >= 10 },
            func(branchCtx context.Context) h.Node {
                return h.Span(h.Text("Milestone reached!"))
            },
        ),
        h.Button(
            h.Type("button"),
            h.DisabledIf(func(t *rx.Track) bool { return c.count.Get(t) >= 100 }),
            h.OnClick(c.Increment),
            h.Text("Increment"),
        ),
    )
}
```

### 5.4 Review of GWC `html/sugar.go` Helpers → `h` Package

| GWC Helper | `GoWebFrameWerks` (`h` / `css`) | Improvement |
| :--- | :--- | :--- |
| `If(bool, Node)` | `h.If(when func(*rx.Track) bool, then func(context.Context) h.Node)` | Lazy & reactive; synchronous `Owner` disposal on hide. |
| `IfElse` / `Unless` | `h.IfElse` / `h.Unless` (taking `func(*rx.Track) bool` + lazy branch funcs) | Isolated `Owner` per branch; zero zombie-child panics. |
| `When(bool, string)` | `css.When(when func(*rx.Track) bool, rules ...css.Rule)` | Compile-checked typed CSS in `@layer fw-when`. |
| `Switch(any, ...)` | `h.Switch[T comparable](target func(*rx.Track) T, branches ...h.CaseBranch[T])` | Zero `reflect.DeepEqual`; compile-checked `h.Case` / `h.Default`. |
| `Maybe[*T]` | `h.Maybe[T](val func(*rx.Track) *T, render func(context.Context, T) h.Node)` | Reactive nil-safe pointer unwrapping. |
| `DisabledIf` / `CheckedIf` / `ReadOnlyIf` / `SelectedIf` / `HiddenIf` / `TextIf` | Upgraded to take `func(*rx.Track) bool` (works directly with `flag.Get`!) | Surgical single-attribute/text mutation. |
| 8 `Map*` / `*Seq` helpers + `MapKeyedComponent` | Consolidated into `h.For[K comparable, T any](list *rx.KeyedList[K, T], render ...)` + `h.ForSlice` | O(1) row updates via per-row signals; deletes `sync.Map`/`reflect` fiber workaround. |
| `Text(any)` | Split into `h.Text(string)`, `h.Textf(fmt, ...any)`, `h.BindText(func(*rx.Track) string)`, `h.BindInt(func(*rx.Track) int)` | Keeps `reflect` and `fmt` out of hot paths & TinyGo bundles. |
| `Prevent`, `Stop`, `Debounce`, `Throttle`, `OrElse`, `Coalesce`, `Join` | Kept in `h` (calling `e.preventDefault()` / `e.stopPropagation()` directly via `syscall/js`) | Real browser `preventDefault()`/`stopPropagation()` guaranteed synchronously in pure Go. |
| `Class(string)`, `ClassNames`, `ClassMap`, `Style(map)` | Removed (replaced by `css` + explicit `css.UnsafeExternalClass` / `css.RawDecl`) | 95% compile-checked; clean auditable escape hatch for the remaining 5%. |

### 5.5 Stdlib-Aligned Router, Orthogonal Layouts & Blocking vs. Streaming Loaders
```go
func NewApp() *app.App {
    mux := router.NewMux()

    // Pathless layout group (orthogonal to URL prefixes!)
    mux.Layout(AuthLayout, func(r *router.Mux) {
        r.HandlePage("/login", router.Page(NewLoginPage))
        r.HandlePage("/signup", router.Page(NewSignupPage))
    })

    mux.Layout(RootLayout, func(r *router.Mux) {
        r.HandlePage("/{$}", router.Page(NewHomePage))

        r.Prefix("/dashboard",
            router.WithLayout(DashboardLayout),
            router.WithGuard(RequireAuth), // Runs BEFORE mounting DashboardLayout
            func(d *router.Mux) {
                d.HandleIndex(router.Page(NewOverviewPage)) // Canonical /dashboard (no trailing-slash trap)
                d.HandlePage("/users/{id}", router.LoadedPage(
                    // Blocking loader: resolves before HTTP headers flush -> real 404/302 + SEO <title>!
                    func(ctx context.Context, rc *router.Context) (UserSummary, error) {
                        return shared.LoadUser.Call(ctx, rc.PathValue("id"))
                    },
                    NewUserPage, // Inside UserPage, slow widgets use rx.NewResource + h.Suspense to stream!
                    router.WithHead(func(rc *router.Context, u UserSummary) router.Head {
                        return router.Head{Title: u.Name + " — GoWebFrameWerks"}
                    }),
                ))
            },
        )
    })

    return app.New(app.Config{
        Document: RootDocument,
        Router:   mux,
        NotFound: NotFoundPage,
        Error:    RootErrorBoundary,
    })
}
```

### 5.6 Zero-Codegen Typed RPC (`rpc`)
```go
// shared/rpc.go (compiled into both client Wasm and server binary)
var LoadUser = rpc.Query[string, UserSummary]("users.load")
var UpdateUser = rpc.Action[UpdateUserReq, UserSummary]("users.update")

// cmd/server/handlers.go (server-only — DB drivers NEVER enter .wasm)
rpc.Handle(a, shared.LoadUser, func(ctx context.Context, id string) (UserSummary, error) {
    u, err := db.GetUser(ctx, id)
    if errors.Is(err, db.ErrNotFound) {
        return UserSummary{}, rpc.Error(http.StatusNotFound, "user_not_found", "user does not exist")
    }
    return u, err
})
```
- Startup validation in `a.Handler(...)` **panics immediately** if any registered `rpc.Query`/`rpc.Action` has no server handler attached.
- `rpc.SetCookie(ctx, cookie)` and `rpc.Header(ctx)` support real auth flows cleanly; multipart uploads and SSE streams use `net/http` (or `rpc.Stream`).

### 5.7 `fw vet` (`go/analysis`) Reactive Linter Scope
With explicit `*rx.Track`, `fw vet` focuses on the real remaining footguns:
1. Calling `sig.Peek()` inside any `func(*rx.Track)` closure (unless explicitly wrapped in `rx.Untrack(...)`).
2. Capturing a `*rx.Track` variable inside another closure or `app.Go` goroutine.
3. Passing an outer `ctx` instead of the inner `branchCtx` inside `h.If`, `h.For`, `h.Switch`, or `h.Suspense`.
4. Allocating large `css.Style(...)` blocks inside `h.For` row renderers (suggest hoisting to `css.Define`).
5. Importing server-only packages into client Wasm targets.

### 5.8 Persistence, PWAs & Stateful Animations

- **4-Tier Native Browser Persistence (`web/storage`, `web/cache`, `ext/sqlite`):**
  1. `storage.LocalSignal(ctx, key, initial)` — reactive `localStorage` / `sessionStorage` signal with automatic cross-tab `storage` event sync.
  2. `web/storage/idb` — typed `IndexedDB` stores for structured offline data, versioned state snapshots, cached `rpc.Query` hydration, and durable offline mutation queues.
  3. `web/cache` — typed native `window.caches` (`CacheStorage`) with Cache-First / Stale-While-Revalidate / Network-First plans.
  4. `OPFS` (`navigator.storage.getDirectory()`) + isolated `ext/sqlite` module for full local-first SQLite without bloating root apps.
- **Reactive PWAs (`web/pwa`):**
  - `pwa.Register(ctx, "/sw.js")` (`sw.UpdateAvailable`, `sw.ApplyUpdate()`), `pwa.Install(ctx)` (`install.CanInstall`, `install.Prompt()`), `pwa.Online(ctx)` (`rx.Read[bool]`), and `pwa.NewMutationQueue` (optimistic UI + IndexedDB queue + automatic reconnect replay).
  - `app.Handler(...)` auto-serves `/manifest.webmanifest` from a typed Go `pwa.Manifest` and a tiny deterministic `/sw.js` generated from your Go `pwa.CachePlan` (zero hand-written JS).
- **Stateful Animations (`anim` + `web/graphics`):**
  - **Zero-re-render 60/120fps Spring Signals (`anim.NewSpringSignal`):** One shared `requestAnimationFrame` ticker steps only active springs (0% idle CPU) and updates a single CSS custom property (`transform`/`opacity`) directly—interruptible mid-flight with preserved velocity.
  - **Enter/Exit Presence (`anim.Presence`):** Keeps DOM + `branchCtx` alive during `PhaseExiting` and reverses smoothly if re-opened mid-exit; drives native **Web Animations API (`el.animate`)** off-main-thread on the GPU compositor or `@layer fw-when` CSS transitions.
  - **Keyed List FLIP (`anim.ForFLIP`):** Combines GWC's pure `DiffKeyedRects` with `rx.KeyedList` + GPU-composited WAAPI `el.animate` (zero per-frame Wasm calls).
  - **Route & Shared-Element View Transitions:** `router.WithViewTransition()` + typed `css.ViewTransitionName(...)` over native `document.startViewTransition`.
  - **Accessible & Deterministic:** Automatically honors reactive `prefers-reduced-motion` (`web/observers.ReducedMotion`) and keeps all spring/FLIP/phase math pure Go for deterministic `go test` stepping.

---

## 6. Phased Delivery & Explicit Deferrals

### Deferred Intentionally (Keep Phase 1 Crisp)
- **Islands / 0 KB Wasm partial hydration:** Phase 3+ (Phase 1 nails monolithic CSR + SSR + full anchor/marker hydration).
- **Web Worker compute offload primitive:** Phase 2+ (GWC's `PRODUCTION_READINESS.md` showed multi-artifact Wasm workers add ~1084 ms cold-start complexity; optimize single-binary fine-grained updates first).
- **Go 1.27 generic methods & Go 1.28 inferred literals in public client APIs:** Defer until TinyGo parity and LLM reliability mature; exploit Go 1.27/1.28 freely on server & CLI.

### Next Milestone
1. Write **`ARCHITECTURE.md`** with exact pure-Go `syscall/js` DOM connector design (cached bound methods, SVG namespace handling, `<template>`/`DocumentFragment` bulk mounts, IME guards), `rx.Owner` + push-pull scheduler invariants, `@layer` CSS emitter, anchor/marker hydration state machine, and `router.Mux` precedence spec.
2. Build **Phase 1** (`rx` + `h` + `css` + `router` + `rpc` + `app` + `testkit`) and benchmark it head-to-head against `GoWebComponents` v8 and React 19 on the Bill/Tip Splitter & 1,000-row table benchmarks.
