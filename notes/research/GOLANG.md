# Go (Golang) Research: Releases 1.19–1.28, Concurrency & WebAssembly

> **Compiled:** December 17, 2026  
> **Scope:** Last 10 Go releases (**Go 1.28** back to **Go 1.19**), native goroutine/multithreading architecture, and WebAssembly (`js/wasm`, `wasip1/wasm`, `wasip1/wasm32`) capabilities and limitations.

---

## Table of Contents

1. [Last 10 Go Releases (Go 1.28 → Go 1.19)](#1-last-10-go-releases-go-128--go-119)
   - [At-a-Glance Timeline](#at-a-glance-timeline)
   - [Cross-Release Themes (2022–2026)](#cross-release-themes-20222026)
   - [Release-by-Release Breakdown](#release-by-release-breakdown)
2. [Native Go Goroutines & Multithreading (G–M–P Scheduler)](#2-native-go-goroutines--multithreading-gmp-scheduler)
3. [Go in WebAssembly: Full-Powered vs. Faked vs. Unsupported](#3-go-in-webassembly-full-powered-vs-faked-vs-unsupported)
   - [Capability Matrix](#capability-matrix)
   - [Full-Powered Features](#full-powered-features)
   - [Faked, Emulated, or Degraded Features](#faked-emulated-or-degraded-features)
   - [Unsupported Features](#unsupported-features)
   - [Design Notes for Go Web Frameworks](#design-notes-for-go-web-frameworks)

---

## 1. Last 10 Go Releases (Go 1.28 → Go 1.19)

> **Support Status (as of December 2026):** **Go 1.28** is in Release Candidate phase (`go1.28rc1`, targeting final release in **February 2027**). Under Go's two-release support policy, **Go 1.27** and **Go 1.26** are the active supported stable releases.

### At-a-Glance Timeline

| Version | Release Date | Support Status (Dec 2026) | Headline Features |
| :--- | :--- | :--- | :--- |
| **Go 1.28** | Est. Feb 2027 (`rc1` Dec 2026) | Release Candidate (Draft) | Inferred composite literals, `string(int)` compile error, ~20% faster builds, `simd`, `sync.Counter`, `go/analysis` in stdlib, `procmem` profile, `wasip1/wasm32`, experimental Wasm stack switching |
| **Go 1.27** | Aug 19, 2026 | **Supported** (latest: `1.27.4`) | Generic methods, `encoding/json/v2`, `uuid`, `crypto/mldsa`, GA `goroutineleak` profile, size-specialized small malloc |
| **Go 1.26** | Feb 10, 2026 | **Supported** | `new(expr)`, self-referential generics, Green Tea GC by default, ~30% faster cgo, overhauled `go fix`, `crypto/hpke` |
| **Go 1.25** | Aug 12, 2025 | End of Life | Container-aware `GOMAXPROCS`, `testing/synctest`, `go.mod` `ignore`, experimental Green Tea GC & `encoding/json/v2`, DWARF5, trace flight recorder |
| **Go 1.24** | Feb 11, 2025 | End of Life | Generic type aliases, Swiss Tables `map`, `go.mod` `tool` directives, `os.Root`, `weak`, `crypto/mlkem`, FIPS 140-3, `omitzero`, `b.Loop()` |
| **Go 1.23** | Aug 13, 2024 | End of Life | Range-over-func iterators, `iter` & `unique` packages, GC-able `time.Timer`/`Ticker`, Go Telemetry (opt-in), lower PGO build overhead |
| **Go 1.22** | Feb 6, 2024 | End of Life (final: `1.22.12`) | Per-iteration `for` loop vars, range over integers, `net/http.ServeMux` method/wildcard routing, `math/rand/v2`, `go work vendor` |
| **Go 1.21** | Aug 8, 2023 | End of Life (final: `1.21.13`) | `min`/`max`/`clear` builtins, PGO GA, `log/slog`, `slices`/`maps`/`cmp`, toolchain management in `go.mod`, experimental `wasip1` |
| **Go 1.20** | Feb 1, 2023 | End of Life (final: `1.20.14`) | Slice-to-array conversions, PGO preview, whole-program `-cover`, multi-error wrapping, `http.ResponseController`, `unsafe.String`/`SliceData` |
| **Go 1.19** | Aug 2, 2022 | End of Life (final: `1.19.13`) | `GOMEMLIMIT` soft GC memory limit, revised memory model, `sync/atomic` typed wrappers (`atomic.Pointer[T]`), `gofmt` doc comments, `unix` build tag |

### Cross-Release Themes (2022–2026)

1. **Language Ergonomics & Generics Maturity:** Generics stabilization (1.19–1.21) → generic stdlib (`slices`, `maps`, `cmp` in 1.21) → per-iteration loop vars & range-over-int (1.22) → range-over-func iterators (1.23) → generic type aliases (1.24) → self-referential generics & `new(expr)` (1.26) → **generic methods** (1.27) → **inferred composite literals** (1.28).
2. **Runtime, GC & Performance:** `GOMEMLIMIT` (1.19) → PGO preview/GA/devirtualization (1.20–1.23) → Swiss Tables `map` (1.24) → container-aware `GOMAXPROCS` & trace flight recorder (1.25) → **Green Tea GC** by default & ~30% faster cgo (1.26) → size-specialized small allocations (1.27) → ~20% faster builds & HTTP/2 connection parking (1.28).
3. **Post-Quantum Cryptography & Security:** `crypto/mlkem`, built-in FIPS 140-3, and `os.Root` (1.24) → `crypto/hpke` (1.26) → `crypto/mldsa` FIPS 204 signatures with TLS/X.509 integration (1.27) → ML-DSA-44 verification for `sum.golang.org` & automatic TLS certificate revocation checks (1.28).
4. **Standard Library v2 & Modernization:** `math/rand/v2` (1.22), `log/slog` (1.21), `net/http.ServeMux` routing (1.22), `testing/synctest` (1.25), `encoding/json/v2` (1.25 experimental → 1.27 stable), `uuid` (1.27), and `simd`, `sync.Counter`, `go/analysis` (1.28).

---

### Release-by-Release Breakdown

#### Go 1.28 (RC1 Dec 2026; Expected Feb 2027)
- **Language:**
  - **Inferred composite literal types:** Omit redundant composite literal types whenever the compiler can infer them from context.
  - **Restricted `string(int)` conversions:** Converting arbitrary integers (e.g., `int`, `int64`, `uint32`) directly with `string(x)` is a compile-time error for Go 1.28+ targets; allowed only for `byte`, `rune`, or untyped rune constants.
- **Runtime, Compiler & Performance:**
  - ~20% faster builds and ~20% smaller object files via better build parallelism, lower generics compilation overhead, and smarter build cache trimming.
  - New **`procmem`** process memory profile (`runtime/pprof`) bridging heap profiles and actual RSS footprint (heap, stacks, runtime metadata, non-Go/C memory).
  - HTTP/2 idle server connection parking to substantially cut RSS on servers with many idle connections.
  - Decoupled compiler unified export data from `go/types` interop formats.
- **Tooling:**
  - Default `go vet` adds `scannererr` (`bufio.Scanner.Err()` check) and `sqlrowserr` (`sql.Rows.Err()` check).
  - `gofmt` / `go/format` stops rewriting pairs of backquotes (`` `` ``) or single quotes (`''`) into smart quotes.
  - `go fix` adds analyzers such as `importcomment`.
- **Standard Library:**
  - `go/analysis` moved into the standard library.
  - Portable `simd` and `simd/archsimd` APIs.
  - Contention-reducing `sync.Counter`.
  - Rewritten `net/http.Transport` connection pool unified across HTTP/1 and HTTP/2; hardened form parsing; automatic TLS certificate revocation checks; ML-DSA-44 verification for `sum.golang.org`.
- **Ports & Compatibility:**
  - New 32-bit **`wasip1/wasm32`** port + experimental **WebAssembly stack switching**.
  - Breaking compile error on invalid `string(int)` conversions in 1.28+ code.
- **Release Notes:** https://tip.golang.org/doc/go1.28

#### Go 1.27 (August 19, 2026)
- **Language:**
  - **Generic methods:** Method declarations can specify their own type parameters independently of the receiver type.
  - Generalized function type inference and relaxed struct literal key rules.
- **Runtime, Compiler & Performance:**
  - Size-specialized malloc routines for small allocations ($\le 80$ bytes), yielding 20–30% faster qualifying allocations.
  - **`goroutineleak`** profile graduated to GA (`runtime/pprof` and `/debug/pprof/goroutineleak`).
  - Tracebacks include `runtime/pprof` goroutine labels; deterministic closure naming; relative `//line` directives resolve against the containing file.
- **Tooling:**
  - `@file` response file support in core compiler/linker tools.
  - Dropped Bazaar (`bzr`) VCS support; removed deprecated `gotypesalias` `GODEBUG` (`go/types` unconditionally emits `Alias` nodes).
- **Standard Library:**
  - **`encoding/json/v2`** and `encoding/json/jsontext` (with v1 `encoding/json` backed by the faster v2 engine, defaulting to stricter validation such as rejecting invalid UTF-8 and duplicate keys).
  - New **`uuid`** package.
  - **`crypto/mldsa`** (FIPS 204 post-quantum signatures) integrated into `crypto/x509` and `crypto/tls` (`MLDSA44`, `MLDSA65`, `MLDSA87`).
- **Ports & Compatibility:**
  - Requires **macOS 13 Ventura** or later.
  - `linux/ppc64` transitions to the ELFv2 ABI.
- **Release Notes:** https://go.dev/doc/go1.27

#### Go 1.26 (February 10, 2026)
- **Language:**
  - **`new(expr)`:** Built-in `new` accepts an expression for the initial value (e.g., `new("hello")`, `new(int64(300))`), simplifying optional pointer fields.
  - Self-referential generic types permitted in type parameter lists.
- **Runtime, Compiler & Performance:**
  - **Green Tea Garbage Collector** enabled by default (10–40% lower GC overhead on GC-heavy workloads).
  - ~30% reduction in baseline `cgo` call overhead.
  - Broader stack allocation of slice backing stores; heap base address randomization.
- **Tooling:**
  - Overhauled **`go fix`** built on the `go vet` analysis framework as an automated codebase modernizer.
  - `go mod init` defaults the `go` directive to one minor version below the toolchain (e.g., `go 1.25.0`).
  - Removed `cmd/doc` in favor of `go doc`; `pprof -http` defaults to flame graph view.
- **Standard Library:**
  - **`crypto/hpke`** (RFC 9180 Hybrid Public Key Encryption with post-quantum hybrid KEMs).
  - Experimental `simd/archsimd` (`GOEXPERIMENT=simd`) and `runtime/secret` (`GOEXPERIMENT=runtimesecret`).
  - `reflect` iterator methods (`Fields`, `Methods`, `Ins`, `Outs`); `slog.NewMultiHandler`; `rsa.EncryptOAEPWithOptions`.
- **Ports & Compatibility:**
  - Final release supporting macOS 12 Monterey and Linux `ppc64` ELFv1 ABI.
  - `crypto/rsa` ignores the `rand` parameter by default (`GODEBUG=cryptocustomrand=1` or `testing/cryptotest.SetGlobalRandom` for deterministic tests).
- **Release Notes:** https://go.dev/doc/go1.26

#### Go 1.25 (August 12, 2025)
- **Language:** No user-visible language changes; spec removed "core types" in favor of dedicated prose.
- **Runtime, Compiler & Performance:**
  - **Container-aware `GOMAXPROCS`** automatically respects Linux cgroup CPU bandwidth limits and adapts dynamically.
  - Experimental Green Tea GC (`GOEXPERIMENT=greenteagc`), DWARF5 debug format, trace flight recorder, and faster slice compilation.
- **Tooling:**
  - `go build -asan` enables cgo leak detection at exit by default.
  - `ignore` directive in `go.mod`; `go doc -http` local doc browser; slimmer toolchain distribution building secondary tools on demand.
- **Standard Library:**
  - **`testing/synctest`** for deterministic concurrency testing using isolated goroutine bubbles and a fake clock.
  - Experimental **`encoding/json/v2`**.
- **Ports & Compatibility:** Minimum macOS raised to macOS 12 Monterey; updates across Windows, `amd64`, `loong64`, and `riscv64`.
- **Release Notes:** https://go.dev/doc/go1.25

#### Go 1.24 (February 11, 2025)
- **Language:** Full support for **generic type aliases** (e.g., `type MyMap[K comparable, V any] = map[K]V`).
- **Runtime, Compiler & Performance:**
  - Built-in `map` replaced with **Swiss Tables** for better speed and memory efficiency.
  - 2–3% lower CPU overhead via improved small-object allocation and a redesigned runtime mutex.
- **Tooling:**
  - Native **`tool` directives** in `go.mod` (`go get -tool`, `go tool`, `go install tool`) replacing `tools.go`.
  - Build cache now caches `go run` and `go tool` binaries; `-json` structured output for `go build`, `go install`, and `go test`.
- **Standard Library:**
  - **`os.Root`** for directory-scoped filesystem access.
  - **`weak`** pointers package.
  - **`crypto/mlkem`**, `crypto/hkdf`, `crypto/pbkdf2`, `crypto/sha3`, and built-in **FIPS 140-3** support (`crypto/rand.Read` guaranteed never to return an error).
  - `encoding/json` `omitzero` struct tag; `testing.B.Loop()`; experimental `testing/synctest`.
- **Ports & Compatibility:**
  - Requires Linux kernel 3.2+; final release supporting macOS 11 Big Sur; `windows/arm` (32-bit) marked broken.
  - WebAssembly: added `go:wasmexport`, WASI reactor/library support (`-buildmode=c-shared`), moved Wasm support files to `lib/wasm`, smaller initial memory.
- **Release Notes:** https://go.dev/doc/go1.24

#### Go 1.23 (August 13, 2024)
- **Language:** **Range-over-func iterators** (`for` loops accepting iterator functions); experimental generic type aliases (`GOEXPERIMENT=aliastypeparams`).
- **Runtime, Compiler & Performance:**
  - PGO build-time overhead cut from >100% down to single-digit percentages.
  - Compiler reuses/overlaps stack frame slots for local variables with disjoint lifetimes.
- **Tooling:**
  - Opt-in **Go Telemetry** (`go telemetry on`).
  - `go env -changed`, `go mod tidy -diff`, `godebug` directives in `go.mod`/`go.work`, and `go vet` `stdversion` analyzer.
- **Standard Library:**
  - **`iter`** package and iterator helpers in `slices` and `maps` (`slices.Collect`, `slices.Sorted`, `maps.Keys`, `maps.Values`).
  - **`unique`** package for value interning.
  - Unreferenced `time.Timer` and `time.Ticker` immediately eligible for GC, with unbuffered (capacity 0) channels.
- **Ports & Compatibility:** Requires macOS 11 Big Sur+; experimental `openbsd/riscv64`; `GOARM64` & `GORISCV64` knobs; `wasip1` requires `wasmtime` 14+.
- **Release Notes:** https://go.dev/doc/go1.23

#### Go 1.22 (February 6, 2024)
- **Language:**
  - **Per-iteration `for` loop variables**, eliminating closure/goroutine loop variable capture bugs.
  - **Range over integers** (`for i := range 10`).
- **Runtime, Compiler & Performance:**
  - 1–3% CPU and ~1% memory improvements from runtime memory layout optimizations.
  - PGO interleaves devirtualization and inlining for 2–14% speedups; preview `GOEXPERIMENT=newinliner`.
- **Tooling:** `go work vendor` workspace vendoring; updated `go vet` for new loop semantics; refreshed `go tool trace` web UI with OS clocks.
- **Standard Library:**
  - **`math/rand/v2`**.
  - Enhanced **`net/http.ServeMux`** routing patterns with HTTP methods and path wildcards (e.g., `"GET /items/{id}"`).
- **Ports & Compatibility:** macOS CPU profiles include memory maps for disassembly; Windows `ReadDir` batching (up to 30% faster) and `SetUnhandledExceptionFilter` for c-archive/c-shared builds.
- **Release Notes:** https://go.dev/doc/go1.22

#### Go 1.21 (August 8, 2023)
- **Language:** Built-in **`min`**, **`max`**, and **`clear`**; clarified package init order; improved generic type inference.
- **Runtime, Compiler & Performance:**
  - **PGO General Availability** (auto-enabled via `default.pgo`, typical 2–7% gains); self-hosted PGO compiler (2–4% faster builds).
  - GC tuning cutting tail latency up to 40%; lower `runtime/trace` overhead; `panic(nil)` raises `*runtime.PanicNilError`.
- **Tooling:** Forward/backward toolchain management in `go.mod` (`toolchain` directive & automatic toolchain downloads); first release using `1.N.0` numbering.
- **Standard Library:** **`log/slog`** structured logging; **`slices`**, **`maps`**, and **`cmp`** generic packages.
- **Ports & Compatibility:** Experimental **`wasip1/wasm`** port; dropped macOS < 10.15 Catalina and Windows < Windows 10 / Server 2016; SEH unwinding data by default on `windows/amd64`.
- **Release Notes:** https://go.dev/doc/go1.21

#### Go 1.20 (February 1, 2023)
- **Language:** Direct **slice-to-array conversions** (`[4]byte(s)`); `unsafe.SliceData`, `unsafe.String`, `unsafe.StringData`; relaxed `comparable` constraints; strict sequential struct/array comparison order.
- **Runtime, Compiler & Performance:** **PGO preview** (`-pgo`, ~3–4% gains); ~10% faster builds.
- **Tooling:** Whole-program coverage (`go build -cover`); removed precompiled `$GOROOT/pkg` archives.
- **Standard Library:** Multi-error wrapping (`fmt.Errorf` / `Unwrap() []error`); `context.WithTimeoutCause` / `WithDeadlineCause`; **`net/http.ResponseController`**.
- **Ports & Compatibility:** Final release supporting Windows 7, 8, Server 2008, and Server 2012.
- **Release Notes:** https://go.dev/doc/go1.20

#### Go 1.19 (August 2, 2022)
- **Language:** Minor type-parameter scope clarification in method declarations.
- **Runtime, Compiler & Performance:**
  - **Soft GC memory limit** via `GOMEMLIMIT` / `runtime/debug.SetMemoryLimit`.
  - Revised Go Memory Model formally specifying `sync/atomic`.
  - Generics compiler optimizations (up to 20% faster on generic-heavy workloads).
- **Tooling:** Structured doc comments (links, lists, headings) auto-formatted by `gofmt`; `unix` build tag.
- **Standard Library:** Typed **`sync/atomic`** wrappers (`atomic.Int64`, `atomic.Bool`, `atomic.Pointer[T]`, etc.); **`go/doc/comment`**; `os/exec` rejects relative paths in `PATH`.
- **Ports & Compatibility:** New `linux/loong64` port; register-based calling convention on `riscv64` (+10% performance).
- **Release Notes:** https://go.dev/doc/go1.19

---

## 2. Native Go Goroutines & Multithreading (G–M–P Scheduler)

Go uses an **M:N user-space scheduler** rather than 1:1 OS threads:

- **G (Goroutine):** Lightweight user-space thread with a tiny growable stack (~2 KB initial). Millions can coexist in a single process.
- **M (Machine):** Kernel OS thread managed by the host operating system.
- **P (Processor):** Logical execution context holding a local run queue, per-P allocator caches (`mcache`), and scheduling state. Count defaults to `GOMAXPROCS` (matching CPU cores and Linux cgroup CPU limits since Go 1.25).

**Key native runtime mechanisms:**
1. **True Multi-Core Parallelism:** Up to `GOMAXPROCS` OS threads run Go code simultaneously across CPU cores.
2. **Work Stealing:** Idle `P`s steal half of another `P`'s local run queue (or pull from the global queue / netpoller) to balance load.
3. **Non-Blocking Netpoller & Syscall Handoff:** Socket I/O uses OS event polling (`epoll` / `kqueue` / IOCP) without consuming OS threads. Blocking syscalls or `cgo` calls cause `P` to detach from the blocked `M` and bind to another `M`.
4. **Asynchronous Preemption:** The background `sysmon` thread detects CPU-bound goroutines running >10 ms and interrupts them via OS signals (e.g., `SIGURG`)—preventing even tight loops with no function calls from starving other goroutines.
5. **Concurrent GC:** Marking runs concurrently on background goroutines across cores (using the Green Tea GC by default in Go 1.26+).

---

## 3. Go in WebAssembly: Full-Powered vs. Faked vs. Unsupported

Standard Go targets three Wasm ports:
- **`js/wasm`** — Browsers & Node.js/Deno (`wasm_exec.js` + `syscall/js`).
- **`wasip1/wasm`** — WASI Preview 1 runtimes (Wasmtime, Wazero, WasmEdge), using 64-bit Go pointers lowered to 32-bit linear memory.
- **`wasip1/wasm32`** *(Go 1.28)* — Native 32-bit pointer/word WASI port for lower memory footprint and cleaner host interop.

### Capability Matrix

| Feature | Native Go | `js/wasm` (Browser / Node) | `wasip1/wasm` & `wasip1/wasm32` |
| :--- | :--- | :--- | :--- |
| **Goroutines & Channels** | Full M:N across cores | **Real runtime, single-threaded** (concurrent, not parallel) | **Real runtime, single-threaded** (concurrent, not parallel) |
| **Multithreading / `GOMAXPROCS`** | Multi-core OS threads | **Faked / forced to 1 thread** | **Faked / forced to 1 thread** |
| **Preemption** | Async (`sysmon` + signals) | **Cooperative only** (tight loops freeze tab) | **Cooperative only** (tight loops block instance) |
| **Context Switching** | Native register swap | Unwind/resume glue (*experimental native Wasm stack switching in Go 1.28*) | Unwind/resume glue (*experimental native Wasm stack switching in Go 1.28*) |
| **Garbage Collector** | Concurrent Green Tea GC | **Full Go GC** in Wasm linear memory (single-threaded) | **Full Go GC** in Wasm linear memory (single-threaded) |
| **HTTP Client (`net/http`)** | Full TCP/TLS/HTTP1/2/3 | **Bridged** via browser `fetch()` (`roundtrip_js.go`) | **Unsupported out-of-the-box** (needs host extensions or WASI Preview 2 adapters) |
| **Raw Sockets (`net`)** | Full TCP/UDP/Unix sockets | **Unsupported** (use WebSockets/WebRTC via `syscall/js`) | **Mostly unsupported** (`wasip1` lacks `socket`/`connect`/`bind`; preopened fds or extensions like `stealthrocket/net` only) |
| **Filesystem (`os`, `io/fs`)** | Full OS filesystem | **Stubbed (`ENOSYS`)** in browsers; **bridged to Node `fs`** in Node.js | **Real but sandboxed** (capability-based: host `--dir` preopened dirs only) |
| **Timers (`time`)** | OS monotonic clock/timers | **Bridged** to JS `setTimeout` / `performance.now` | **Real** via WASI `clock_time_get` & `poll_oneoff` |
| **Randomness (`crypto/rand`)** | OS CSPRNG | **Real** via `crypto.getRandomValues` | **Real** via WASI `random_get` |
| **`os/exec`** | Full subprocesses | **Unsupported** | **Unsupported** |
| **`cgo`** | Full C interop | **Unsupported** | **Unsupported** |
| **OS Signals & CPU `pprof`** | Full signals & CPU sampling | **Unsupported** (heap/goroutine profiles still work) | **Unsupported** |
| **Host FFI** | `cgo` / syscalls | `syscall/js` + `go:wasmimport` / `go:wasmexport` | `go:wasmimport` + `go:wasmexport` (reactor/library mode since Go 1.24) |

### Full-Powered Features
- **Core Language & Pure-Go Stdlib:** Generics, Swiss Tables maps, `encoding/json/v2`, `crypto/*` (including `mlkem`/`mldsa`), `math`, `regexp`, `reflect`, `compress/*`, `text/template`, `embed`, etc. compile cleanly to Wasm.
- **Real Goroutine Concurrency Semantics:** Full Go runtime, growable stacks, channels, `select`, `sync.Mutex`, and `context` run inside the `.wasm` binary (not faked into JS Promises)—just multiplexed onto one thread.
- **Full Go Memory Manager & GC:** Runs in Wasm linear memory (Go does **not** use WasmGC).
- **WASI Capability-Scoped Filesystem (`wasip1`):** `os.Open`, `os.Root`, and file I/O work genuinely inside host-granted `--dir` directories.
- **Host Interop (`go:wasmimport` / `go:wasmexport`):** Bidirectional host calls and WASI reactor/library mode (`-buildmode=c-shared`, Go 1.24+).
- **Cryptographic Randomness:** Backed by host CSPRNG (`crypto.getRandomValues` / WASI `random_get`).

### Faked, Emulated, or Degraded Features
- **Multithreading (`GOMAXPROCS`):** Forced to 1 thread. Setting `runtime.GOMAXPROCS(N)` gives zero CPU parallelism inside a single Wasm instance. For multi-core work in browsers, spawn multiple **Web Workers**, each hosting its own isolated Go Wasm instance.
- **Cooperative-Only Preemption:** No `sysmon` thread or OS signals exist in Wasm. Goroutines yield only at safepoints (channel ops, I/O, allocations, `time.Sleep`, `runtime.Gosched()`, function prologues). Tight CPU loops without calls or allocations will **freeze the browser tab or Wasm host thread**.
- **Goroutine Context Switching:** Historically emulated via stack unwind/resume glue (larger binaries, call overhead). **Go 1.28** introduces **experimental native WebAssembly stack switching** (`GOWASM`), compiling goroutine switches directly to Wasm suspend/resume instructions (requires runtime opt-in such as Wasmtime `-W stack-switching=y`).
- **Background Goroutines Pause Between Exported Calls:** When calling into Go via `go:wasmexport`, spawned background goroutines suspend as soon as the exported function returns control to the host, resuming only on the next host call.
- **HTTP & FS in `js/wasm`:**
  - `net/http.DefaultTransport` is bridged onto JS `fetch()` (`src/net/http/roundtrip_js.go`), subject to browser CORS and streaming rules; `http.ListenAndServe` cannot run in a browser.
  - Filesystem APIs return `ENOSYS` stubs in browsers, while Node.js bridges them to Node's `fs` module.
- **`sync/atomic`:** Compiles and runs, but operates on a single thread without multi-core synchronization.

### Unsupported Features
- True multi-core threads / Wasm threads (`SharedArrayBuffer` / `pthread`) inside a single Go Wasm runtime instance.
- Raw TCP/UDP sockets (`net.Dial`, `net.Listen`) in browsers and standard `wasip1`.
- Subprocesses (`os/exec`), OS signals (`os/signal`), `cgo`, Go `plugin`, and signal-driven CPU `pprof` sampling.

### Design Notes for Go Web Frameworks
If building a modern Go web framework targeting server + Wasm/edge environments:
- **Server-side stdlib baseline (Go 1.22–1.28):** Built-in `net/http.ServeMux` method/wildcard routing, `log/slog`, `os.Root` for safe static-file serving, `encoding/json/v2` for fast strict JSON, `testing/synctest` for deterministic concurrency tests, `goroutineleak` & `procmem` profiles, and HTTP/2 idle connection parking (Go 1.28).
- **Isomorphic / Wasm-friendly architecture:** Keep routing, templating, state, validation, and serialization pure Go so they compile cleanly to both native servers and `js/wasm` / `wasip1/wasm32`; isolate transport (HTTP server vs. `fetch`/WebSockets/WASI host bindings) and storage behind interfaces; offload heavy browser compute to dedicated Web Workers or insert explicit yield points in long loops.
