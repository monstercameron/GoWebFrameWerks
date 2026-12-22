# 18 — Troubleshooting & Diagnostics

Symptom-indexed fixes for common GoWebFrameWerks build, hydration, storage, interop, and runtime issues. For the full structured error code list, see [error-codes.md](error-codes.md).

---

## Quick Symptom Index

| Symptom / Error | Likely Root Cause | Fast Fix |
| --- | --- | --- |
| Blank page / `WebAssembly.instantiateStreaming` fails | Wrong `.wasm` MIME type, stale `wasm_exec.js`, or double-compressed `.wasm.br` | Serve `.wasm` as `application/wasm` and keep `wasm_exec.js` matched to the Go toolchain (`fw release` / `fw export`). |
| Crash or empty storage in Safari Private / sandboxed `<iframe>` | `window.localStorage` / `window.indexedDB` getter throws `SecurityError` | Use `idb.OpenWithFallback`, `storage.LocalSignal`, and `interop.SafeGet` (never raw `js.Global().Get("localStorage")`). |
| Compiler error passing `"text"` or `[]h.Item` to `h.Div(...)` | `h.Div` expects `h.Item`, not raw `string` or `[]h.Item` (bare `css.Rule` works directly in `v1.1+`) | Wrap text in `h.T("...")` and bundle `[]h.Item` with `h.Group(...)`; upgrade to `v1.1+` (or wrap in `css.Style(...)` on `v1.0.x`) for bare `css.Rule`. | <!-- fw:history -->
| `FW-VET-EFFECT-SSR` / state missing on SSR | Writing SSR-visible state inside `rx.Effect` (skipped on SSR) | Use `rx.NewMemo` for derived values or `rx.WatchSync` for SSR+client sync; keep `rx.Effect` for client-only effects. |
| `FW-HYDRATE-MISMATCH` / `FW-HYDRATE-VERSION-SKEW` | Missing `h.Tbody` in `h.Table`, client-only initial branch, or stale `.wasm` | Wrap rows in `h.Tbody`, avoid browser-only branches on mount, and check `testkit.RoundTripHydrate`. |
| `FW-PARALLEL-COI-REQUIRED` | `parallel.NewSharedRing` called without `COOP`/`COEP` headers | Enable `app.WithCrossOriginIsolation()` or fall back to Transferable `parallel.Bytes`. |
| `FW-APP-BLOCKING-HANDLER` | Synchronous RPC or Promise await inside `h.Click` / `h.Submit` | Move async work to `rx.Action` (`act.Submit`) or `app.Go(ctx, ...)`. |
| Missing Go symbols in Chrome DevTools stack trace | Stripped production `.wasm` (`-ldflags="-s -w"` + `wasm-opt`) | Use `fw dev` (`-tags fwdev`) locally, or run `fw symbolicate` with your saved `.sym.json`. |
| An edit has no effect under `fw dev` | The build fails, so the last good build keeps serving | Read the error on the terminal running `fw dev`. For a full disk or a missing `TMPDIR`, fix the machine and save a file again. `watch-error` means the system refused to watch a directory; on Linux raise `fs.inotify.max_user_watches`. |
| Blank page under `fw dev` with precompressed HTML (`ERR_CONTENT_DECODING_FAILED`) | Older `fw dev` added its meta tags to a `Content-Encoding: br` or `gzip` page | Upgrade `fw`. The dev proxy asks the app for identity on page requests and decodes gzip or br before it adds the tags; a coding it cannot read is passed through unchanged. |

---

## 1. Blank Page / Wasm Failed to Instantiate

1. **Wrong MIME type:** Verify `curl -I https://your-host/_fw/assets/app.<hash>.wasm` returns `Content-Type: application/wasm`. Browsers reject `application/octet-stream` in `WebAssembly.instantiateStreaming`.
2. **Mismatched `wasm_exec.js`:** Copy `wasm_exec.js` from the **exact** Go version (`$(go env GOROOT)/lib/wasm/wasm_exec.js` or `fw release`) that compiled `app.wasm`. Mixing Go 1.24 `wasm_exec.js` with a Go 1.25+ `.wasm` fails at boot.
3. **Missing `Content-Encoding` on `.wasm.br`:** If serving precompressed `.wasm.br`, ensure the response includes `Content-Encoding: br` and `Content-Type: application/wasm` (never serve compressed bytes as raw `.wasm`).
4. **Missing `#app` root (`FW-HYDRATE-MISSING-ROOT`):** Ensure `app.Mount("#app", ...)` matches an element present in the DOM.

---

## 2. Blocked Storage in Sandboxed Iframes & Private Mode

In Safari Private Browsing or sandboxed `<iframe sandbox="allow-scripts">` environments, simply reading `window.localStorage` or `window.indexedDB` throws a DOM `SecurityError` that panics naive `syscall/js` calls.

- **Use `interop.SafeGet` / `interop.SafeSet`:** Both wrap `Reflect.get` / `Reflect.set` in a safe JS boundary and return a Go `error` instead of panicking.
- **Use `idb.OpenWithFallback`:** Automatically catches `SecurityError`, `ErrBlocked`, and `ErrUnavailable`, falling back to an in-memory store (`degraded == true`) while still surfacing genuine migration bugs.
- **Use `storage.LocalSignal` and `storage.NewDraft`:** Preserve in-memory reactive state and expose storage errors via `.Err(t)`.
- **Test before shipping:** Simulate blocked storage deterministically in unit tests with `testkit.BlockStorage(ctx)` or `mt.SetStorageBlocked(true)`.

---

## 3. Common Go Compiler Errors in GWFW

| Compiler Error | Cause | Fix |
| --- | --- | --- |
| `cannot use "hello" (untyped string constant) as h.Item` | Raw string passed to `h.P("hello")` | Wrap text in `h.T("hello")` (or `h.Int(n)`). |
| `cannot use css.Bg("#fff") (value of type css.Rule) as h.Item` | Pre-`v1.1` build (`v1.0.x`) where `css.Rule` did not yet embed `view.StyleItem` (`h.Item`) | **Fixed in `v1.1.0+`:** `css.Rule` directly implements `h.Item` and merges identically to `css.Style(...)`, so bare `css.Rule` works inline in `h.Div(...)`. On `v1.0.x`, wrap in `css.Style(css.Bg("#fff"))` or upgrade to `v1.1+`. | <!-- fw:history -->
| `cannot use items (type []h.Item) as h.Item` | Mixing slice spread `items...` with individual `h.Item` arguments | Wrap slices with `h.Group(items...)`. |
| `sig.Get undefined` / `cannot use sig.Get as rx.Read[T]` | Passing a `func(*rx.Track) T` getter where `rx.Read[T]` is expected, or vice versa | Accept `rx.Getter[T]` for read-only reactive props; pass `sig` directly when `rx.Read[T]` (`.Get` + `.Peek`) is needed. |

---

## 4. `rx.Effect` vs. `rx.WatchSync` During SSR

`rx.Effect` is **client-only** and intentionally **never executes during SSR** (`FW-VET-EFFECT-SSR`).

- **Wrong:** Computing initial SSR-visible state or syncing a filtered `rx.KeyedList` inside `rx.Effect` — the server renders empty/stale HTML and the client immediately diverges (`FW-HYDRATE-MISMATCH`).
- **Right:** Use `rx.NewMemo(ctx, ...)` for derived values and `rx.WatchSync(ctx, ...)` for synchronous derived list/state updates that must agree on both SSR and client. Reserve `rx.Effect` for timers, focus, `window` listeners, and browser-only side effects.

---

## 5. Hydration Mismatch Fallback & Debugging

When SSR HTML diverges from the client's initial render (`FW-HYDRATE-MISMATCH`) or the SSR build hash differs from the loaded `.wasm` (`FW-HYDRATE-VERSION-SKEW`), GoWebFrameWerks logs the mismatch and **falls back cleanly to a fresh CSR mount** so users are never stranded on a broken page.

To find and eliminate mismatches:
1. Run `fw vet` — catches missing `h.Tbody` inside `h.Table` (`FW-VET-TABLE-TBODY`, browsers inject an implicit `<tbody>` that breaks DOM walking).
2. Avoid reading browser-only globals (`window.innerWidth`, `Date.now()`) during initial render; read them inside `h.OnMount` or `rx.Effect`.
3. Add a headless round-trip test using `testkit.RoundTripHydrate` (and verify fallback with `testkit.RoundTripHydrateMismatch`). An app that has no server HTML cannot mismatch: test it with `env.MountApp()`.

---

## 6. `parallel.SharedRing` Requires `COOP`/`COEP`

`parallel.NewSharedRing(cap)` uses `SharedArrayBuffer` and `Atomics`, which browsers gate behind cross-origin isolation (`window.crossOriginIsolated === true`). Without `Cross-Origin-Opener-Policy: same-origin` and `Cross-Origin-Embedder-Policy: require-corp` (or `credentialless`), `NewSharedRing` returns `FW-PARALLEL-COI-REQUIRED`.

- **Server fix:** Enable `app.WithCrossOriginIsolation(app.COEPRequireCorp)` in `a.Handler(...)` or add the headers in your reverse proxy ([17 — Deployment Guide](17-deployment-guide.md)).
- **Static-host fallback:** Standard `parallel.Pool` + Transferable `parallel.Bytes` do **not** require `COOP`/`COEP`. Guard `SharedRing` creation with `errors.Is(err, parallel.ErrCOIRequired)` and fall back to `parallel.Bytes`.

---

## 7. Chrome DevTools Wasm Debugging Limits

- **Go source breakpoints and Go locals do not work in Chrome for standard Go builds.** Standard Go writes no DWARF for `js/wasm`, so the C/C++ DevTools Support (DWARF) extension has nothing to load. Do not install it expecting `.go` breakpoints from a standard Go build. Checked with Go 1.27.3: a dev build (`GOOS=js GOARCH=wasm go build -tags fwdev ./client`) contains only the `go:buildid`, `producers` and `name` custom sections. A TinyGo build does write DWARF, but `-tags fwdev` does not compile under TinyGo 0.45.0 and `fw dev` never uses TinyGo; see [14 — Chrome DevTools Wasm Debugging Limits](14-devtools-and-debugging.md#chrome-devtools-wasm-debugging-limits).
- **What works in Chrome:** Go function names in Wasm frames and stacks (from the `name` section, kept in dev builds), and pausing on Wasm instructions.
- **`--fast-no-dwarf` does not strip names.** `fw build --fast-no-dwarf` adds `-ldflags=-w`, which on `js/wasm` leaves the `name` section in place. Production `-ldflags="-s -w"` removes it, so production panics show `wasm-function[N]` indices; use `fw symbolicate` on those (see [14 — Chrome DevTools, Replay & Debugging Guide](14-devtools-and-debugging.md)).
- **Source-level debugging:** reproduce the bug in a `testkit` test or from a `replay` recording, then step through it natively with Delve: `fw debug test ./path/to/pkg -run TestName` (see [the debugging guide](14-devtools-and-debugging.md)).
- **Recommended primary workflow:** `fw dev` (`-tags fwdev` + `devtools.Install`), Chrome Performance `GoWebFrameWerks` custom tracks, `window.__FW_DEVTOOLS__`, headless `testkit` + `go test -race`, and `fw symbolicate --sym dist/app.<hash>.sym.json --stack crash.txt` for production panics.

---

## 8. `fw vet` Diagnostic Code Quick Reference

Run `fw vet` (or `fw vet --json`) to check all 11 static AST rules:

| Code | Severity | Meaning & Fix |
| --- | --- | --- |
| `FW-VET-GLOBAL-SIGNAL` | Error | Package-level mutable `rx.New`/`NewMemo` leaks across SSR requests; move into component or `rx.Provide`. |
| `FW-VET-EFFECT-SSR` | Warning | `rx.Effect` mutates state skipped by SSR; use `rx.NewMemo` or `rx.WatchSync`. |
| `FW-VET-TABLE-TBODY` | Warning | `h.Table` missing explicit `h.Tbody`; add `h.Tbody(...)` to prevent hydration mismatch. |
| `FW-VET-BANNED-WASM-IMPORT` | Error | Core Wasm package imports heavy stdlib (`fmt`, `reflect`, `regexp`, `net/http`, `encoding/json/v2`, `html/template`, `log/slog`, `database/sql`). |
| `FW-VET-PARALLEL-CLOSURE` | Error | `parallel.Define` closure captures mutable outer variable; pass all inputs via task `In` payload. |
| `FW-VET-INIT-DOM` | Error | DOM/JS global access inside `init()`; move into `h.OnMount` or `app.WithOnMount`. |
| `FW-VET-UNSAFE-URL` | Warning | Audited `h.UnsafeURL` call; prefer `sanitize.URL` or `h.Href`/`h.Src`. |
| `FW-VET-RAW-CSS` | Warning | Audited `css.RawDecl` / `css.UnsafeExternalClass`; prefer typed `css.*` builders. |
| `FW-VET-TW-CLASS` | Error | Invalid or unknown utility token in a `tw.Class` / `tw.ClassWhen` / `tw.Parse` / `tw.ValidateClassList` argument. Checked for string literals, `+` of literals, same-file constants and once-assigned locals. |
| `FW-VET-TW-DYNAMIC` | Info | A `tw.*` class list could not be resolved statically (parameter, reassigned variable, constant from another file); unknown utilities panic in development builds and are dropped in production. Informational only: never fails `fw vet`; not reported by `fw build`. |
| `FW-VET-BLOCKING-HANDLER` | Warning | Potential blocking call inside synchronous DOM event handler; offload to `rx.Action` or `app.Go`. |
| `FW-VET-GET-NIL` | Error | `sig.Get(nil)` called; pass reactive `t *rx.Track`, `rx.Untracked()`, or call `sig.Peek()`. |
| `FW-VET-DEVTOOLS-TEST` | Error | A `_test.go` file outside the `devtools` package calls `devtools.Break` or `devtools.Probe`. Test helpers run in every test and can pause a test run; keep the calls in the code under test. |
| `FW-VET-UNTRACKED-BINDING` | Warning | A `func(t *rx.Track)` binding reads only with `.Peek()`/`.Peek(k)`/`.PeekAt`/`.PeekLen`/`.PeekAll`/`.Get(rx.Untracked())` and never uses `t`, so it never updates; read with `.Get(t)`. |
| `FW-VET-MENU-TRIGGER-ID` | Warning | An `h.ID` is set on the same element as a menu `Trigger()`; the trigger sets its own id, so the application id is dropped and `aria-labelledby` points at a missing element. Pass the id as `a11y.MenuOptions.TriggerID` instead. |

---

**Previous:** [&larr; 17 — Deployment Guide](17-deployment-guide.md) &middot; **Up:** [Documentation Index](README.md)
