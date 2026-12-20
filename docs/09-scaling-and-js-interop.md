# 09 — Scaling Go/Wasm in Real Browsers & Third-Party JS Interop

Building a production browser application in Go WebAssembly requires understanding where Go's Wasm runtime excels, where the WebAssembly platform imposes hard physical constraints, and how to architect large datasets and third-party JavaScript widgets without giving up Strict CSP or 60 fps responsiveness.

This guide gives an honest engineering analysis of Go WebAssembly limits at scale, concrete mitigation patterns backed by GoWebFrameWerks primitives, the canonical Strict-CSP wrapper pattern for third-party JS widgets, and our `v1.x` API stability tiers.

---

## 1. Go WebAssembly Runtime Limits at Scale

GoWebFrameWerks deliberately avoids hiding WebAssembly trade-offs behind marketing claims. Four platform constraints matter as an application grows from a single-page demo into a multi-screen production product:

1. **Single binary & no dynamic code splitting**
2. **Monotonic Wasm linear memory (high-water mark never shrinks)**
3. **Single-threaded main-thread Go GC pauses**
4. **Bulk initial mount allocation cost vs. fine-grained reactive updates**

Each has a concrete, production-proven engineering mitigation.

---

### 1.1 Single Binary & No Code Splitting

Unlike JavaScript bundlers that emit ES module chunks for dynamic `import()`, standard Go (`GOOS=js GOARCH=wasm`) compiles your entire reachable dependency graph into **one monolithic `.wasm` binary**. You cannot lazy-load Go route handlers or packages at runtime.

- **Empirical baseline:** A minimal GoWebFrameWerks counter compiles to roughly **`3.8 MiB` raw** (**`~1.05 MiB` gzipped**; smaller after `fw release` runs 2-pass `wasm-opt` and Brotli q11 precompression). Adding `encoding/json`-backed `rpc` contracts, multiple complex screens, or third-party pure-Go parsers increases that single download proportionally. Always track bundle growth in CI with `fw size` and `fw check`.

#### Concrete Mitigation Strategies

1. **Multi-Binary Area Splitting (Recommended for Large Products):**
   Instead of compiling an entire multi-department product into one giant `app.wasm`, split independent product areas into separate Go `main` entrypoints that build distinct `.wasm` bundles served from separate URL prefixes:
   - Main application showcase or customer portal: `/docs/app.wasm`
   - Standalone heavy workbench (for example, a 100k-row data grid & worker lab): `/docs/scale/scale.wasm`
   - Admin, billing, or internal operator console: `/admin/admin.wasm`

   Standard full-page browser links (`<a href="/scale/">`) or first-class **`router.LazyBinary`** routes (`router.PrefetchBinary`, `router.WriteHandoff` / `router.ConsumeHandoff`, validated via `router.ValidateLazyBinaryURL`) give you **instant area-level code splitting**, preserve session handoff state without `encoding/json`, and force the browser to **reclaim 100% of the previous Wasm instance's linear memory** on transition (see [13 — Performance & Scaling Playbook](13-performance-and-scaling-playbook.md)).

2. **Offloading Heavy Engines to Separate Worker Binaries (`web/workers`):**
   Keep heavy, infrequently invoked engines — PDF generation, client-side SQLite/DuckDB, audio/image transcoding, syntax highlighters, or large binary parsers — completely out of your UI `.wasm`. Compile them as separate `worker.<hash>.wasm` (or JS worker) artifacts and spawn them on demand with `web/workers.Spawn`, passing payloads via zero-copy Transferable `Uint8Array` (`transfer=true`). When the job finishes, call `w.Terminate()` to reclaim the worker's entire linear memory immediately:

   ```go
   package exportpdf

   import (
   	"context"

   	"github.com/monstercameron/GoWebFrameWerks/web/workers"
   )

   // RenderPDF spawns a dedicated separate-binary worker on demand, transfers
   // the input payload zero-copy, waits for the rendered PDF bytes, and
   // terminates the worker so its Wasm linear memory is freed immediately.
   func RenderPDF(ctx context.Context, payload []byte) ([]byte, error) {
   	w, err := workers.Spawn(ctx, "/assets/pdf-worker.js", workers.Options{
   		Name: "pdf-engine",
   		Type: workers.TypeClassic,
   	})
   	if err != nil {
   		return nil, err
   	}
   	defer w.Terminate()

   	outCh := make(chan []byte, 1)
   	errCh := make(chan error, 1)

   	w.OnMessage(func(pdf []byte) {
   		select {
   		case outCh <- pdf:
   		default:
   		}
   	})
   	w.OnError(func(wErr error) {
   		select {
   		case errCh <- wErr:
   		default:
   		}
   	})

   	if err := w.Post(payload, true); err != nil {
   		return nil, err
   	}

   	select {
   	case pdf := <-outCh:
   		return pdf, nil
   	case wErr := <-errCh:
   		return nil, wErr
   	case <-ctx.Done():
   		return nil, ctx.Err()
   	}
   }
   ```

3. **Server-First Rendering & Partial Islands (`app.Island` — Shipped in `v1.1`):** <!-- fw:history -->
   Pair `app.New` with streaming SSR (`app.SSRStream`) and `app.WithPreWasmStreamSwap()` (see [04 — Routing, SSR & HTTP](04-routing-ssr-http.md)) so users receive semantic, styled HTML immediately on first byte while `app.wasm` downloads and compiles via `WebAssembly.instantiateStreaming` in the background. Serve precompressed `.br`/`.gz`/`.zst` binaries with immutable cache headers (`Cache-Control: public, max-age=31536000, immutable`) so repeat visits pay zero network download cost.

   For mostly static SSR pages that only need interactive client hydration in bounded regions, **Partial Islands (`app.Island`)** shipped in `v1.1`: wrap SSR content with `app.Island(name, trigger, props, ssrContent)`, register client mounts in `*app.IslandRegistry`, and call `app.MountIslands(ctx, reg)` instead of mounting the entire document. `app.Mount` blocks until the app is disposed, so call `app.MountIslands` before `app.Mount` (or from a `WithOnMount` hook), never on the line after it. Four built-in triggers control when each island hydrates: <!-- fw:history -->
   - `app.IslandLoad`: hydrates immediately once `MountIslands` runs after Wasm boots.
   - `app.IslandVisible`: hydrates lazily via `IntersectionObserver` when scrolled into view.
   - `app.IslandIdle`: hydrates during browser idle time via `requestIdleCallback` (with a timeout fallback).
   - `app.IslandInteraction`: hydrates on the first `pointerdown`, `focusin`, `keydown`, or `click` inside the island.

   Static HTML outside `app.Island` boundaries incurs zero Wasm mount/hydration work, and server helpers (`app.RenderIslandSSR`, `app.DiscoverIslands`) support SSR island rendering and discovery alongside multi-binary `router.LazyBinary` splitting.

---

### 1.2 Wasm Linear Memory Never Shrinks (High-Water Mark)

By WebAssembly specification, `WebAssembly.Memory.grow` is strictly monotonic: linear memory can expand in `64 KiB` pages, **never shrink**.

When Go's garbage collector frees unreachable objects, those spans return to Go's internal allocator for reuse — **not** to the browser OS allocator. The tab retains the **peak high-water mark** of linear memory until the user navigates to a new document or a Web Worker is terminated.

- **Concrete failure mode:** Decoding a massive API response or constructing a **2M-node pointer-heavy Go object graph** on the UI thread can expand Wasm linear memory to **`~192 MB`**. Even if you discard that graph 50 ms later, the tab remains pinned at `~192 MB` for the rest of the session. On memory-constrained mobile browsers (especially iOS WebKit / Safari tabs), a single unguarded allocation spike triggers OS tab eviction (Jetsam).
- **Mitigations:**
  - Never materialize full unpaginated server responses into main-thread Go structs. Paginate or stream via `rpc.Stream` / `rpc/grpcws`.
  - Run transient bulk parsing, CSV/JSON ingestion, or export jobs inside a short-lived `web/workers` worker so `w.Terminate()` returns the peak linear memory to the browser immediately.
  - Keep persistent large datasets inside a dedicated `parallel` Web Worker or browser IndexedDB (`web/storage/idb`), keeping the main UI Wasm instance's high-water mark small and predictable.

---

### 1.3 Main-Thread GC Pauses & Pointer-Free Data Architecture

Standard Go `js/wasm` runs the Go scheduler and mark-sweep garbage collector on the browser's single main UI thread.

- **Small, flat UI heaps (`< 8–16 MB` live pointers):** GC mark and sweep work completes in **`~2–4 ms`**, comfortably within a `16.67 ms` (60 fps) frame budget.
- **Large live pointer graphs (`40–175 MB` of pointer-rich structs, maps, and `[]string` slices):** Go's GC must scan every live pointer during the mark phase. On a single browser thread, mark assists and STW boundaries routinely spike to **`20+ ms`**, causing visible scroll jank, dropped animations, and sluggish typing.

#### Pattern A: Keep Datasets in `parallel` Workers or `web/storage/idb` as Flat Pointer-Free Buffers

The single highest-leverage scaling pattern in GoWebFrameWerks is **separating data ownership from view ownership**:

1. **Store the full dataset off the UI thread** — either inside a `parallel` Web Worker or persisted on disk in IndexedDB (`web/storage/idb`, see [06 — Browser Platform, Motion & i18n](06-browser-platform-motion-i18n.md)).
2. **Use flat, pointer-free `[]byte` buffers or packed value slices** (fixed-width structs containing only scalars like `uint32`, `int64`, `float64`, `[32]byte`, or offset/length indices into a single contiguous `[]byte` arena). Go's GC marks pointer-free (`noscan`) spans in **O(1)** time — scanning 100,000 packed rows takes microseconds instead of tens of milliseconds.
3. **Ship only the visible viewport window** (for example, 40–80 rows matching the current filter, sort, and scroll offset) back to the main UI thread over **zero-copy `parallel.Bytes` Transferables** (which transfer the underlying `ArrayBuffer` across the worker boundary without cloning and clear caller ownership).

```go
package scaling

import (
	"context"
	"encoding/binary"
	"math"
	"runtime"

	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

// PackedRow is a 32-byte pointer-free value record stored in worker memory.
// Because it contains zero Go pointers, Go's GC skips scanning the entire slice.
type PackedRow struct {
	ID        uint64
	Timestamp int64
	Price     float64
	Volume    uint32
	Flags     uint32
}

const packedRowBytes = 32

// WindowReq is a compact binary query sent from UI -> Worker.
// Layout: [offset uint32 LE][limit uint32 LE][minFlags uint32 LE].
type WindowReq [12]byte

// PackWindow encodes only the visible rows [offset : offset+limit] into a
// zero-copy Transferable parallel.Bytes buffer to ship back to the UI thread.
func PackWindow(rows []PackedRow, offset, limit int) parallel.Bytes {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(rows) || limit <= 0 {
		return nil
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	count := end - offset
	buf := make(parallel.Bytes, 4+count*packedRowBytes)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(count))

	pos := 4
	for i := offset; i < end; i++ {
		r := rows[i]
		binary.LittleEndian.PutUint64(buf[pos:pos+8], r.ID)
		binary.LittleEndian.PutUint64(buf[pos+8:pos+16], uint64(r.Timestamp))
		binary.LittleEndian.PutUint64(buf[pos+16:pos+24], math.Float64bits(r.Price))
		binary.LittleEndian.PutUint32(buf[pos+24:pos+28], r.Volume)
		binary.LittleEndian.PutUint32(buf[pos+28:pos+32], r.Flags)
		pos += packedRowBytes
	}
	return buf
}

// RegisterWindowTask registers a worker-side query task that transfers only the
// visible window over parallel.Bytes, keeping 100k+ rows off the UI GC heap.
func RegisterWindowTask(reg *parallel.Registry, dataset []PackedRow) *parallel.TaskDef[parallel.Bytes, parallel.Bytes] {
	return parallel.Define[parallel.Bytes, parallel.Bytes](
		reg,
		"grid.window",
		func(ctx context.Context, req parallel.Bytes) (parallel.Bytes, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if len(req) < 8 {
				return nil, nil
			}
			offset := int(binary.LittleEndian.Uint32(req[0:4]))
			limit := int(binary.LittleEndian.Uint32(req[4:8]))
			return PackWindow(dataset, offset, limit), nil
		},
	)
}

// HeapSnapshot reports lightweight runtime heap telemetry without importing
// runtime/debug (which transitively links fmt and reflect into js/wasm).
type HeapSnapshot struct {
	HeapAllocBytes uint64
	HeapSysBytes   uint64
	HeapObjects    uint64
	NumGC          uint32
	LastPauseNs    uint64
}

// ReadHeapSnapshot captures current Go/Wasm heap metrics for budget monitoring.
func ReadHeapSnapshot() HeapSnapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	var lastPause uint64
	if ms.NumGC > 0 {
		lastPause = ms.PauseNs[(ms.NumGC+255)%256]
	}
	return HeapSnapshot{
		HeapAllocBytes: ms.HeapAlloc,
		HeapSysBytes:   ms.HeapSys,
		HeapObjects:    ms.HeapObjects,
		NumGC:          ms.NumGC,
		LastPauseNs:    lastPause,
	}
}
```

#### Pattern B: Explicit Client Heap Budgets & `GOGC` / `debug.SetMemoryLimit` Tuning

Set explicit per-surface client heap budgets and enforce them during load testing:

| Target Surface | Recommended Live UI Heap Budget | Linear Memory High-Water Ceiling |
| --- | --- | --- |
| Mobile-first web app (Safari/iOS) | `<= 8 MiB` `HeapAlloc` | `<= 48 MiB` `HeapSys` |
| Desktop SaaS dashboard | `<= 16 MiB` `HeapAlloc` | `<= 96 MiB` `HeapSys` |
| Heavy data workbench (with `parallel` workers) | `<= 16 MiB` UI + bounded worker pool | `<= 64 MiB` UI + worker budget |

- **Zero-bloat telemetry:** `runtime.ReadMemStats` lives in package `runtime` and adds **zero** `fmt` or `reflect` imports to `js/wasm`. Sample it on a slow timer (e.g., every 10 seconds in staging/dev) to watch `HeapAlloc`, `HeapObjects`, and `PauseNs`.
- **Tuning `GOGC` and memory limits:**
  - Prefer passing `GOGC` and `GOMEMLIMIT` through the Wasm `Go` instance environment (`go.env = { GOGC: "100", GOMEMLIMIT: "48MiB" }`) in your host loader script — this tunes Go's GC with **zero** extra `.wasm` bytes.
  - Lowering `GOGC` (for example, `50`–`80`) reduces linear-memory high-water expansion at the cost of more frequent, shorter GC cycles. Raising `GOGC` (for example, `150`–`200`) trades higher linear memory for fewer GC pauses during animation bursts.
  - Setting a soft memory limit via `GOMEMLIMIT` or `debug.SetMemoryLimit` (from `runtime/debug`) helps prevent runaway linear-memory growth before mobile tab eviction. Note that importing `runtime/debug` directly in a client `.wasm` binary transitively links `fmt` and `reflect`; measure the delta with `fw size` and prefer `go.env` when minimizing `.wasm` footprint matters most.

---

### 1.4 Bulk Mount vs. Fine-Grained Updates

Our real-Chromium benchmark suite in [08 — Examples & Benchmarks](08-examples-and-benchmarks.md) (governed by [BENCHMARK_GOVERNANCE.md](../bench/vs-react/BENCHMARK_GOVERNANCE.md)) makes an important distinction transparent:

- **Fine-grained updates & keyed mutations match Vanilla JS:** Once mounted, signal updates bypass virtual-DOM diffing completely and mutate cached DOM handles directly (`krause-swap-rows`: `2.9 ms` vs `41.4 ms` fair `React.memo` React 19.2.4 = `14.28x`; `krause-select-row`: `11.3 ms` vs `10.9 ms` Vanilla = `1.04x`; `krause-update-10th`: `11.2 ms` vs `11.6 ms` Vanilla = `0.97x`).
- **Bulk initial mounts require deliberate architecture:** Mounting 1,000+ keyed rows at once (`krause-create-1k`: `53.4 ms` vs `39.7 ms` Vanilla / `47.0 ms` React; `0.99x` vs React / `1.66x` vs Vanilla across the 7-scenario Mount Subset) allocates per-row reactive owners, bindings, and descriptors inside Wasm linear memory.

Design your UI around three rules so users never feel bulk-mount overhead:

1. **Always virtualize long collections with `virtual.List`:**
   For any list or table exceeding ~100–200 items, use `virtual.List` (package `virtual`) instead of mounting all rows into `h.For`. `virtual.List` mounts only the visible viewport window plus `Overscan` (typically 25–50 rows total) and repositions the window via strict-CSP-safe `css.BindPx` custom properties:

   ```go
   package tableview

   import (
   	"context"

   	"github.com/monstercameron/GoWebFrameWerks/h"
   	"github.com/monstercameron/GoWebFrameWerks/rx"
   	"github.com/monstercameron/GoWebFrameWerks/virtual"
   )

   type Row struct {
   	ID    int
   	Label string
   }

   func VirtualTable(ctx context.Context, rows *rx.KeyedList[int, Row]) h.Node {
   	return virtual.List(
   		ctx,
   		rows,
   		virtual.Options{
   			ItemHeight:     36,
   			Overscan:       6,
   			ViewportHeight: 540,
   		},
   		func(_ context.Context, item rx.Read[Row], _ rx.Read[int]) h.Node {
   			return h.Div(
   				h.Text(func(t *rx.Track) string {
   					return item.Get(t).Label
   				}),
   			)
   		},
   	)
   }
   ```

2. **Preserve hot tabs and detail views with `router.KeepAlive()`:**
   When users switch between tabs or sibling entity IDs (`/workspace/{id}`), register the route with `router.KeepAlive()` (and `router.RevalidateOnQuery(...)` when query filters change) so GoWebFrameWerks updates the route's reactive signals in place instead of disposing and remounting the entire DOM subtree:

   ```go
   package routes

   import (
   	"context"

   	"github.com/monstercameron/GoWebFrameWerks/h"
   	"github.com/monstercameron/GoWebFrameWerks/router"
   	"github.com/monstercameron/GoWebFrameWerks/rx"
   )

   func RegisterRoutes(mux *router.Mux) {
   	mux.Handle(
   		"/workspace/{id}",
   		func(ctx context.Context, _ *router.Context) h.Node {
   			rc := router.From(ctx)
   			idSig := rx.At(rc.PathValue, "id")
   			return h.Section(
   				h.H2(h.T("Workspace")),
   				h.P(h.Text(func(t *rx.Track) string {
   					return "Active ID: " + idSig(t)
   				})),
   			)
   		},
   		router.KeepAlive(),
   		router.RevalidateOnQuery("tab", "sort"),
   	)
   }
   ```

3. **Keep static markup flat:**
   Avoid wrapping every static label or table cell in unnecessary reactive closures. Static nodes built with `h.T("...")` and constant `css.Style` classes serialize into the bulk HTML fast path with zero per-node reactive owners.

---

### 1.5 No Silent Worker Fallbacks (Observability & Static Hosting Reality)

A common WebAssembly pitfall is assuming `parallel.Pool` is executing across multiple CPU cores when a misconfigured loader, restrictive CSP `worker-src`, or test environment silently forced it onto main-thread goroutines.

GoWebFrameWerks makes pool execution mode **explicitly observable** on `*parallel.Pool`:

| Method / Signal | Purpose |
| --- | --- |
| `pool.WorkerCount()` | Returns the active/configured worker count for the pool. |
| `pool.IsUsingWebWorkers()` | Returns `true` when `js/wasm` is dispatching onto real browser Web Workers; `false` when running in main-thread goroutine fallback mode. |
| `pool.FallbackReason()` | Returns a human-readable explanation when `IsUsingWebWorkers()` is `false` (for example, missing `window.__FW_LOADER__`, unavailable `Worker` constructor, or blocked worker script), or `""` when Web Workers are active. |
| `FW-PARALLEL-FALLBACK` | Canonical diagnostic code registered in `internal/errcode/errcode.go` (see [error-codes.md](error-codes.md)) emitted as a dev-mode warning whenever a `js/wasm` pool falls back to main-thread goroutines. |

Surface these diagnostics directly in your app's status bar or telemetry panel:

```go
package statusbar

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

func WorkerStatusBadge(pool *parallel.Pool) h.Node {
	if pool == nil {
		return h.Span(h.T("Workers: unconfigured"))
	}
	if pool.IsUsingWebWorkers() {
		return h.Span(h.T("Web Workers active: " + strconv.Itoa(pool.WorkerCount())))
	}
	reason := pool.FallbackReason()
	if reason == "" {
		reason = "main-thread goroutine fallback"
	}
	return h.Span(h.T("Fallback mode (" + reason + ")"))
}
```

#### Static Hosting & `COOP`/`COEP` Clarification

A frequent misconception is that WebAssembly Web Workers require `Cross-Origin-Opener-Policy` (`COOP`) and `Cross-Origin-Embedder-Policy` (`COEP`) headers. **They do not.**

- **Plain same-binary Web Workers (`parallel.Pool`, `parallel.Define`, `parallel.Map`, `parallel.Bytes` Transferables, `parallel.SyncList`) work on plain static hosting — including GitHub Pages, S3/CloudFront, and Netlify — with ZERO `COOP`/`COEP` headers.** As long as the page boots through the GoWebFrameWerks loader (`window.__FW_LOADER__`) and your CSP allows `worker-src 'self'`, `parallel.Pool` transfers the already-compiled `WebAssembly.Module` into same-origin Web Workers with zero extra `.wasm` downloads.
- **Cross-origin isolation (`app.WithCrossOriginIsolation(...)`) is ONLY required for `parallel.SharedRing`**, because browsers gate `SharedArrayBuffer` behind `self.crossOriginIsolated === true`. Without those headers, `parallel.NewSharedRing` fails cleanly with `FW-PARALLEL-COI-REQUIRED`, while all other `parallel` primitives continue running multi-core normally.

See [examples/10-parallel-workers/ui/app.go](../examples/10-parallel-workers/ui/app.go) and [05 — RPC, gRPC-WS & Multi-Core Parallelism](05-rpc-grpcws-parallel.md) for the complete multi-core worker workbench.

---

## 2. Canonical Strict-CSP Pattern for Third-Party JS Widgets

Production apps routinely embed mature JavaScript libraries — charts (uPlot, ECharts, Chart.js), interactive maps (MapLibre GL, Leaflet), date pickers, or rich-text editors (CodeMirror, ProseMirror).

GoWebFrameWerks integrates these libraries cleanly **without weakening Strict CSP** (`zero eval`, `zero new Function`, `zero unsafe-inline`, `zero FW-SEC-CSP-VIOLATION` events) and **without breaking SSR or native `go test`**. For most widgets, start with the first-class **`web/interop`** package (`interop.Widget[P]`, `interop.ScriptPolicy`, `interop.LoadScript`, `interop.WithScriptLoader`, `interop.SetMockGlobal`), which automates Strict-CSP script allowlist validation, `h.OnMount` initialization, `rx.WatchSync` prop pushing, and one-shot `rx.OnCleanup` teardown; the low-level manual pattern below shows the exact primitives `web/interop` builds on.

### The 5 Rules of Strict-CSP JS Widget Interop

1. **Serve the JS library from `'self'` (same origin):**
   Bundle or vendor the third-party `.js` and `.css` files as static assets under your own origin so your CSP stays locked at `script-src 'self' 'wasm-unsafe-eval' 'nonce-<n>'` and `style-src 'self' 'nonce-<n>'`. Load the script via a standard `<script defer src="/assets/vendor-chart.min.js">` tag in your `app.WithDocument(...)` shell (or load it dynamically via same-origin module script) — never inject inline `<script>` or `eval` strings.
2. **Isolate `syscall/js` behind build tags:**
   Keep the component shell in a portable `.go` file; place the `syscall/js` mount adapter in `*_wasm.go` (`//go:build js && wasm`) and a safe no-op stub in `*_native.go` (`//go:build !js || !wasm`). This preserves full SSR, `testkit`, and `go test` parity.
3. **Mount into a dedicated empty host container via `h.Ref` + `h.OnMount`:**
   Never mix GoWebFrameWerks reactive children inside the DOM node mutated by a third-party JS library. Give the widget its own empty `h.Div(...)` bound with `h.Ref(&hostRef)` and `h.OnMount(func(mCtx context.Context, el *h.ElRef) { ... })`. Inside `h.OnMount`, `el.JS()` (on `js/wasm`) returns the real mounted DOM `js.Value` after initial render or SSR hydration completes.
4. **Push reactive updates via `rx.WatchSync` and route callbacks safely with `app.Go`:**
   - Inside `h.OnMount`, call `rx.WatchSync(mCtx, func(t *rx.Track) { ... })` to push Go signal changes imperatively into the JS widget (`widget.Call("setSeries", ...)`).
   - When the JS widget invokes a `js.FuncOf` callback (for example, clicking a chart bar or selecting a map marker), update local Go signals immediately (`selectedIdx.Set(idx)`), and dispatch any async follow-up work (RPC calls, IndexedDB writes, or `parallel.TaskDef.Run`) inside **`app.Go(mCtx, func(gCtx context.Context) { ... })`** so you never block the synchronous JS event tick (`FW-APP-BLOCKING-HANDLER`).
5. **Tear down deterministically in `rx.OnCleanup`:**
   Register a cleanup callback with `rx.OnCleanup(mCtx, func() { ... })` that unsubscribes JS listeners, calls `widget.Call("destroy")` (or `dispose` / `remove`), and calls `fn.Release()` on **every** `js.Func` you allocated. When the component or route unmounts, `mCtx`'s `rx.Owner` disposes synchronously with zero leaked closures and zero detached DOM subtrees (`FW-CONC-LEAK`).

### Complete Portable + `js/wasm` Widget Wrapper Example

#### 1. Portable Component Shell (`chart_widget.go`)

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
package chartwidget

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	widgetCardStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Px(8)),
		css.Padding(css.Px(16)),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Px(8)),
	)
	chartHostStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(260)),
	)
)

// ChartProps configures a Strict-CSP third-party JS chart wrapped in Go.
type ChartProps struct {
	Series     rx.Read[[]float64]
	Selected   *rx.Signal[int]
	OnDrillIn  func(ctx context.Context, pointIndex int)
}

// ChartWidget renders a portable container that stays empty during SSR and
// mounts the same-origin JS widget on js/wasm post-mount/post-hydration.
func ChartWidget(ctx context.Context, props ChartProps) h.Node {
	var hostRef h.ElRef
	zoom := rx.New(1)

	return h.Section(
		widgetCardStyle,
		h.Div(
			h.Span(h.T("Live Telemetry Chart")),
			h.Button(
				h.Type("button"),
				h.Click(func() {
					zoom.Update(func(cur int) int {
						if cur >= 4 {
							return 1
						}
						return cur + 1
					})
				}),
				h.Text(func(t *rx.Track) string {
					return "Zoom: " + strconv.Itoa(zoom.Get(t)) + "x"
				}),
			),
		),
		// Dedicated empty host node owned exclusively by the third-party JS widget.
		h.Div(
			chartHostStyle,
			h.Ref(&hostRef),
			h.OnMount(func(mCtx context.Context, el *h.ElRef) {
				mountVendorChart(mCtx, el, props, zoom)
			}),
		),
		h.P(h.Text(func(t *rx.Track) string {
			idx := props.Selected.Get(t)
			if idx < 0 {
				return "Click any chart point to inspect."
			}
			return "Selected point index: " + strconv.Itoa(idx)
		})),
	)
}
```

#### 2. Native / SSR No-Op Adapter (`chart_widget_native.go`, `//go:build !js || !wasm`)

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
package chartwidget

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func mountVendorChart(_ context.Context, _ *h.ElRef, _ ChartProps, _ *rx.Signal[int]) {
	// Intentional no-op on native SSR and headless Go unit tests.
}
```

#### 3. Strict-CSP Browser Adapter (`chart_widget_wasm.go`, `//go:build js && wasm`)

<!-- docsnippets:skip fragment continues from the previous section (types and values declared there) -->

```go
package chartwidget

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func mountVendorChart(mCtx context.Context, el *h.ElRef, props ChartProps, zoom *rx.Signal[int]) {
	domEl, ok := el.JS()
	if !ok || domEl.IsUndefined() || domEl.IsNull() {
		return
	}

	// VendorChart is loaded from same-origin /assets/vendor-chart.min.js ('self').
	ctor := js.Global().Get("VendorChart")
	if ctor.IsUndefined() || ctor.IsNull() {
		return
	}

	// Route JS widget events back into Go signals without blocking the JS tick.
	onPointSelect := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || mCtx.Err() != nil {
			return nil
		}
		idx := args[0].Int()
		if props.Selected != nil {
			props.Selected.Set(idx)
		}
		if props.OnDrillIn != nil {
			// Offload any async RPC/IDB/worker work out of the synchronous JS event tick.
			app.Go(mCtx, func(gCtx context.Context) {
				props.OnDrillIn(gCtx, idx)
			})
		}
		return nil
	})

	opts := js.Global().Get("Object").New()
	opts.Set("onSelect", onPointSelect)
	opts.Set("initialZoom", zoom.Get(rx.Untracked()))

	widget := ctor.New(domEl, opts)

	// Push reactive Go signal updates imperatively into the JS widget.
	rx.WatchSync(mCtx, func(t *rx.Track) {
		pts := props.Series.Get(t)
		z := zoom.Get(t)

		jsArr := js.Global().Get("Float64Array").New(len(pts))
		for i, v := range pts {
			jsArr.SetIndex(i, v)
		}
		widget.Call("setData", jsArr, z)
	})

	// Deterministic zero-leak teardown when mCtx's rx.Owner disposes.
	rx.OnCleanup(mCtx, func() {
		if !widget.IsUndefined() && !widget.IsNull() {
			widget.Call("setOnSelect", js.Null())
			widget.Call("destroy")
		}
		onPointSelect.Release()
	})
}
```

#### Wiring a Standalone Client App (`cmd/chartdemo/main_wasm.go`, `//go:build js && wasm`)

For standalone widget showcases or micro-apps, `app.Mount` boots the component directly without manual router boilerplate:

<!-- docsnippets:skip placeholder module path for a multi-package sample, not compiled -->

```go
package main

import (
	"context"

	"example.com/myapp/chartwidget"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func main() {
	_ = app.Mount("#app", func(ctx context.Context) h.Node {
		series := rx.NewEqual(
			[]float64{12.5, 18.2, 16.0, 24.8, 29.1},
			func(a, b []float64) bool { return false },
		)
		selected := rx.New(-1)
		return chartwidget.ChartWidget(ctx, chartwidget.ChartProps{
			Series:   series,
			Selected: selected,
		})
	})
}
```

And on full-stack apps using `rpc`, apply cross-cutting auth, rate-limiting, or telemetry cleanly via `rpc.WithMiddleware` when wiring `app.New`:

```go
package server

import (
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func NewServerApp(mux *router.Mux, reg *rpc.Registry, mw rpc.Middleware) *app.App {
	a := app.New(mux, app.WithRPC(reg))
	rpc.WithMiddleware(a, mw)
	return a
}
```

> **Quick Checklist for Wrapping Any JS Library:**
> - Never use `h.RawHTML` with `<script>` tags or `on*` attributes (`FW-SEC-UNSAFE-ATTR`).
> - Never pass `rx.Effect` state writes that SSR needs on first paint (`FW-VET-EFFECT-SSR`); use `h.OnMount` + `rx.WatchSync` for post-mount imperative DOM/JS bridges.
> - Always call `.Release()` on every `js.Func` inside `rx.OnCleanup(mCtx, ...)` and verify 1,000 mount/unmount cycles leak 0 owners or callbacks.

---

## 3. API Evolution & `v1.x` Stability Tiers

GoWebFrameWerks follows strict **Semantic Versioning 2.0.0** (see [AGENTS.md](../AGENTS.md) §6, [COMPATIBILITY.md](../COMPATIBILITY.md), and [VERSION](../VERSION)):

- **During `v1.x`:** Frozen Tier-1 exported APIs maintain strict backwards compatibility across `MINOR` releases, verified automatically by `scripts/ci apidiff` (11 packages / 1,586 symbols). Additive `MINOR` features ship cleanly while `PATCH` releases remain strictly backwards-compatible bug fixes, security hardening, and performance optimizations.
- **Canonical single-name API surface:** Canonical short names (`rx.New`, `rx.Untracked()`, `rx.WatchSync`, `rx.Effect`, `h.T`, `h.Click`, `h.Submit`, `router.From(ctx)`, `rpc.WithMiddleware`, `app.Mount`, `app.New`) are the standard surface across all documentation and examples; the old `v1.0` spellings were removed in `v1.6.0` (see [api-naming.md](./api-naming.md)). <!-- fw:history -->

### Package Stability Tiers

Not every subsystem matures at the same speed. Use this matrix when planning upgrades and wrapper boundaries in production repositories:

| Tier | Packages | Stability Expectation in `v1.x` |
| --- | --- | --- |
| **Tier 1 — Frozen SemVer `v1.x` Core** | `rx`, `h`, `css`, `router`, `app`, `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit` | Core reactivity (`Signal`, `Memo`, `Store`, `KeyedList`), sealed HTML/SVG builders, 7-layer typed CSS, ServeMux-precedence routing, SSR/hydration/`Island`, typed RPC, A11y widgets, and XSS/URL/HTML sanitization. Backwards-compatible across `v1.x`; AST-enforced by `scripts/ci apidiff`. |
| **Tier 2 — Active `v1.x` Companions & Tooling** | `rpc/grpcws`, `parallel`, `web/*`, `anim`, `virtual`, `i18n`, `flags`, `auth`, `db`, `sim`, `replay`, `devtools`, `editors/vscode`, `cmd/fw` | Production-tested and fuzz/E2E-verified, with additive capabilities (such as `app.Island`, `auth/`, `db/`, `sim/`, `editors/vscode/`) expanding across `v1.x` minor releases while avoiding gratuitous churn. |

### Auditing Upgrades with `apidiff`

Before bumping GoWebFrameWerks across `v1.x` minor tags, run Go's official **`apidiff`** tool (or `go run ./scripts/ci apidiff`) to list every incompatible and compatible exported symbol change across the packages your module imports:

```bash
# Install Go's official apidiff tool
go install golang.org/x/exp/cmd/apidiff@latest

# Export the public API snapshot at your current tag and target tag
git worktree add ../fw-old <old-tag>
git worktree add ../fw-new <new-tag>

(cd ../fw-old && apidiff -w ../old.api ./rx ./h ./css ./router ./app ./rpc ./sanitize ./validate ./head ./a11y ./testkit)
(cd ../fw-new && apidiff -w ../new.api ./rx ./h ./css ./router ./app ./rpc ./sanitize ./validate ./head ./a11y ./testkit)

# Inspect exact incompatible and compatible API deltas
apidiff -incompatible ../old.api ../new.api

# Clean up temporary worktrees
git worktree remove ../fw-old
git worktree remove ../fw-new
```

After updating your module version, run your full verification gate (`fw vet`, `fw check`, `go test -count=1 ./...`, and a `GOOS=js GOARCH=wasm go build ./...`) to catch any remaining build-tag or AST issues before shipping.

---

**Previous:** [&larr; 08 — Examples &amp; Benchmarks](08-examples-and-benchmarks.md) &middot; **Next:** [10 — End-to-End Full-Stack Tutorial &rarr;](10-end-to-end-tutorial.md) &middot; **Up:** [Documentation Index](README.md)
