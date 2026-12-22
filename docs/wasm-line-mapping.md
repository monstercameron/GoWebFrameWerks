# Mapping Go Wasm positions to Go source lines

`cmd/fw/internal/wasmsym` maps a position in a Go `js/wasm` module, the
function index and byte offset that Chrome reports as
`wasm-function[N]:0xOFF`, to the Go frames at that position: function, file
and line. It reads the module's Go line table (`pclntab`), so it needs no DWARF
and works on `-s -w` builds.

This page records how precise the mapping is, what it cannot do, and which Go
releases it reads.

## Supported Go releases

| Release | Status |
| --- | --- |
| go1.25.x | mapped; golden tests pass (dev and `-s -w`) |
| go1.26.x | mapped; golden tests pass (dev and `-s -w`), `FW_WASMSYM_ALL=1` |
| go1.27.x | mapped; golden tests pass (dev and `-s -w`) |
| go1.28rc1 | **refused** with `Go release go1.28rc1 is not supported` |
| go1.24 and older | refused (the pclntab layout differs) |

go1.28rc1 changed the Wasm PC encoding. The linker now sets the function value
to `1<<63 + PC_F<<16` and adds a call_indirect table handle. The functab entries
start at 0 instead of `0x1000`, so the mapping does not apply. Callers should
fall back to the unmapped Wasm output, with the error text as the reason, until
the encoding is read.

## Method

Measured by `TestMeasureCoarseness` (`cmd/fw/internal/wasmsym/measure_test.go`).
The test is gated: it runs only when `FW_WASMSYM_MEASURE` lists `.wasm` paths.

```sh
# build each module with the toolchain under test (repo root, the framework module)
GOTOOLCHAIN=go1.27.5 GOOS=js GOARCH=wasm go build -o $D/app.wasm ./bench/hydration/client
GOTOOLCHAIN=go1.27.5 GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o $D/app.stripped.wasm ./bench/hydration/client
# measure
FW_WASMSYM_MEASURE=$D/a.wasm,$D/b.wasm go test -count=1 -v -run TestMeasureCoarseness ./cmd/fw/internal/wasmsym
```

For every Go function with code, every instruction is passed to `Lookup`.
An instruction is one of two kinds:

- **exact**: a call whose return address is a Go resume point. `Lookup`
  returns the call's own line (`Frame.Exact`).
- **block-granular**: any other instruction. `Lookup` returns the block's last
  source line, and `Frame.Lines` lists every distinct line of the block.

The "one-line blocks" share counts block-granular instructions whose block
holds one source line, so their reported line is the only line.

Modules, all built by this repo with the toolchains shown:

| Module | Source | Toolchain |
| --- | --- | --- |
| `bench_hydration_client` | `bench/hydration/client` | go1.25.5, go1.27.5 (dev and `-s -w`) |
| `bench_vs-react_fw` | `bench/vs-react/fw` | go1.25.5, go1.27.5 |
| `bench_e2e_client` | `bench/e2e/client` | go1.25.5, go1.27.5 |

## Results

| Module | Go | Functions with code | Instructions | Calls | Exact calls | Block-granular instrs | One-line blocks | Lines per block (2-3 / 4-7 / 8+) | Max lines | Lookup errors |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- | ---: | ---: |
| hydration | 1.25.5 | 2723 | 1,461,223 | 24,896 | 16,382 (65.8%) | 1,444,841 | 74.4% | 306,596 / 56,951 / 6,034 | 14 | 0 |
| hydration `-s -w` | 1.25.5 | 2723 | 1,461,223 | 24,896 | 16,382 (65.8%) | 1,444,841 | 74.4% | 306,596 / 56,951 / 6,034 | 14 | 0 |
| hydration | 1.27.5 | 2609 | 1,453,054 | 24,620 | 16,332 (66.3%) | 1,436,722 | 73.1% | 316,300 / 63,142 / 6,850 | 15 | 0 |
| hydration `-s -w` | 1.27.5 | 2609 | 1,453,054 | 24,620 | 16,332 (66.3%) | 1,436,722 | 73.1% | 316,300 / 63,142 / 6,850 | 15 | 0 |
| vs-react/fw | 1.25.5 | 2807 | 1,497,363 | 25,561 | 16,640 (65.1%) | 1,480,723 | 74.8% | 310,186 / 56,958 / 6,034 | 14 | 0 |
| vs-react/fw | 1.27.5 | 2667 | 1,484,100 | 25,135 | 16,539 (65.8%) | 1,467,561 | 73.4% | 321,266 / 62,944 / 6,850 | 15 | 0 |
| e2e client | 1.25.5 | 3687 | 2,020,768 | 33,349 | 21,707 (65.1%) | 1,999,061 | 74.8% | 417,939 / 76,299 / 8,631 | 14 | 0 |
| e2e client | 1.27.5 | 4060 | 2,406,320 | 38,300 | 25,257 (65.9%) | 2,381,063 | 73.9% | 516,932 / 94,673 / 9,604 | 15 | 0 |

Notes on the table:

- Exact positions are about 1% of all instructions (the calls). The other
  99% are block-granular.
- The `-s -w` rows equal the dev rows: the pclntab is not stripped, so the
  mapping does not depend on the name section.
- Every module has one function without code, `go:buildid`. It is skipped
  because its pc-value table covers no blocks. No function with code is skipped.
- Before the entry fix, about 5% of instructions (prologue and dispatch
  before the first resume point) returned `has no segment`. They now map to
  the function's entry block, PC_B 0, block-granular.

## What the numbers show

- **Calls are precise.** About two thirds of calls resume from a Go resume
  point and give the exact source line of the call. Stacks built from
  `Lookup` on callers are exact for those frames.
- **Non-call positions are block-granular.** A breakpoint can stop at any
  instruction, but the line it reports is the block's line. About three
  quarters of those blocks hold one source line, so the line is certain for
  them. The rest hold 2 to 15 lines. Within one block, Go does not record
  which instruction is which line.
- **The coarseness is per block.** Blocks reach 575 instructions in the
  hydration build and 2478 in the e2e build, so a single line covers a lot of
  Wasm. For a block with several lines, `Frame.Line` is the block's last line,
  not the one the user is on.
- **The mapping is stable across the two toolchains tested.** The shares move
  by under two points between go1.25.5 and go1.27.5.

## Not verified

- Precision of the block-granular line against ground truth. The golden tests
  check only the exact (call) positions against `runtime.CallersFrames` and
  panic tracebacks. The one-line share is the share where the line is
  unambiguous, not a measured error rate.
- wasm-opt modules. No binaryen is installed here, so post-optimised modules
  were not tested. Their function indices are renumbered and the name section
  is usually stripped, so they are expected not to map.
- go1.26.0 numbers are not in the table; the golden test covers it only with
  `FW_WASMSYM_ALL=1`.
