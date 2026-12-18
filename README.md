# GoWebFrameWerks

**GoWebFrameWerks** is a pure-Go, CSR-first full-stack web framework engineered for **Solid.js-style fine-grained atomic reactivity**, **strict-CSP pure-Go `syscall/js` DOM execution**, **compile-checked 7-layer typed CSS**, **stdlib-aligned routing**, **zero-codegen typed RPC**, **true multi-core browser parallelism via same-binary Web Workers**, and **LLM-first DevX & MCP tooling**.

- **Technical Specification:** [spec.md](./spec.md)
- **Engineering & Google Go Style Guide:** [AGENTS.md](./AGENTS.md)
- **LLM Quick Reference:** [llms.txt](./llms.txt)
- **Canonical Error Codes:** [docs/error-codes.md](./docs/error-codes.md)

## Core Architecture

- **`rx`** — Explicit `*rx.Track` fine-grained reactivity, zero global scheduler state, synchronous intrusive `Owner` tree, versioned 2-phase push–pull scheduler, `KeyedList`, `Resource`, `Action`, and scoped `Provide`/`Use`.
- **`h`** — Sealed `...h.Item` typed HTML/SVG builders, zero `any`, zero `fmt`/`reflect`, default URL/attribute XSS sanitization (`sanitize`), IME-safe controlled bindings, and fine-grained control flow (`If`, `Switch`, `For`, `Await`, `Suspense`, `ErrorBoundary`, `Portal`).
- **`css`** — Deterministic 7-layer `@layer` cascade with 64-bit rule hashes, `css.Style`, `css.When`, strict-CSP `css.BindPx`/`BindPercent`/`BindProp`, and auditable escape hatches.
- **`router`** — Flattened Go 1.22+ `net/http.ServeMux`-precedence matcher, orthogonal `Layout` and `Prefix`, guards, blocking `Loaded`/`LoadedPage` loaders, `KeepAlive`, and History/Hash modes.
- **`rpc`** — Explicit `*rpc.Registry`, `POST`-default `Query`/`Action`/`Stream`, unified HTTP + SSR in-process middleware, CSRF protection, `MaxBytesReader`, sanitized 5xx errors, and client query cache/SWR/dedup.
- **`parallel`** — Native OS-thread goroutines on `!wasm` and self-spawning same-binary `WebAssembly.Module` Web Worker pools on `js/wasm` (0 extra `.wasm` downloads, `parallel.Bytes` Transferable, optional `SharedRing` under `COOP`/`COEP`).
- **`app`** — Pure-Go `syscall/js` DOM runtime with root event delegation, hierarchical scoped SSR + streaming SSR + hydration, strict CSP, and crash containment.
- **`web/*` & `anim`** — Complete zero-cost-when-unused browser suite (`cache`, `storage`, `storage/idb`, `pwa`, `realtime`, `observers`, `device`, `graphics`, `crypto`, `intl`, `workers`) and GPU-composited `SpringSignal`, `Presence`, and 4-phase WAAPI `ForFLIP`.
- **`testkit` & `cmd/fw`** — Headless full-stack test harness, shell-free `gowasmexec`, in-process live reload with 3-step `.wasm` hot swap, hardened loopback MCP CRUD control plane, and 6-layer `.wasm` size-crushing & precompression pipeline.

## Quick Verification

```powershell
go vet ./...
go test -count=1 ./...
$env:GOOS='js'; $env:GOARCH='wasm'; go build ./...
```
