# 13 — Performance & Scaling Playbook

This playbook distills hard-won rules from the standalone [Scaling Workbench](https://monstercameron.github.io/GoWebFrameWerks/scale/), V8/Chromium flamegraph profiling, 100k–4M row Stress Tracker testing, and the frozen-harness benchmark suite in [08 — Examples & Benchmarks](08-examples-and-benchmarks.md). For deep background on WebAssembly runtime limits and JS interop, pair this playbook with [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md).

---

## First Load vs. 30-Minute Session: Pick the Right Battlefield

Be honest about Go-on-Wasm's trade-off up front:

| Workload | First Cold Load (Uncached) | 30-Minute Interactive Session | Recommendation |
| --- | --- | --- | --- |
| **Marketing landing pages, blogs, content storefronts** | ~1.2 MiB gzipped Wasm download + compile (slower than small JS islands on cold mobile networks) | Minimal interaction | **Use static HTML / lightweight JS instead.** Do not ship a Go Wasm runtime for a brochure page. |
| **Admin consoles, internal tools, dashboards, editors, offline field apps** | Paid once (then `immutable` cached + instant streaming SSR shell) | **Flat 31–72 ms row interactions from 1,000 to 100,000 rows**, 22 rendered DOM rows via `virtual.List`, up to 4M records in memory, zero third-party state/sync libraries, strict CSP & single-language Go types from DB to DOM | **GoWebFrameWerks' core sweet spot.** |

---

## Rule 1: Separate Data Ownership from View Ownership

**Where data lives decides whether your app stays at 60 fps or stutters under GC pressure.**

| Data Tier | Where It Lives | Recommended Representation | Why |
| --- | --- | --- | --- |
| **Active UI view state** (filters, form inputs, visible viewport 30–100 rows) | Main UI thread (`rx.Signal`, `rx.Memo`, `rx.KeyedList`) | Small Go structs with minimal pointers | Keeps live UI heap `< 8–16 MiB`; fine-grained updates mutate cached DOM handles directly in `< 1–4 ms`. |
| **Large working datasets** (10k–1M rows, full-text search index, analytics tables) | Off-thread `parallel` Web Worker (`parallel.Pool`) or IndexedDB (`web/storage/idb`) | Packed, **pointer-free** value slices (`uint64`, `int64`, `float64`, `[N]byte`) or flat `[]byte` arenas | Go's GC marks pointer-free (`noscan`) spans in O(1); main-thread UI never stalls during filtering, sorting, or aggregation. |
| **Worker -> UI viewport transfer** | Cross-thread transfer boundary | Zero-copy `parallel.Bytes` (Transferable `ArrayBuffer`) or `parallel.SyncList` deltas | Transfers the visible window (40–80 rows) across threads without structured cloning or allocating 100k UI structs. |
| **Heavy infrequent engines** (PDF, SQLite, codecs) | Separate worker binary via `web/workers.Spawn` | Dedicated `.wasm` / JS worker terminated after job (`w.Terminate()`) | Keeps heavy packages out of your main `.wasm` and reclaims **100%** of peak worker linear memory on termination. |

Always verify real Web Worker execution at runtime with `pool.IsUsingWebWorkers()`, `pool.WorkerCount()`, and `pool.FallbackReason()` (dev builds warn `FW-PARALLEL-FALLBACK` if Web Workers are unavailable). Remember: plain same-binary `parallel` Web Workers require **zero** `COOP`/`COEP` headers — only `parallel.SharedRing` requires cross-origin isolation (`FW-PARALLEL-COI-REQUIRED`).

---

## Rule 2: Enforce Go Heap Budgets, `GOGC`/`GOMEMLIMIT` & Honest GC Telemetry

WebAssembly linear memory (`WebAssembly.Memory.grow`) is **strictly monotonic**: once grown by a transient allocation spike, the browser tab holds that high-water mark until document navigation or worker termination. Meanwhile, Go's GC runs on the browser's single main UI thread.

### Recommended Client Budgets

| Surface | Target Live `HeapAlloc` | Linear Memory Ceiling (`HeapSys` / `WasmLinearBytes`) | Main-Thread GC Pause Budget |
| --- | ---: | ---: | ---: |
| Mobile web / iOS Safari | `<= 8 MiB` | `<= 48 MiB` | `<= 4 ms` |
| Desktop SaaS app | `<= 16 MiB` | `<= 96 MiB` | `<= 6 ms` |
| Heavy data workbench (`parallel` workers) | `<= 16 MiB` UI | `<= 64 MiB` UI + bounded worker pool | `<= 6 ms` UI |

### Tuning GC Without Bloating `.wasm`

Pass `GOGC` and `GOMEMLIMIT` via the `Go` instance environment in your host loader script (`go.env = { GOGC: "80", GOMEMLIMIT: "48MiB" }`). This tunes GC aggressiveness and soft memory ceilings with **0 bytes** added to `app.wasm` (avoiding direct `runtime/debug` imports that pull in `fmt` and `reflect`).

- **Lower `GOGC` (`50`–`80`):** Tighter linear-memory high-water mark (ideal for mobile Safari tabs), more frequent shorter GC cycles.
- **Higher `GOGC` (`150`–`200`):** Fewer GC pauses during animation bursts, higher steady-state linear memory.

### Honest Main-Thread GC Wall Telemetry

Use `runtime.ReadMemStats` (zero `fmt`/`reflect` cost) or `devtools.Memory()` (under `-tags fwdev`) to measure actual main-thread heap allocation, object count, GC cycles, and pause duration:

```go
package perfguide

import "runtime"

type BudgetMetrics struct {
	HeapAllocBytes uint64
	HeapSysBytes   uint64
	HeapObjects    uint64
	NumGC          uint32
	LastGCPauseUs  uint64
}

func SampleBudgetMetrics() BudgetMetrics {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	var lastUs uint64
	if ms.NumGC > 0 {
		lastUs = ms.PauseNs[(ms.NumGC+255)%256] / 1000
	}
	return BudgetMetrics{
		HeapAllocBytes: ms.HeapAlloc,
		HeapSysBytes:   ms.HeapSys,
		HeapObjects:    ms.HeapObjects,
		NumGC:          ms.NumGC,
		LastGCPauseUs:  lastUs,
	}
}
```

Watch **both** `HeapObjects` (which drives mark time) and `HeapSysBytes` (which tracks monotonic Wasm linear-memory expansion). If `LastGCPauseUs` creeps above `6000` (6 ms), inspect pointer-rich slices and move raw datasets into `parallel` workers.

---

## Rule 3: Multi-Binary Route Splitting with `router.LazyBinary`

Standard Go compiles one `main` package into one `.wasm` binary. For large multi-area products (e.g., public marketing + customer workspace + 100k-row analytics workbench + admin console), split heavy areas into **separate `.wasm` entrypoints** and connect them cleanly with `router.LazyBinary`, `router.PrefetchBinary`, and `router.WriteHandoff` / `router.ConsumeHandoff`:

- **Zero bundle bloat:** Heavy workbench or admin packages never link into the primary `app.wasm`.
- **100% linear memory reclamation:** Full-document transition frees the previous Wasm instance's entire high-water linear memory.
- **Seamless session handoff (zero `encoding/json`):** `WriteHandoff` and `ConsumeHandoff` serialize key-value handoff state into `sessionStorage` using a deterministic length-prefixed codec so filters, active tab IDs, or drafts survive across binaries.
- **Open-redirect safe:** `EntryURL` and `WasmURL` are validated by `router.ValidateLazyBinaryURL` (`FW-SEC-UNSAFE-URL`).

```go
package perfguide

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func RegisterSplitWorkbenchRoute(mux *router.Mux) {
	mux.Handle("/scale", router.LazyBinary(router.LazyBinaryConfig{
		EntryURL:   "/scale/",
		WasmURL:    "/scale/scale.wasm",
		HandoffKey: "fw:handoff:scale",
		OnHandoff: func(_ context.Context, rc *router.Context) map[string]string {
			return map[string]string{
				"filter": rc.PeekQuery("q"),
				"sort":   rc.PeekQuery("sort"),
			}
		},
		Loading: func(_ context.Context, _ *router.Context) h.Node {
			return h.P(h.T("Opening Scaling Workbench..."))
		},
	}))
}

func PrefetchOnHover() h.Node {
	return h.A(
		h.Href("/scale/"),
		h.OnMouseEnter(func(_ h.Event) {
			// Idempotently injects <link rel="preload" as="fetch" crossorigin="anonymous">.
			_ = router.PrefetchBinary("/scale/scale.wasm")
		}),
		h.T("Launch Scaling Workbench"),
	)
}

func RestoreInScaleBinary(ctx context.Context) map[string]string {
	// Reads and deletes the one-shot handoff payload inside scale.wasm on boot.
	if state, ok := router.ConsumeHandoff(ctx, "fw:handoff:scale"); ok {
		return state
	}
	return nil
}
```

---

## Rule 4: Eliminate Bulk Mount Stalls (`virtual.List` & `router.KeepAlive`)

As documented honestly in [08 — Examples & Benchmarks](08-examples-and-benchmarks.md), once mounted, GoWebFrameWerks incremental updates average **`3.29x` faster than fair `React.memo` React 19.2.4** (and up to **`12.12x`** on keyed swaps; the previous release's CI run `51250310617`, attempt 1, whose regression gate failed on three scenarios; attempt 2 passed), while mounting 1,000+ unvirtualized keyed rows in one shot incurs per-row reactive owner and binding allocation overhead (`krause-create-1k`).

Apply three rules so users never hit bulk-mount latency:

1. **Virtualize any collection over ~100–200 items with `virtual.List`:** Mount only the visible viewport window plus `Overscan` (typically 25–50 DOM rows total), positioned with Strict-CSP `css.BindPx`. Scroll recalculation runs in nanoseconds with zero allocations.
2. **Preserve hot views with `router.KeepAlive()`:** Attach `router.KeepAlive()` (and `router.RevalidateOnQuery(...)`) to frequently toggled tabs, split-pane workspaces, and entity detail routes (`/items/{id}`). Navigating between IDs updates reactive signals in place instead of tearing down and remounting hundreds of DOM nodes.
3. **Keep static subtrees static:** Use `h.T("...")` and package-level `var myStyle = css.Style(...)` instead of allocating closures or `css.Style(...)` calls inside `h.For` row callbacks. Static subtrees hit the bulk fast-mount serializer with zero per-node reactive owners.
4. **Use `rx.NewSelector` for row highlights:** Avoid reading `selectedID.Get(t) == row.ID` inside every row (O(N) fan-out); `sel.IsSelected(t, row.ID)` notifies **only** the previously selected and newly selected rows in O(1).

---

## Rule 5: Binary Size Budgets & Preventing Accidental Stdlib Pulls

Every `js/wasm` binary starts with the Go runtime baseline (~3.5–3.8 MiB raw, ~1.0 MiB gzipped before `wasm-opt`/Brotli). Keep your app lean by enforcing automated size gates in CI.

### Reference Production Sizes (`scripts/ci size-report`)

CI measures raw production sizes (`GOOS=js GOARCH=wasm GOEXPERIMENT=nojsonv2 -tags production -trimpath -ldflags='-s -w'`) of three reference targets and reports them on every run. No size fails the build: `size-report` and `wasm-examples` are report-only, and the figures below are for comparison.

| Target | Purpose | Typical Transferred Size (`.gz` / `.br`) |
| --- | --- | --- |
| `examples/01-counter/client` | Minimal core (`rx`, `h`, `css`, `router`, `app`) | `~1.2 MiB` gzip (4.39 MiB raw; smaller with `wasm-opt` + Brotli q11) |
| `scale-demo` | Standalone 100k-row workbench (`parallel`, `virtual`, `web/*`) | `~1.6 MiB` gzip (6.14 MiB raw) |
| `site` | Full multi-demo showcase (all interactive demos + docs UI) | `~3.8 MiB` gzip (16.61 MiB raw) |

Run the exact CI size and per-package symbol attribution report locally:

```bash
# Repository CI size gate + per-package byte attribution:
go run ./scripts/ci size-report

# Project-level size analysis & budget check via fw CLI:
fw size --json
```

### Avoiding Accidental Heavy Imports

Importing any of the following in client `js/wasm` packages immediately adds hundreds of kilobytes (and is caught automatically by `fw vet` via `FW-VET-BANNED-WASM-IMPORT` in core packages):

- **`fmt` / `log/slog`:** Replace `fmt.Sprintf` with `strconv.Itoa`, `strconv.FormatFloat`, `strings.Builder`, `h.Int`, and `h.TextInt`.
- **`reflect` / `encoding/json`:** Use zero-reflection `validate.Schema[T]`, `storage.StorageCodec[T]`, `rpc/grpcws` struct/binary codecs, or `router.WriteHandoff` instead of pulling `encoding/json` into lightweight UI widgets. (Full-stack `rpc` uses `encoding/json` intentionally; keep `GOEXPERIMENT=nojsonv2` when targeting Go 1.27+ if you want to avoid linking both v1 and v2 JSON engines.)
- **`regexp` / `net/http` / `html/template` / `database/sql`:** Isolate server packages strictly behind `//go:build !js || !wasm`.
- **Precompressed delivery:** Always build production releases with `fw release` (which runs 2-pass `wasm-opt` and emits precompressed `.br`, `.gz`, and `.zst` variants) and serve `.wasm` with `Cache-Control: public, max-age=31536000, immutable` alongside streaming SSR (`app.SSRStream` + `app.WithPreWasmStreamSwap()`) so first paint is instant even on a cold cache.

---

## Rule 6: Optional Hardware SIMD (`GOEXPERIMENT=simd` / `fw build --simd`)

GoWebFrameWerks includes zero-dependency hardware-accelerated kernels in `internal/simdfast` (HTML text/attribute escaping, URL scanning, CSS validation, and bulk packed-array aggregation) that compile cleanly on both scalar and `GOEXPERIMENT=simd` toolchains (delivering **`2.6x–24.3x`** speedups on ARM64 NEON / x86-64 AVX2 server workloads and enabling Wasm SIMD128 acceleration where supported).

Enable SIMD builds cleanly via the CLI or `fw.json`:

```bash
# Build Wasm with SIMD enabled:
fw build --profile release --simd

# Server / native benchmarks with GOEXPERIMENT=simd:
GOEXPERIMENT=simd go test -bench=. -benchmem ./internal/simdfast ./sanitize ./css
```

Keep standard scalar builds as your default compatibility baseline and opt into `--simd` after verifying target browser/CPU requirements and measuring real end-to-end wins on your workload.

---

## Rule 7: High-Frequency Live Lists, Bulk IndexedDB Writes & Fatal-Exit Resilience (10k–1M+ Rows)

Stress-testing real applications from 1,000 to 4,000,000 rows under live 100–1,000 updates/sec surfaced six high-leverage rules that separate smooth 60 fps apps from main-thread stalls:

1. **Subscribe with `ContentVersion(t)` instead of `All(t)`:** Calling `list.All(t)` copies the entire slice on every mutation. At 50,000 rows and 100 updates/sec, copying the list adds ~111 ms of lag per cycle. Subscribe with `list.ContentVersion(t)` (both structural and in-place row edits) or `list.OrderVersion(t)` (structural order only) and read individual rows with `list.At(rx.Untracked(), i)` or `list.Peek(id)`.
2. **Never index with `PeekAll()[i]`:** `list.PeekAll()` allocates and copies every row in the collection. Use `list.At(rx.Untracked(), i)` (O(1), zero allocations) for random access or sampling.
3. **Throttle data-driven derived list rebuilds, keep user controls immediate:** When a 50,000-row filtered/sorted view reacts to live row mutations at 100 updates/sec, rebuilding the derived list synchronously inside one `WatchSync` will saturate the main thread. Trigger user-initiated filter/sort/search changes immediately, and coalesce background data-change rebuilds with `rx.Throttle` (e.g. 150 ms).
4. **Use `slices.SortStableFunc` instead of `sort.SliceStable` in Wasm:** `sort.SliceStable` uses a reflection-based `reflect.Swapper` that is ~20x slower in WebAssembly on large structs (and pulls `reflect` into your binary). Prefer generic `slices.SortStableFunc` (and for wide structs, sort a slice of indices or pointers).
5. **Batch IndexedDB writes with `idb.Collection.PutMany` / `DeleteMany`:** Calling `col.Put(item)` inside a 4,000-item loop enqueues 4,000 separate IndexedDB transactions. Use `col.PutMany(items)` or `col.DeleteMany(ids)` to persist the entire batch in **one** IndexedDB `WriteTx`, **one** reactive list update, and **one** cross-tab BroadcastChannel notification.
6. **Remember `app.Go` is concurrency, not parallelism — and handle fatal Wasm exits:** On `js/wasm`, `app.Go` runs goroutines cooperatively on the single browser main thread; a tight CPU loop inside `app.Go` still freezes input. Offload heavy compute to `parallel.Pool` Web Workers or yield between chunks with `web/scheduler` (`scheduler.Yield`). If the Wasm runtime ever exits unexpectedly (e.g., hitting the 4 GiB Wasm32 address ceiling or an unrecovered panic in a raw `js.FuncOf`), the `fw` loader automatically renders an accessible strict-CSP reload banner and dispatches a cancelable `fw:exit` window event (also configurable via `window.__FW_LOADER__.onExit(fn)`, `window.__FW_ON_EXIT__`, or `<meta name="fw-exit-message" content="...">`).

```go
package perfguide

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Task struct {
	ID      string
	Title   string
	Updated int64
}

// WatchDerivedView keeps user filter/sort controls instant while throttling
// high-frequency row mutation rebuilds on a 50k+ row source list.
func WatchDerivedView(
	ctx context.Context,
	source *rx.KeyedList[string, Task],
	view *rx.KeyedList[string, Task],
	query *rx.Signal[string],
) {
	rebuild := func() {
		n := source.PeekLen()
		rows := make([]Task, 0, n)
		for i := 0; i < n; i++ {
			if item, ok := source.At(rx.Untracked(), i); ok {
				rows = append(rows, item)
			}
		}
		// Generic slices.SortStableFunc avoids reflect.Swapper overhead in Wasm.
		slices.SortStableFunc(rows, func(a, b Task) int {
			return cmp.Compare(b.Updated, a.Updated)
		})
		view.SetAll(rows)
	}

	throttledRebuild := rx.Throttle(ctx, 150*time.Millisecond, rebuild)

	// Immediate rebuild when the user changes the search query.
	rx.WatchSync(ctx, func(t *rx.Track) {
		_ = query.Get(t)
		rebuild()
	})

	// Zero-copy content subscription: throttled rebuild on background row edits.
	rx.WatchSync(ctx, func(t *rx.Track) {
		_ = source.ContentVersion(t)
		throttledRebuild()
	})
}
```

---

## Rule 8: WebAssembly Non-Shrinking Linear Memory & `app.WatchMemoryPressure`

WebAssembly linear memory (`wasm32`) is **strictly monotonic**: the runtime can grow memory via `memory.grow` up to the **4 GiB 32-bit address ceiling**, but **never returns pages to the OS** after a temporary allocation spike. Go's garbage collector reuses freed spans internally, yet the browser tab holds the peak high-water mark until full-document navigation or Web Worker termination (`w.Terminate()`).

### Avoid Transient Memory Spikes

1. **Process large imports in chunks:** Stream or slice large payloads instead of decoding or allocating an entire multi-hundred-megabyte buffer at once on the main thread.
2. **Batch IndexedDB persistence with `idb.Collection.PutMany`:** Use `PutMany` / `PutManyWithProgress` to flush chunks into IndexedDB in bounded batches so raw import arrays become eligible for GC reuse quickly instead of pinning everything in the UI heap.
3. **Use `rx.NewDerivedList` for filtered/sorted views:** `rx.NewDerivedList` scans via `PeekLen()` + `At(rx.Untracked(), i)` without duplicating the unfiltered slice on every mutation, sorts with zero-reflection `slices.SortStableFunc`, and supports `Throttle` to coalesce rapid updates.
4. **Keep heavy compute off the main UI heap:** Dispatch bulk transforms to `parallel.Pool` (`parallel.Map` / `parallel.SyncList` with Transferable `parallel.Bytes`) or run one-shot heavy engines inside a dedicated `web/workers.Spawn` worker that can be terminated afterward to reclaim 100% of its linear memory.

### Monitor Pressure Proactively with `app.WatchMemoryPressure`

Poll memory usage against a configurable threshold before reaching the 4 GiB `wasm32` ceiling (`FW-RUNTIME-EXIT`). Because `app.WatchMemoryPressure` is a standalone function, apps that do not call it pay **0 bytes** in Wasm output.

```go
package perfguide

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func MemoryBanner(ctx context.Context) h.Node {
	pressure := app.WatchMemoryPressure(ctx, app.MemoryPressureOptions{
		ThresholdBytes: 512 << 20, // Warn early at 512 MiB (default: 2 GiB)
		LimitBytes:     4 << 30,   // 4 GiB wasm32 linear memory ceiling
		Interval:       5 * time.Second,
		OnPressure: func(_ app.MemoryPressureStatus) {
			// Optional hook: flush drafts, clear caches, or notify telemetry.
		},
	})

	return h.If(func(t *rx.Track) bool {
		return pressure(t).High
	}, func(_ context.Context) h.Node {
		return h.Div(
			h.Attr("role", "status"),
			h.T("High memory usage detected. Save your work and reload to reclaim memory."),
		)
	})
}
```

For one-shot telemetry snapshots (for example before launching a large client-side export), call `app.SampleMemoryPressure(app.MemoryPressureOptions{})`. During development (`-tags fwdev`), pair this with `devtools.MonitorHeapBudget` to log heap high-water doublings in the console.

## Rule 9: When the Wasm Download Starts (`app.WithClientLoad`)

On an SSR page the server document is readable before any Wasm runs, so the
Wasm download is a choice between two costs: interactivity sooner, or first paint
and LCP sooner. `app.WithClientLoad` picks the start point:

| Mode | Preload in `<head>` | When the download starts | Use it when |
|---|---|---|---|
| `app.LoadEager` (default) | yes, `fetchpriority="low"` | with the document; the loader's fetch is low priority too | controls need Wasm soon and interaction must not wait for a schedule |
| `app.LoadAfterPaint` | no | after the load event and two animation frames | the SSR page is fully usable without JavaScript and you want fonts and images first |
| `app.LoadIdle` | no | when the browser is idle after load, or after 2 s at most | the same as after-paint, and you can accept a later start for Wasm-only controls |

The deferred modes start early anyway: a pointer, key or touch before the start
point starts the download at once, so a visitor who acts first never waits for the
schedule. A deferred mode sends no preload, so the loader's single fetch is the only
Wasm request.

**The trade-off.** A Wasm bundle of several megabytes competes with the fonts and
hero image for bandwidth on a slow connection. Starting it early can make the
largest text or image paint later: the reporter of issue #168 measured a Lighthouse
mobile LCP of 9.9 s and a Performance score of 72 with an eager, high-priority
preload, and an LCP of 0.9 s with the same build under DevTools throttling. The
default now lowers the preload's priority under SSR, so the browser serves the page's
own resources first when they compete. Deferred modes remove the competition
entirely, at the cost of a later start for anything that needs Wasm and has
received no input yet. Pick the mode by what your page does before the first click:

- A page of links, text and forms that post without Wasm: `LoadAfterPaint` or `LoadIdle`.
- A page with menus, toggles or popovers that must work at once: keep `LoadEager`.
- A CSR-only page: `WithClientLoad` does not apply, because there is no server document to show first.

Measure both settings on your own page under the throttling you care about. Lighthouse
simulation and DevTools throttling can rank them differently, and the real device is the
authority.

**Boot state.** Whichever mode you pick, the loader sets `data-fw-boot` on `<html>` to
`loading`, then `ready` once the app reports `fw:ready`, or `error` when the download or
the program fails. It dispatches `fw:boot-progress` with `{loaded, total}`, where `total`
is the decoded Wasm size, and `fw:boot-error` with `{code, error}`. `app.WithBootIndicator()`
draws a progress bar from these signals. It appears only after 300 ms of loading, so a
cached load never flashes it. Under `prefers-reduced-motion` the bar does not animate. Style the bar with the `--fw-boot-fill` and `--fw-boot-track` custom properties.

**Early hints.** `app.WithEarlyHints(hints...)` sends the bundle's preloads, and any
`app.PreloadHint` you pass, before the document is ready. A GET document with a 200
status gets `Link: <...>; rel=preload` headers. On HTTP/2 and HTTP/3 it also gets a
`103 Early Hints` response first, so a CDN or the browser can start fetching while the
server renders. HTTP/1.1 gets the Link headers on the final response only, because
1xx responses are not safe through every proxy. The hints follow the load mode: a
deferred `WithClientLoad` mode never hints the Wasm module, the same as it never
preloads it. Redirects, errors, HEAD requests and static assets get no hints. Hints are
off unless you pass the option, and a `PreloadHint` with a path that could break out of
the Link header is ignored.

**Compression.** `Handler` gzip-compresses text responses by default: server-rendered
documents (buffered and streamed, each Suspense chunk flushed), text public files, and
other text responses outside `/_fw/`. A client must send `Accept-Encoding` with gzip at a
q-value above zero. Files with a `.br`, `.zst` or `.gz` sibling are sent as that sibling
when the client accepts it. `app.WithCompression(level)` sets the gzip level, and
`app.WithoutCompression()` turns compression and sibling negotiation off, for apps behind a
CDN that already compresses. Responses that set a cookie are never compressed, which is the
BREACH guard. A page that reflects request input next to a secret held in the body should be
served with `WithoutCompression`. HEAD, Range, 204, 205, 206 and 304 responses are sent
as identity.

## Registries and `init` (dead-code elimination)

A package that fills a registry in `init` (glyph sets, widget catalogs, chart
kinds) links every entry into the Wasm binary, even when an app uses one of
them. Prefer exported variables or explicit constructors that the app calls:

```go
type Glyph struct{ Name, Path string }

// Linked only when the app refers to it.
var Arrow = Glyph{Name: "arrow", Path: "M4 12h16m-6-6 6 6-6 6"}

// Instead of: func init() { registry["arrow"] = ... }
```

`fw size` reports the package that owns the code, so a large `init` shows up
as one package row. Check it before and after a change to the registry shape.

---

**Previous:** [&larr; 12 — Security Threat Model](12-security-threat-model.md) &middot; **Next:** [14 — Chrome DevTools, Replay &amp; Debugging Guide &rarr;](14-devtools-and-debugging.md) &middot; **Up:** [Documentation Index](README.md)

