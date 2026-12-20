# GoWebFrameWerks — Project-Wide Engineering & Agent Guide

> **Authoritative Reference:** Every human and AI agent contributing to `GoWebFrameWerks` MUST follow this guide together with [spec.md](./spec.md) and the **Google Go Style Guide** (`https://google.github.io/styleguide/go/`).

---

## 1. Go Style & Engineering Baseline (Google Go Style Guide)

All Go code in this repository adheres to the **Google Go Style Guide** ([Style Guide](https://google.github.io/styleguide/go/guide), [Style Decisions](https://google.github.io/styleguide/go/decisions), [Best Practices](https://google.github.io/styleguide/go/best-practices)) and **Effective Go**:

1. **Clarity > Simplicity > Concision > Maintainability > Consistency** (Google Go Style Core Principles):
   - Write obvious, linear, least-surprise Go. Avoid clever abstractions, reflection magic, and premature generalization.
   - Always format with `gofmt`. Never suppress `go vet`.
2. **Naming (Google Go Style Decisions — Naming):**
   - **MixedCaps** (`camelCase` / `PascalCase`); never `snake_case` in Go identifiers (only in file build-tag suffixes like `foo_wasm.go`, `foo_native.go`, `foo_test.go`).
   - **Initialisms** keep consistent casing (`URL`, `HTML`, `CSS`, `DOM`, `RPC`, `SSR`, `CSR`, `ID`, `JS`, `JSON`, `HTTP`, `CSP`, `Wasm` or `WASM` consistently — prefer `Wasm` in identifiers, `URL`/`ID`/`HTML`/`CSS`/`RPC`/`SSR`/`DOM`/`JS` all-caps).
   - **No stuttering:** Never repeat the package name in exported symbols (`router.Mux`, not `router.RouterMux`; `css.Style`, not `css.CSSStyle`; `rx.Signal`, not `rx.RxSignal`).
   - **No `Get` prefix** on simple getters (`sig.Peek()`, `s.ClassName()`; `sig.Get(t)` is the explicit tracked reactive read, `sig.Get(rx.Untracked())` for untracked reads).
   - **Short, consistent receiver names** (1–2 letters, never `this` or `self`, consistent across every method on a type).
   - **Short local variable names** proportional to scope (`i`, `n`, `el`, `t`, `ctx` in tight scopes; descriptive names for larger scopes or struct fields).
   - **Package names:** lowercase, single-word, singular nouns (`rx`, `h`, `css`, `app`, `router`, `rpc`, `parallel`, `sanitize`, `head`, `a11y`, `validate`, `anim`, `testkit`). Never create `util`, `common`, `helpers`, or `misc`.
3. **Control Flow, Errors & Panics (Google Go Best Practices):**
   - **Indent error flow / happy path left:** Return early; avoid `else` after `return`, `break`, or `continue`.
   - **Context first:** Always pass `ctx context.Context` as the first parameter; never store `context.Context` inside a long-lived struct (only transient request/render scopes if unavoidable).
   - **Explicit error handling:** Never silently ignore errors (`_ = ...` only with a brief rationale or when truly infallible). Wrap errors with `%w` (or `errcode.New(code, msg, cause)`) preserving `errors.Is`/`errors.As`. Never capitalize error strings or end them with punctuation.
   - **Coded panics & errors ONLY:** Every framework panic or structured error MUST use a canonical code from `internal/errcode` (`FW-*`). Never invent ad-hoc uncoded panics.
   - **Zero-value usefulness:** Design structs so their zero value is safe or clearly documented; pre-allocate slices/maps with known capacity (`make([]T, 0, n)`).
4. **Documentation & Comments:**
   - Every exported package, type, function, method, and constant MUST have a GoDoc comment starting with the exact symbol name (`// Signal holds a reactive value...`).
   - Comment *why* (invariants, concurrency protocols, performance trade-offs, browser quirks), never *what* obvious code does.
   - Use `// TODO(area): actionable reason` for intentional deferred work; never leave dead commented-out code.
5. **Interfaces & API Hygiene:**
   - **Accept interfaces, return concrete structs** (except sealed marker interfaces like `h.Item` / `h.Node` / `rx.Read[T]`).
   - **Define interfaces at the consumer** (e.g. `app.ParallelRunner` decouples `app` from `parallel`; structural `HTTPStatus() int`, `FieldErrors() map[string]string`, `JSBlob() (any, bool)` prevent import cycles).
   - **Functional options** (`Option` funcs) for extensible constructors (`app.New`, `router.New`, `testkit.New`, `rpc.Query`).
   - **Zero `any` in public UI/state APIs** — use Go generics (`[T any]`, `[K comparable, T any]`).
   - **`v0.2.0` Single-Name API Conventions:** Use canonical `rx.New`, `rx.Untracked()`, `rx.WatchSync` (immediate/synchronous, runs on SSR) vs `rx.Effect` (post-mount client side effects, skipped on SSR), `h.T`, `h.Click`, `h.Submit`, `h.On("click", ...)` / `h.On("submit", ...)` (when `h.Event` is needed), `router.From(ctx)`, `rpc.WithMiddleware`, `ActionDef.Bind`, and `app.Mount` / `app.New` (minimum toolchain floor `go 1.25.0`).
6. **Concurrency Discipline (Google Go Best Practices):**
   - Every goroutine MUST have a clear owner, bounded lifetime, and deterministic cancellation path via `ctx.Done()` or `rx.Owner` disposal. Never fire-and-forget `go fn()`; inside UI/app code, use `app.Go(ctx, fn)` or `rx.Resource`/`rx.Action`.
   - Never mutate shared state without synchronization; every test suite MUST be `-race`-clean and leak-free (`pprof.Lookup("goroutineleak")` / `env.AssertNoLeaks()`).
   - Keep critical sections minimal; never invoke user callbacks or DOM/JS calls while holding internal locks.

---

## 2. GoWebFrameWerks v1.0 Non-Negotiable Architecture Rules

1. **Zero External Dependencies in Root `go.mod`:**
   - Root `go.mod` (`module github.com/monstercameron/GoWebFrameWerks`) uses **Go standard library ONLY**. Never add third-party `require` entries to root `go.mod`.
   - CLI/tooling dependencies (`fsnotify`, `andybalholm/brotli`, `golang.org/x/tools`, etc.) belong exclusively in `cmd/fw/go.mod`.
   - Browser E2E dependencies belong exclusively in isolated nested test modules.
2. **Zero `reflect` & Zero Bloat in Client Wasm Core:**
   - `rx`, `h`, `css`, `router`, `parallel`, `sanitize`, `anim`, `internal/view`, `internal/errcode`, `internal/devhook`, and `app` (`js/wasm` build) MUST NOT import `reflect`, `regexp`, `fmt`, `html/template`, `log/slog`, `net/http`, `crypto/tls`, `database/sql`, or `encoding/json/v2`.
   - Verify with `GOOS=js GOARCH=wasm go list -deps ./rx ./h ./css ./router ./parallel ./sanitize ./anim ./app`.
   - Keep client code **TinyGo-compatible** (`tinygo build -target=wasm -opt=z`): avoid `reflect`, `runtime.SetFinalizer`, and unsafe internal runtime assumptions.
3. **Zero Global Mutable Runtime State:**
   - Never store reactive queues, owners, router state, RPC registries, or CSS registries in package-level globals.
   - Everything is scoped per `*rx.Runtime` / `*app.App` / per-SSR-request so concurrent SSR renders are 100% isolated and leak-free.
4. **Strict CSP & Minimal JS Bridge (`window.__FW_DOM__`):**
   - Framework DOM logic, event delegation, hydration, and reactivity run in Go, paired with a compact, Strict-CSP-safe JS command-buffer bridge (`window.__FW_DOM__` in `loader.<hash>.js`, zero synthetic `data-*`) and a tested pure-`syscall/js` fallback when absent.
   - **Zero `eval`, zero `new Function`, zero inline `<script>`/`<style>` without nonces.**
   - Strict CSP target: `default-src 'self'; script-src 'self' 'wasm-unsafe-eval' 'nonce-<n>'; style-src 'self' 'nonce-<n>'; worker-src 'self'; object-src 'none'; base-uri 'self'` — **0 `securitypolicyviolation` events** in dev and prod.
5. **Security-by-Default:**
   - All URL attributes (`href`, `src`, `action`, `formaction`, `xlink:href`) pass through `sanitize.URL` (blocking `javascript:`, `vbscript:`, unsafe `data:`).
   - All `on*` and `srcdoc` attributes are blocked via `sanitize.IsBlockedAttr` (use typed `h.On*`).
   - `h.RawHTML` accepts ONLY `sanitize.SafeHTML` (never raw `string`).
   - `css.BindProp` / `css.RawDecl` validate values with manual ASCII byte checks (zero `regexp`), rejecting `;`, `{`, `}`, `</style`, and unsafe `url(...)`.
   - Boot JSON inside `<script id="__fw_boot">` MUST escape `<`, `>`, `&`, U+2028, U+2029.
6. **Build-Tag Parity & Tree Shaking:**
   - Keep shared portable logic in untagged `*.go` files; isolate platform code strictly to `*_wasm.go` (`//go:build js && wasm`) and `*_native.go` (`//go:build !js || !wasm`).
   - Exported APIs MUST match identically across native and `js/wasm` (except explicitly Wasm-only escape hatches like `ElRef.JS()` and `Event.Raw()`).
   - Unimported optional packages (`parallel`, `anim`, `web/*`) MUST add 0 bytes to client `.wasm`.
   - Dev-only instrumentation (`internal/devhook`, `devtools`) MUST compile to 0 bytes unless `-tags fwdev` is set.

---

## 3. Performance Mandate: Vanilla-JS-Relative Ceiling & Decisive React 19.2.4 Wins

Performance is a first-class architectural invariant, measured honestly against a **Vanilla JS reference ceiling** and fair `React.memo` React 19.2.4 in real Chromium:

1. **Zero-Allocation Hot Paths:**
   - Avoid per-update heap allocations, closures in inner loops, `fmt.Sprintf`, and unnecessary interface boxing in `rx`, `h`, `css`, and `app`.
   - Use intrusive linked nodes / versioned dependency edges in `rx` (O(1) unlink, zero map churn on steady-state reads).
   - Use `strconv.AppendInt` / `strconv.AppendFloat` and pooled `strings.Builder` buffers where appropriate.
2. **Minimize JS/Wasm Boundary Crossings (`syscall/js`):**
   - Cache hot JS globals (`document`, `window`, `Object`, `Array`, `Uint8Array`, `Promise`) and bound prototype methods once per Wasm runtime instance.
   - **Initial & Bulk Mount Fast Path:** Serialize static subtrees and bulk `h.For` inserts in Go (`strings.Builder`, HTML-escaped + URL-sanitized) with baked `data-fw-ev` / `data-fw-s` slot attributes and mount via **1** `<template>.innerHTML` call (Blink C++ HTML parser) + **1** `appendChild(tpl.content)` — with a pure-DOM `createElement` fallback when Trusted Types blocks `innerHTML`.
   - **Root Event Delegation:** Register at most **1** `js.FuncOf` per bubbling event type on `document` — **never** allocate a `js.FuncOf` per row or button!
   - **Atomic Slot Updates:** Bound text (`node.Set("nodeValue", s)`), bound class toggles (`classList.Call("toggle", cls, on)`), and bound attributes mutate 1 cached `js.Value` directly with zero VDOM diffing.
   - **Bulk Clear & LIS Reorder:** Clear empty `h.For` containers via single `parent.Set("textContent", "")` + `Owner.Dispose()`; reorder keyed lists via Longest Increasing Subsequence (LIS) minimal `insertBefore` moves.
3. **Never Optimize Blind:**
   - Write Go `testing.B` microbenchmarks (`b.Loop()` / `b.ReportAllocs()`) for `rx`, `css`, `router`, `h`, and SSR.
   - Validate end-to-end client performance in **real Playwright Chromium** against Vanilla JS and fair `React.memo` React 19.2.4 across every scenario (warm-up + repeated median/p95).
4. **Benchmark Governance, Vanilla-Relative Targets & Anti-Reward-Hacking:**
   - **Bulk Mount / First-Paint Subset:** Target **`<= 1.5×` Vanilla JS ceiling** (closing the gap to native JS on first paint & route transitions; Blink layout bounds Vanilla itself to ~`1.26×` over React on `krause-create-1k`, so Vanilla-relative ratios are the physically sound metric).
   - **Fine-Grained Updates & Keyed Mutations:** Target **`<= 1.2×` Vanilla JS ceiling** and decisively beat fair `React.memo` React 19.2.4.
   - **Anti-Reward-Hacking:** Runtime optimization subagents MUST NOT edit `bench/vs-react/*` (edit only framework packages); benchmark harness changes require an independent owner and review.
   - **Integrity Checks:** Always run the **Vanilla JS reference ceiling** alongside React 19.2.4 and `GoWebFrameWerks` (`FW`), enforce **DOM FNV-1a checksum parity** across all three implementations, treat `< 0.85×` Vanilla (`SANITY_WARN`) as an immediate benchmark-fairness audit trigger, and never mix native Go `ns/op` microbenchmarks with Chromium Wasm `ms` timings.

---

## 4. Package Map & Ownership Boundaries

```
github.com/monstercameron/GoWebFrameWerks/
├── AGENTS.md              # This engineering & agent guide
├── spec.md                # Canonical v1.0 technical specification
├── go.mod                 # Zero external dependencies (go 1.25.0 stdlib floor)
├── internal/
│   ├── errcode/           # Canonical FW-* error/panic registry
│   ├── devhook/           # Zero-cost !fwdev stubs; SignalRegistry + causal ring under fwdev
│   └── view/              # Sealed internal UI descriptor types (shared by h, css, head, anim, app)
├── sanitize/              # Zero-reflect URL, attr, and allowlist HTML sanitizer
├── rx/                    # Fine-grained reactivity (New, Untracked(), WatchSync, Effect, KeyedList, Resource, Action)
├── h/                     # Unified typed HTML/SVG builders, events (Click/Submit/On*), text (T), bindings, control flow
├── css/                   # 7-layer @layer typed CSS, 64-bit hashes, CSSOM runtime
├── router/                # Flattened Go 1.22+ ServeMux matcher, router.From(ctx), layouts, guards, loaders, History/Hash
├── rpc/                   # Zero-codegen typed Query/Action/Stream, rpc.WithMiddleware, CSRF, SWR cache
├── parallel/              # Native goroutines (!wasm) + same-binary Web Worker pool (js/wasm)
├── app/                   # App wiring (New/Mount), SSR, Streaming SSR, HTTP handler, pure-Go Wasm DOM & hydration
├── head/                  # Reactive & SSR <head> directives (Title, Meta, Canonical, JSON-LD)
├── a11y/                  # UseID, FocusTrap, Announce, SkipLink
├── validate/              # Typed Schema[T] + Form[T] + ApplyRPCError
├── anim/                  # SpringSignal, Presence, 4-phase WAAPI ForFLIP, MotionPreference
├── i18n/  flags/  virtual/  devtools/
├── web/                   # Browser suite (cache, storage, storage/idb, pwa, realtime, observers, device, graphics, crypto, intl, workers, interop)
├── testkit/               # Headless full-stack test harness, SSR/hydration round-trip, mocks, leak checks
├── tools/gowasmexec/      # Shell-free go test -exec runner for GOOS=js GOARCH=wasm
├── cmd/fw/                # Separate go.mod CLI: dev, mcp, build, release, export, test, vet, size, doctor, check
└── bench/vs-react/        # Real Chromium Playwright benchmark harness vs. React 19.2.4
```

---

## 5. Testing, Verification & Agent Workflow Rules

1. **Mandatory Local Checks Before Finishing Any Task:**
   - `go vet ./...`
   - `go test -count=1 ./...` (and `go test -race -count=1 ./...` on race-supported platforms; on `windows/arm64` use `-count=1` + `testing/synctest` + `pprof.Lookup("goroutineleak")`)
   - `GOOS=js GOARCH=wasm go vet ./...` and `GOOS=js GOARCH=wasm go build ./...`
   - `go run ./scripts/ci release-check` (version strings, error-code registry, scaffolds and the GitHub Pages site against `VERSION`), plus `fw vet` and `fw doclint` built from `cmd/fw`.
   - Verify zero banned imports (`reflect`, `net/http`, `fmt`, `regexp`) in core Wasm packages.
2. **Test Quality Standards (Google Go Testing Best Practices):**
   - Prefer **table-driven tests** with descriptive subtest names (`t.Run(tc.name, ...)`).
   - Call `t.Helper()` in all test helpers; use `t.Cleanup(...)` for deterministic teardown.
   - Test failure messages follow `"got %v, want %v"` (Google Go Style convention: `got` before `want`).
   - Never use `time.Sleep` in unit tests — use `testing/synctest`, `FakeClock`, or explicit channels.
   - Include edge cases: nil/stale `*rx.Track`, diamond dependencies, zombie-child `If` disposal, duplicate keys, XSS payloads (`javascript:`, `on*`, `</script>`), malformed inputs, and leak assertions.
3. **Multi-Agent Coordination Rules:**
   - **Strict file ownership:** Never modify files outside your assigned package(s) without explicit coordinator approval.
   - **Follow `spec.md` exact signatures:** Check `spec.md` and `internal/view/view.go` before defining exported symbols so sibling packages integrate cleanly without glue hacks.
   - **Leave the tree greener than you found it:** Every task ends with all relevant native + `js/wasm` builds and tests passing with zero warnings.
4. **GitHub Issue Follow-Through (Mandatory Rule):**
   - When a fix for a GitHub issue lands on `main`, add a comment to that issue naming the pull request or commit and the release that contains it, with the tests that prove the fix.
   - Close the issue in the same step when nothing in it is left. When part of it is still open, leave it open and say in the comment exactly what remains.
   - Do this once the release's CI is green, never before the fix is on `main`. Security findings stay in private advisories and get no public comment.

---

## 6. Strict Semantic Versioning (SemVer 2.0.0) & Devlog Discipline

`GoWebFrameWerks` strictly follows **Semantic Versioning 2.0.0** (`https://semver.org/`) and Go module version conventions, tracked in [VERSION](./VERSION):

1. **Every Commit MUST Be SemVer (Mandatory Rule):**
   - **Every commit on `main` MUST bump [VERSION](./VERSION)** monotonically according to SemVer 2.0.0 — never land an unversioned commit or reuse an existing `VERSION` across commits.
   - **Commit message format:** Prefix every commit subject with its exact SemVer version (e.g., `v0.2.0: ...` or `v0.2.1: ...`) and keep matching Git tags (`v<VERSION>` and `cmd/fw/v<VERSION>`) in sync on push.
   - **Version Format (`MAJOR.MINOR.PATCH[-PRERELEASE][+BUILD]`):**
     - **`PATCH` (`0.y.(z+1)` / `1.y.(z+1)`):** Backwards-compatible bug fixes, performance optimizations, security hardening, test/doc improvements, and internal refactors with **zero** exported API changes.
     - **`MINOR` (`0.(y+1).0` / `1.(y+1).0`):** Backwards-compatible new exported APIs, options, packages, CLI subcommands, or MCP tools (and while `< 1.0.0`, any intentional breaking exported API change). Never break an existing exported signature in a MINOR bump once `>= 1.0.0`.
       - **Struct fields follow Go's compatibility rule:** adding an exported field to an exported struct is a `MINOR` change, so option structs may grow. Framework structs are always built with keyed literals (`go vet`'s `composites` check flags unkeyed ones), so a new field cannot break callers. Removing, retyping or re-tagging a field, adding or changing an embedded field, or making a comparable struct incomparable (a new slice, map or func field) is breaking. Field order is ignored and unexported fields are not tracked. Exported interfaces stay strict: a new method is breaking. `go run ./scripts/ci apidiff` compares fields one by one.
     - **`MAJOR` (`(x+1).0.0`):** Any breaking change to exported Go APIs, `fw.json` schema, `__fw_boot` wire format, CLI exit codes/JSON envelopes, or canonical `FW-*` error codes (requires Go module path major suffix `/vN` for `N >= 2`).
   - **Never mutate a published version:** Once committed/tagged, a version string is immutable; fixes always increment forward.
   - **Single Source of Truth:** [VERSION](./VERSION) holds the exact current SemVer string (no leading `v` in file; Git tags use `v<VERSION>`). `cmd/fw` embeds/reads this version cleanly.
2. **Engineering Devlog ([DEVLOG.md](./notes/DEVLOG.md)):**
   - Record interesting engineering work chronologically under the active SemVer heading: architectural trade-offs, subtle bugs caught by fuzzing/Wasm tests, benchmark findings, and optimization wins with hard numbers.
3. **Every MAJOR and MINOR Bump MUST Update the GitHub Pages Site (Mandatory Rule):**
   - The site under `site/` (deployed to GitHub Pages by `.github/workflows/pages.yml` on every push to `main`) documents exactly one `MAJOR.MINOR` release line, and that line MUST be the one in [VERSION](./VERSION). A commit that bumps `MAJOR` or `MINOR` MUST, in the same commit, bring the site up to date. `PATCH` bumps need no site change.
   - **What "up to date" means:** (a) every demo, code sample and reference table on the site uses the API of the new release, with no removed or renamed symbol left in visible text; (b) `releaseSummary` and `releaseChanges` in `site/release.go` are rewritten to say what changed in the new line and how to move an application to it, with links to the migration guide and changelog; (c) the version strings in `site/static/index.html`, `site/static/boot.css` and `site/static/boot.js` name the new line; (d) only then are `siteVersion` and `siteReleaseNotesFor` in `site/release.go` set to the new `MAJOR.MINOR`. Never change the two constants without doing (a) to (c): they are the statement that the work was done.
   - **Enforced:** `go run ./scripts/ci release-check` fails when either constant or any static version string names another release line. It runs in the `Hygiene and Lint` job of CI and in the release workflow, so a `MAJOR` or `MINOR` bump with a stale site turns `main` red. Never weaken or skip this check to land a release.
   - **No stale versions in docs or on the site (every release):** text people read (`README.md`, `llms.txt`, `docs/`, `examples/**/README.md`, `site/` Go strings and `site/static`) must not name a release older than the current `MAJOR.MINOR` as if it were current. Update the mention, or mark a deliberately historical one `fw:history` on the same line (`<!-- fw:history -->` in Markdown/HTML, `// fw:history` in Go, `/* fw:history */` in CSS/JS); a marker on a Markdown heading covers its section. Changelogs, migration guides, release notes, `notes/DEVLOG.md` and `testdata/` are exempt. The site's benchmark figures must come from a build no older than the previous `MINOR` (`benchBuild` in `site/bench_data.go`). `go run ./scripts/ci release-check` runs this as `go run ./scripts/ci freshness`; prefer wording that needs no version (`go get ...@latest`) over a number that must be edited each release.
   - Coding agents are otherwise forbidden from editing `site/`; the agent or person who cuts a `MAJOR` or `MINOR` release owns this update. No bundle has a size limit: `size-report` and `wasm-examples` measure and report the site, the examples and `scale-demo` on every run, and no size fails the gate.

---

## 7. Repository Hygiene, Organization & Maintainability Rules

1. **Zero Clutter & Clean Tree:**
   - Never leave scratch files, `.tmp`, `.bak`, stray binaries (`.exe`, `.wasm`, `.test`), or debug dumps anywhere in the repository. Tests MUST use `t.TempDir()`.
   - Keep generated outputs confined to `dist/` or `.fw/` (runtime dev artifacts like `.fw/dev.json` and `.fw/dev.lock` are strictly ephemeral and never committed).
   - Never hard-code machine-specific absolute paths in source or test files; derive paths relative to module root or `t.TempDir()`.
2. **Cohesive File Structure & Naming:**
   - Organize packages into focused, cohesive files (~150–500 lines each): split overly large files (>800 lines) by clear responsibility, and avoid fragmented one-function micro-files.
   - Standardize platform/build-tag suffixes: `<name>.go` (portable), `<name>_wasm.go` (`//go:build js && wasm`), `<name>_native.go` (`//go:build !js || !wasm`), `<name>_fwdev.go` (`//go:build fwdev`), `<name>_prod.go` (`//go:build production`), `<name>_test.go`, `<name>_fuzz_test.go` (`//go:build !js || !wasm`).
   - Place shared internal plumbing exclusively under `internal/`; keep every root package's exported surface minimal, intentional, and documented.
3. **Import Order & Acyclic DAG Discipline:**
   - Group imports in 3 blank-line-separated blocks: (1) Go standard library, (2) `github.com/monstercameron/GoWebFrameWerks/...` module packages, (3) external packages (permitted ONLY in `cmd/fw` or isolated `ext/*` modules).
   - Strictly obey the one-way dependency DAG in [spec.md](./spec.md) §2.2. Never introduce circular dependencies or work around them with globals or `reflect`.
4. **Dead-Code & Artifact Sync Discipline:**
   - Delete unused helpers, stale stubs, and dead branches immediately; never leave commented-out code blocks.
   - Keep single-source artifacts synchronized: changes to `internal/errcode` MUST update `docs/error-codes.md`; public API or feature additions MUST align with `spec.md`, `VERSION`, and `DEVLOG.md`; a `MAJOR` or `MINOR` bump MUST update the GitHub Pages site (`site/`, see section 6).
   - Never commit secrets, bearer tokens, cookies, or local credentials anywhere in source, fixtures, or docs.
5. **Pre-Handoff Verification Gate:**
   - Before marking any task complete, confirm: `gofmt -l` is empty, `go vet` passes on native and `GOOS=js GOARCH=wasm`, tests pass with target coverage (`>= 85%` core, `>= 95%` security/parsers), and `go list -deps` contains zero banned Wasm imports.
