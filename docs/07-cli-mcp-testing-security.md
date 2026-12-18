# 07 — CLI, MCP, Testing & Security

GoWebFrameWerks ships a complete, LLM-first developer toolchain in `cmd/fw` (separate `cmd/fw/go.mod`), zero-cost production `devtools`, a headless full-stack test harness (`testkit`), a shell-free Wasm test executor (`tools/gowasmexec`), and Strict-CSP security invariants verified in real Chromium.

---

## `fw` CLI Reference

Every finite `fw` command supports `--json` (emitting a universal `schemaVersion: 1` JSON envelope with `ok`, `exitCode`, `durationMs`, `data`, `diagnostics`, and `warnings`) and `--config <path>`.

### Exit Codes

| Code | Meaning |
| --- | --- |
| `0` | Success (`OK`) |
| `1` | Build, test, or runtime failure |
| `2` | CLI usage or `fw.json` configuration error |
| `3` | Policy gate failure (size budget, vet, or doclint) |
| `4` | Missing required toolchain dependency (`fw doctor`) |
| `5` | Resource/lock conflict |
| `130` | Interrupted (`SIGINT` / `SIGTERM`) |

### Subcommands & Valid Flags

| Command | Purpose & Common Flags |
| --- | --- |
| `fw new <name>` | Scaffold a new GoWebFrameWerks workspace (`fw.json`, shared UI, Wasm client, SSR server, tests). |
| `fw dev` | Run the in-process dev server with `fsnotify` debounced rebuilds, in-flight cancel, and 3-step `.wasm` hot swap (`__FW_HOTSWAP__`). |
| `fw build` | Build client `.wasm` bundle (`--profile` `dev` / `release` / `tinygo`, `--fast-no-dwarf`, `--simd`, `--out`). |
| `fw release` | Build production `.wasm` (with 2-pass `wasm-opt` + Brotli q11 / Gzip L9 / Zstd precompression) + static native server binary (`--docker`, `--force`, `--out`). |
| `fw export` | Export static/CDN bundle (`--out`, `--target`, `--precompressed-edge`, `--allow-csr-fallback`, `--api-origin`). |
| `fw test` | Execute test lanes (`--lane` `unit,race,wasm,tinygo,hydration,browser,perf`, `--watch`). |
| `fw vet` | Run GoWebFrameWerks static AST checks (8 rules below). |
| `fw doclint` | Run the 5-pillar documentation linter across repository Markdown files. |
| `fw size` | Analyze `.wasm` raw/compressed size, heavy imports, and configured budgets. |
| `fw buildreport` | Inspect Go compiler actiongraph timings for slow build bottlenecks. |
| `fw reprobuild` | Verify reproducible SHA-256 `.wasm` builds across repeated invocations. |
| `fw symbolicate` | Symbolicate a Wasm stack trace (`--wasm`, `--sym`, `--stack`). |
| `fw doctor` | Verify Go, TinyGo, `wasm-opt`, and Node toolchain dependencies (`--fix`). |
| `fw import <file>` | Convert static HTML5 or JSX snippets into typed `h.*` + `css.Style` Go code. |
| `fw check` | Run the aggregate CI gate (`vet` + `doclint` + `unit` + `size`). |
| `fw mcp` | Start the hardened stdio / loopback MCP server for AI coding agents. |

---

## Static Analysis (`fw vet`) & 5-Pillar `fw doclint`

### `fw vet` AST Checks

`fw vet` inspects your Go AST for framework-specific footguns:

- `FW-VET-GLOBAL-SIGNAL` — package-level mutable `*rx.Signal` in shared/SSR packages (use component structs or `rx.Provide`).
- `FW-VET-EFFECT-SSR` — `rx.Effect` writing component state that is skipped during SSR initial render (use `rx.WatchSync` for immediate synchronous updates or `rx.NewMemo` for derived values; reserve `rx.Effect` for post-mount client side effects).
- `FW-VET-UNSAFE-URL` — audited call to `h.UnsafeURL`.
- `FW-VET-RAW-CSS` — audited call to `css.RawDecl` or `css.UnsafeExternalClass`.
- `FW-VET-TABLE-TBODY` — `h.Tr` directly inside `h.Table` without `h.Tbody` (prevents hydration mismatch with HTML5 implicit `<tbody>`).
- `FW-VET-BANNED-WASM-IMPORT` — banned heavy imports (`reflect`, `fmt`, `regexp`, `net/http`, `encoding/json`, `html/template`, `log/slog`, `database/sql`) in core Wasm targets.
- `FW-VET-PARALLEL-CLOSURE` — `parallel.Define` task closure capturing mutable external state that will not transfer to Web Workers.
- `FW-VET-INIT-DOM` — DOM manipulation inside package `init()`.

### `fw doclint` 5-Pillar Checks

`fw doclint` keeps repository documentation synchronized with the codebase:

1. **Relative Links & Images (`FW-DOC-PATH`):** Every relative Markdown link and image resolves to an existing file on disk.
2. **CLI Flags (`FW-DOC-FLAG`):** Every `--long-flag` in documentation prose is a real `fw` CLI flag.
3. **Go Syntax (`FW-DOC-GO-SYNTAX`):** Every fenced `go` code block parses cleanly with `go/parser`.
4. **CLI Subcommands (`FW-DOC-CMD`):** Every `fw <subcommand>` reference matches an implemented subcommand.
5. **Error Codes (`FW-DOC-ERRCODE`):** Every `FW-*` code mentioned exists in `internal/errcode/errcode.go`.

---

## Hardened MCP Server (`fw mcp`) & `devtools`

`fw mcp` exposes a structured Model Context Protocol control plane designed for safe autonomous AI development:

### Security Boundaries

- **Loopback-only HTTP bridge (`/_fw/mcp`)** with strict `Host` allowlisting and `403` rejection on any non-empty browser `Origin` header (preventing DNS rebinding and cross-origin drive-by attacks).
- **Dual 256-bit tokens** and **exclusive write leases** (`fw_lease_acquire`, `fw_lease_renew`, `fw_lease_release`, `fw_lease_status`) coordinate multi-agent edits safely.
- **`os.Root`-confined AST CRUD** with dual-target `-overlay` Go type verification before writing (`FW-MCP-AST-VERIFY`, `FW-MCP-AMBIGUOUS-TARGET`).

### MCP Tool Families

- **AST & Scaffolding:** `fw_route_list`, `fw_route_create`, `fw_route_update`, `fw_route_delete`, `fw_rpc_list`, `fw_rpc_create`, `fw_rpc_delete`, `fw_theme_get`, `fw_theme_set_token`, `fw_theme_delete_token`, `fw_scaffold_new`, `fw_import_html`, `fw_i18n_audit`, `fw_i18n_add_key`, `fw_parallel_list`, `fw_parallel_create`.
- **Config, Flags & Build Gates:** `fw_config_get`, `fw_config_set`, `fw_config_patch`, `fw_config_reset`, `fw_feature_list`, `fw_feature_enable`, `fw_feature_disable`, `fw_flag_create`, `fw_flag_update`, `fw_flag_delete`, `fw_build`, `fw_build_report`, `fw_vet`, `fw_test_run`, `fw_size_analyze`, `fw_doclint`, `fw_export`, `fw_reprobuild`, `fw_symbolicate`, `fw_doctor`, `fw_error_code_lookup`, `fw_job_status`, `fw_job_cancel`.
- **Live Dev Runtime Inspection, Replay & Recording (via `.fw/dev.json` bridge):** `fw_session_list`, `fw_signal_list`, `fw_signal_get`, `fw_signal_set`, `fw_owner_tree`, `fw_navigate`, `fw_reload`, `fw_trace_causal`, `fw_crash_report`, `fw_recording_start`, `fw_recording_stop`, `fw_export_test`, `fw_replay_inspect`, `fw_replay_to_test` (see [14 — Chrome DevTools, Replay & Debugging Guide](14-devtools-and-debugging.md)).

### Chrome DevTools Wasm Integration (`devtools`, `-tags fwdev`)

Package `devtools` compiles to **empty zero-byte no-op stubs** in default and `-tags production` builds. When built with `-tags fwdev` (enabled automatically by `fw dev`), installing `devtools.Install` on mount wires native Chrome DevTools integrations directly into your Wasm runtime:

```go
package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func MyApp(_ context.Context) h.Node {
	count := rx.New(0).DevKey("counter.value")
	return h.Button(
		h.Type("button"),
		h.Click(func() { count.Update(func(n int) int { return n + 1 }) }),
		h.T("Clicks: "),
		h.BindInt(count.Get),
	)
}

func main() {
	// Zero bytes in default/production builds; active under -tags fwdev.
	_ = app.Mount("#app", MyApp, app.WithOnMount(devtools.Install))
}
```

#### What `-tags fwdev` + `devtools.Install(ctx)` Unlocks in Chrome DevTools

- **Performance Panel Custom Tracks (`GoWebFrameWerks` track group):** Reactive flushes, mount/hydration spans, worker dispatches, and Go GC markers emit directly to Chrome's Performance panel (`devtools.TrackGroup = "GoWebFrameWerks"`, `devtools.TraceSpan`, `devtools.TraceMarker`, `devtools.PerfTrace`, `devtools.SetPerfTracksEnabled`).
- **Custom Console Object Formatters (`window.devtoolsFormatters`):** Pretty-prints GoWebFrameWerks signals, reactive owners, and memory snapshots directly in the Chrome Console (enable *Custom formatters* in Chrome DevTools Settings → Console).
- **Elements & Console Inspector (`window.__FW_DEVTOOLS__`):**
  - `__FW_DEVTOOLS__.inspect($0)` — inspects the DOM node currently selected in Chrome's Elements panel (`$0`), showing its Go reactive bindings, owner scope, and event handlers.
  - `__FW_DEVTOOLS__.memory()` — returns live Go runtime & Wasm linear memory metrics (`HeapAllocBytes`, `HeapSysBytes`, `HeapObjects`, `WasmLinearBytes`, `NumGC`, `LastGCPauseUs`, `Goroutines`; matches `devtools.Memory()`).
  - `__FW_DEVTOOLS__.traceUpdates(true)` — toggles live visual DOM update flash highlights whenever reactive bindings mutate the DOM (`devtools.SetTraceUpdatesEnabled`).
  - `__FW_DEVTOOLS__.signals()`, `__FW_DEVTOOLS__.setSignal(key, val)`, `__FW_DEVTOOLS__.causalTrace()`, `__FW_DEVTOOLS__.perfTrace()`, and `__FW_DEVTOOLS__.lastError()`.

---

## Headless Full-Stack Testing (`testkit`) & Real Wasm Tests (`gowasmexec`)

Package `testkit` provides a zero-dependency headless reactive DOM, SSR + hydration round-trip verifier, deterministic fakes, and leak detection (`FW-CONC-LEAK`):

```go
package example

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestCounterHydrationAndClicks(t *testing.T) {
	mux := router.New()
	mux.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
		n := rx.New(0)
		return h.Main(
			h.P(h.Attr("data-testid", "val"), h.BindInt(n.Get)),
			h.Button(h.Type("button"), h.Click(func() { n.Set(n.Peek() + 1) }), h.T("Add")),
		)
	})
	a := app.New(mux)

	env := testkit.New(t, testkit.WithApp(a))
	defer env.AssertNoLeaks()

	// Verify SSR HTML + in-place client hydration round-trip:
	dom := testkit.RoundTripHydrate(t, a, "/")
	if got := dom.ByTestID("val").Text(); got != "0" {
		t.Fatalf("got %q, want %q", got, "0")
	}

	dom.ByRole("button", "Add").Click()
	dom.Flush()
	if got := dom.ByTestID("val").Text(); got != "1" {
		t.Fatalf("got %q, want %q", got, "1")
	}
}
```

### Additional `testkit` Capabilities

- **Accessible queries:** `ByRole(role, name...)`, `ByLabel`, `ByText`, `ByTestID`, `QueryAll`.
- **Deterministic async fakes:** `testkit.MockQuery`, `testkit.DeferredQuery`, `testkit.DeferredAction`, `testkit.MockTask`, `testkit.DeferredTask`, `env.Clock()` (`FakeClock`), `env.Storage()`, `env.Observers()`, `env.SetOnline(bool)`, `env.SetReducedMotion(bool)`.
- **Hydration mismatch testing:** `testkit.RoundTripHydrateMismatch(t, a, path, mutateHTML)`.
- **Real `js/wasm` execution via `tools/gowasmexec`:** A pure-stdlib, shell-free `go test -exec` runner that works cleanly on Windows and Unix without shell-escaping bugs.

---

## Security Model & Strict CSP Summary

GoWebFrameWerks targets a strict production Content Security Policy with **0 `securitypolicyviolation` events** (`FW-SEC-CSP-VIOLATION`) in both dev and production:

```text
default-src 'self';
script-src 'self' 'wasm-unsafe-eval' 'nonce-<n>';
style-src 'self' 'nonce-<n>';
worker-src 'self';
object-src 'none';
base-uri 'self'
```

- **Zero `eval`, zero `new Function`, zero nonceless inline `<script>` or `<style>`.**
- **URL, Attribute & HTML Sanitization:** Automatic `sanitize.URL` on URL attributes, `sanitize.IsBlockedAttr` blocking `on*`/`srcdoc`, and compile-enforced `sanitize.SafeHTML` on `h.RawHTML`.
- **CSS Injection Guard:** Manual ASCII validation on `css.BindProp`, `css.RawDecl`, and `css.Var`.
- **Boot JSON Escaping:** `app.EscapeBootJSON` escapes `<`, `>`, `&`, U+2028, and U+2029 inside `<script id="__fw_boot">`.
- **Transport Hardening:** RPC CSRF Origin validation, `MaxBytesReader` body caps, zip-bomb-bounded `gzip`/`deflate` request decompression, sanitized 5xx errors, and `COOP`/`COEP` support (`app.WithCrossOriginIsolation`).

For the full list of canonical runtime and build error codes, see [error-codes.md](error-codes.md). For the complete defense-in-depth and operator responsibility matrix, see [12 — Security Threat Model](12-security-threat-model.md).

---

**Previous:** [&larr; 06 — Browser Platform, Motion &amp; i18n](06-browser-platform-motion-i18n.md) &middot; **Next:** [08 — Examples &amp; Benchmarks &rarr;](08-examples-and-benchmarks.md)
