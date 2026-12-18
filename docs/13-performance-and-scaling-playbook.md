# 13 — Performance & Scaling Playbook

This playbook distills hard-won rules from the standalone [Scaling Workbench](https://monstercameron.github.io/GoWebFrameWerks/scale/), V8/Chromium flamegraph profiling, and the frozen-harness benchmark suite in [08 — Examples & Benchmarks](08-examples-and-benchmarks.md). For deep background on WebAssembly runtime limits and JS interop, pair this playbook with [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md).

---

## Rule 1: Separate Data Ownership from View Ownership

**Where data lives decides whether your app stays at 60 fps or stutters under GC pressure.**

| Data Tier | Where It Lives | Recommended Representation | Why |
| --- | --- | --- | --- |
| **Active UI view state** (filters, form inputs, visible viewport 30–100 rows) | Main UI thread (`rx.Signal`, `rx.Memo`, `rx.KeyedList`) | Small Go structs with minimal pointers | Keeps live UI heap `< 8–16 MiB`; fine-grained updates mutate cached DOM handles directly in `< 1–4 ms`. |
| **Large working datasets** (10k–1M rows, full-text search index, analytics tables) | Off-thread `parallel` Web Worker (`parallel.Pool`) or IndexedDB (`web/storage/idb`) | Packed, **pointer-free** value slices (`uint64`, `int64`, `float64`, `[N]byte`) or flat `[]byte` arenas | Go's GC marks pointer-free (`noscan`) spans in O(1); main-thread UI never stalls during filtering, sorting, or aggregation. |
| **Worker -> UI viewport transfer** | Cross-thread transfer boundary | Zero-copy `parallel.Bytes` (Transferable `ArrayBuffer`) or `parallel.SyncList` deltas | Transfers the visible window (40–80 rows) across threads without structured cloning or allocating 100k UI structs. |
| **Heavy infrequent engines** (PDF, SQLite, codecs) | Separate worker binary via `web/workers.Spawn` | Dedicated `.wasm` / JS worker terminated after job (`w.Terminate()`) | Keeps heavy packages out of your main `.wasm` and reclaims **100%** of peak worker linear memory on termination. |

Always verify real Web Worker execution at runtime with `pool.UsingWebWorkers()`, `pool.WorkerCount()`, and `pool.FallbackReason()` (dev builds warn `FW-PARALLEL-FALLBACK` if Web Workers are unavailable). Remember: plain same-binary `parallel` Web Workers require **zero** `COOP`/`COEP` headers — only `parallel.SharedRing` requires cross-origin isolation (`FW-PARALLEL-COI-REQUIRED`).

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
				"filter": rc.Query("q"),
				"sort":   rc.Query("sort"),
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

As documented honestly in [08 — Examples & Benchmarks](08-examples-and-benchmarks.md), once mounted, GoWebFrameWerks incremental updates average **`1.88x` faster than fair `React.memo` React 19.2.4** (and up to **`12.31x`** on keyed swaps), while mounting 1,000+ unvirtualized keyed rows in one shot incurs per-row reactive owner and binding allocation overhead (`krause-create-1k`).

Apply three rules so users never hit bulk-mount latency:

1. **Virtualize any collection over ~100–200 items with `virtual.List`:** Mount only the visible viewport window plus `Overscan` (typically 25–50 DOM rows total), positioned with Strict-CSP `css.BindPx`. Scroll recalculation runs in nanoseconds with zero allocations.
2. **Preserve hot views with `router.KeepAlive()`:** Attach `router.KeepAlive()` (and `router.RevalidateOnQuery(...)`) to frequently toggled tabs, split-pane workspaces, and entity detail routes (`/items/{id}`). Navigating between IDs updates reactive signals in place instead of tearing down and remounting hundreds of DOM nodes.
3. **Keep static subtrees static:** Use `h.T("...")` and package-level `var myStyle = css.Style(...)` instead of allocating closures or `css.Style(...)` calls inside `h.For` row callbacks. Static subtrees hit the bulk fast-mount serializer with zero per-node reactive owners.
4. **Use `rx.NewSelector` for row highlights:** Avoid reading `selectedID.Get(t) == row.ID` inside every row (O(N) fan-out); `sel.Is(t, row.ID)` notifies **only** the previously selected and newly selected rows in O(1).

---

## Rule 5: Binary Size Budgets & Preventing Accidental Stdlib Pulls

Every `js/wasm` binary starts with the Go runtime baseline (~3.5–3.8 MiB raw, ~1.0 MiB gzipped before `wasm-opt`/Brotli). Keep your app lean by enforcing automated size gates in CI.

### Reference Production Size Ceilings (`scripts/ci size-report`)

The repository CI enforces raw production ceilings (`GOOS=js GOARCH=wasm GOEXPERIMENT=nojsonv2 -tags production -trimpath -ldflags='-s -w'`) across three reference targets:

| Target | Purpose | CI Raw Ceiling | Typical Transferred Size (`.gz` / `.br`) |
| --- | --- | ---: | --- |
| `examples/01-counter/client` | Minimal core (`rx`, `h`, `css`, `router`, `app`) | `<= 4.50 MiB` | `~1.05 MiB` gzip (smaller with `wasm-opt` + Brotli q11) |
| `scale-demo` | Standalone 100k-row workbench (`parallel`, `virtual`, `web/*`) | `<= 6.50 MiB` | `~1.5–1.8 MiB` gzip |
| `site` | Full multi-demo showcase (all 10 interactive demos + docs UI) | `<= 10.50 MiB` | `~2.3–2.8 MiB` gzip |

Run the exact CI size and per-package symbol attribution report locally:

```bash
# Repository CI size gate + per-package byte attribution:
go run ./scripts/ci size-report

# Project-level size analysis & budget check via fw CLI:
fw size --json
```

### Avoiding Accidental Heavy Imports

Importing any of the following in client `js/wasm` packages immediately adds hundreds of kilobytes (and is caught automatically by `fw vet` via `FW-VET-BANNED-WASM-IMPORT` in core packages):

- **`fmt` / `log/slog`:** Replace `fmt.Sprintf` with `strconv.Itoa`, `strconv.FormatFloat`, `strings.Builder`, `h.Int`, and `h.BindInt`.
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

**Previous:** [&larr; 12 — Security Threat Model](12-security-threat-model.md) &middot; **Next:** [14 — Chrome DevTools, Replay &amp; Debugging Guide &rarr;](14-devtools-and-debugging.md) &middot; **Up:** [Documentation Index](README.md)
