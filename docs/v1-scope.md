# GoWebFrameWerks `v1.0.0` Scope Statement <!-- fw:history -->

This document defines the exact API freeze boundary, stability tiers, non-goals, and automated compatibility enforcement for **GoWebFrameWerks `v1.0.0`**. See [COMPATIBILITY.md](../COMPATIBILITY.md) for SemVer deprecation rules, Go toolchain floors, and browser support, and [spec.md](../spec.md) for normative specifications.

---

## 1. Frozen Core (`v1.0.0` Stable — SemVer 2.0.0 Guaranteed)

Breaking changes to exported symbols, signatures, wire schemas (`__fw_boot` v1), or canonical `FW-*` error codes in these packages are **forbidden** within `v1.x` and require a `v2.0.0` major module path bump (`/v2`):

### Tier-1 Primary Core (Snapshot-Checked by `scripts/ci apidiff`)
- **`rx`** — Fine-grained reactivity (`New`, `NewEqual`, `NewMemo`, `NewMemoEqual`, `WatchSync`, `Effect`, `Batch`, `Untracked`, `OnCleanup`, `KeyedList`, `Selector`, `Resource`, `Action`, `Provide`/`Use`/`MustUse`, `Owner`).
- **`h`** — Sealed `...h.Item` HTML/SVG builders, 46 DOM event helpers (`Click`, `Submit`, `On`, `OnInput`, `OnKeyDown`, etc.), controlled form bindings, `ElRef`/`OnMount`, XSS-safe URL/attribute guards, and fine-grained control flow (`If`/`IfElse`/`Unless`/`Maybe`/`Switch`/`For`/`ForSlice`/`Await`/`Suspense`/`ErrorBoundary`/`Portal`).
- **`css`** — 7-layer `@layer` typed CSS engine, 64-bit rule hashing, `Style`, `When`, Strict-CSP `BindPx`/`BindPercent`/`BindProp`, `Reset`/`RootVars`/`Theme`/`FontFace`/`ImportLayered`/`Keyframes`, and `ValidateCSSValue`/`EscapeCSS`.
- **`router`** — Flattened Go 1.22+ `net/http.ServeMux`-aligned `Mux`, `Layout`, `Prefix`, guards, `SafeLocalRedirect`, `Page`/`Loaded`/`LoadedPage`, `KeepAlive`, `Link`, History/Hash modes. *(Note: `router.LazyBinary` multi-binary handoff is marked Provisional in `v1.0.0`.)*
- **`app`** — `New`, `Mount`, `MountContext`, `Handler`, `RenderToString`, `RenderToStream`, O(N) hydration, Strict CSP, `EscapeBootJSON`, rolling-deploy asset fallback, `NewServer`/`ListenAndServe`, `Go`, and crash containment.

### Core Support Packages (Stable in `v1.0.0`)
- **`rpc`** — Zero-codegen typed `Registry`, `Query`, `Action`, `Stream`, `Handle`, `WithMiddleware`, CSRF, `MaxBytesReader`, `StatusError`, `Upload`, and SWR query cache.
- **`sanitize`** — Zero-dependency URL protocol sanitizer (`URL`, `Srcset`), blocked-attribute guard (`IsBlockedAttr`), and strict safe-subset HTML allowlist sanitizer (`HTML`, `SafeHTML`, `TrustedHTML`).
- **`validate`** — Shared client/server `Schema[T]`, `Form[T]`, and `ApplyRPCError`.
- **`head`** — Deepest-wins document `<head>` directives (`Title`, `TitleTemplate`, `BindTitle`, `Meta`, `Property`, `Canonical`, `JSONLD`).
- **`a11y`** — Deterministic `UseID`, `FocusTrap`, `Announce`, `SkipLink`, and headless ARIA widgets (`Dialog`, `Menu`, `Combobox`, `Tabs`, `Tooltip`).
- **`testkit`** — Headless full-stack `TestDOM`, SSR/hydration round-trip verifiers, fake clock, RPC/parallel fakes, leak assertions, and SolidJS/React conformance harnesses.

---

## 2. Provisional / Experimental Packages (`v1.0.0` Shipped, May Evolve)

These packages ship production-tested in `v1.0.0` with full native and `js/wasm` test coverage, but their exported APIs remain **Provisional** during `v1.0.x` so ergonomics can be refined based on real-world feedback before freezing in `v1.1+`:

- **`css/tw`** — Tailwind-compatible utility parser and typed rule catalog over `css.Style` / `css.When`.
- **`parallel`** — Native goroutine + same-binary `WebAssembly.Module` Web Worker pool, `Transferable` `Bytes`, `Map`, `SyncList`, and `COOP`/`COEP` `SharedRing`.
- **`rpc/grpcws`** — Zero-`reflect` multiplexed gRPC over RFC 6455 WebSockets and HTTP/2 upstream proxy.
- **`web/*`** — Portable browser platform suite (`cache`, `storage`, `storage/idb`, `pwa`, `realtime`, `observers`, `device`, `graphics`, `crypto`, `intl`, `workers`, `interop`).
- **`router.LazyBinary`** — Multi-binary route handoff and prefetch API inside `router`.
- **`anim`** — `SpringSignal`, `Presence`, 4-phase WAAPI `ForFLIP`, and `MotionPreference`.
- **`virtual`** — Windowed list virtualization (`virtual.List`).
- **`i18n`** — Reactive CLDR localization, pluralization, and RTL support.
- **`flags`** — Deterministic feature flags and experiments.
- **`devtools`** — Zero-prod-byte (`-tags fwdev`) Chrome DevTools integration.
- **`replay`** — Deterministic `.fwreplay.json` session recording, replay, and Go regression test generation.
- **`cmd/fw`** — Standalone CLI (`new`, `dev`, `mcp`, `build`, `release`, `export`, `test`, `vet`, `size`, `buildreport`, `reprobuild`, `doctor`, `import`, `doclint`, `check`, `symbolicate`) in its own `cmd/fw/go.mod`.

---

## 3. Explicitly Out of `v1.0.0` Scope (Post-1.0 Roadmap)

The following items are **not shipped** and **not promised** in `v1.0.0` (see [spec.md §14](../spec.md)):

- Isolated extension modules: `ext/sqlite`, `ext/desktop`, `ext/otel`.
- Standalone editor/browser extensions: VS Code extension (`vscode-fw`) and browser DevTools extension (`devtools-extension`).
- HTML partial-islands 0 KB Wasm hydration mode (use streaming SSR + multi-binary area splitting + `router.LazyBinary` in `v1.0.0`).
- Tier-2 TinyGo compilation CI verification (standard Go `1.25+` `GOOS=js GOARCH=wasm` is the sole CI-verified compiler in `v1.0.0`).
- Sub-15 ms 1,000-row hydration and `<= 1.5x` Vanilla bulk mount targets (tracked as non-breaking internal runtime optimizations for `v1.x`).

---

## 4. Automated API Freeze Enforcement (`scripts/ci apidiff`)

GoWebFrameWerks prevents silent breaking changes on Tier-1 core packages via `go run ./scripts/ci apidiff` ([scripts/ci/v1_gates.go](../scripts/ci/v1_gates.go)):

```bash
# Refresh the frozen Tier-1 exported API snapshot (maintainers only, minor/major releases)
go run ./scripts/ci apidiff --write --packages=./rx,./h,./css,./router,./app --snapshot=docs/api-v1-snapshot.json

# Verify zero removed symbols or incompatible signature changes in CI
go run ./scripts/ci apidiff --packages=./rx,./h,./css,./router,./app --snapshot=docs/api-v1-snapshot.json
```

`scripts/ci apidiff` parses the Go AST of every Tier-1 package (preserving build-tag-specific exports), compares every exported type, constant, variable, function, and method signature against the recorded snapshot, and fails CI immediately if any frozen symbol is deleted or has its signature altered incompatibly. Purely additive exported symbols are permitted in `v1.x` minor releases after updating the snapshot.
