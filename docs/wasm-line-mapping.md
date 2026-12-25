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
start at 0 instead of `0x1000`, so the mapping does not apply. The callers
differ in what they do:

- `fw_cpu_profile` keeps the Wasm names and adds the reason to `warnings`.
- `fw_wasm_debug` refuses with the reason as its error. It has no unmapped
  output to fall back to, since without the line table it cannot place a
  breakpoint.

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
| hydration | go1.25.5 | 2723 | 1,461,223 | 24,896 | 16,382 (65.8%) | 1,444,841 | 74.4% | 306,596 / 56,951 / 6,034 | 14 | 0 |
| hydration `-s -w` | go1.25.5 | 2723 | 1,461,223 | 24,896 | 16,382 (65.8%) | 1,444,841 | 74.4% | 306,596 / 56,951 / 6,034 | 14 | 0 |
| hydration | go1.27.5 | 2609 | 1,453,054 | 24,620 | 16,332 (66.3%) | 1,436,722 | 73.1% | 316,300 / 63,142 / 6,850 | 15 | 0 |
| hydration `-s -w` | go1.27.5 | 2609 | 1,453,054 | 24,620 | 16,332 (66.3%) | 1,436,722 | 73.1% | 316,300 / 63,142 / 6,850 | 15 | 0 |
| vs-react/fw | go1.25.5 | 2807 | 1,497,363 | 25,561 | 16,640 (65.1%) | 1,480,723 | 74.8% | 310,186 / 56,958 / 6,034 | 14 | 0 |
| vs-react/fw | go1.27.5 | 2667 | 1,484,100 | 25,135 | 16,539 (65.8%) | 1,467,561 | 73.4% | 321,266 / 62,944 / 6,850 | 15 | 0 |
| e2e client | go1.25.5 | 3687 | 2,020,768 | 33,349 | 21,707 (65.1%) | 1,999,061 | 74.8% | 417,939 / 76,299 / 8,631 | 14 | 0 |
| e2e client | go1.27.5 | 4060 | 2,406,320 | 38,300 | 25,257 (65.9%) | 2,381,063 | 73.9% | 516,932 / 94,673 / 9,604 | 15 | 0 |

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

## What the browser reports

Chrome gives a Wasm position as the function's name and a byte offset in the
module. Two kinds of position reach the tools:

- **A CPU sample** (`fw_cpu_profile`). In the browser runs checked, Chrome
  reports each Wasm sample at the function's start, which is before its first
  instruction. The line is therefore the function's entry line, not the line
  that burnt the time. `fw_cpu_profile` returns the Go `file` and `line` of that
  entry, and `go tool pprof` shows the function with the same position.
- **A paused stack** (`fw_wasm_debug`). A pause is at an instruction. The
  innermost frame is block-granular, and the other frames are at calls, which
  are exact.

## Crash traces in `fw dev`

A console entry that holds Wasm positions is rewritten by the dev server before
it is stored: each stack frame at a position becomes `pkg.Func` with the Go file
and line (an inlined call gives one frame for each function), and a
`wasm-function[N]:0xOFF` written in the text, such as in `Error.stack`, becomes
`pkg.Func (file.go:line)`. A position that does not map stays as it was.
`fw_console` and `fw_crash_report` read those entries. `TestConsoleMapsWasmFrames`
checks a managed browser and a tab a person opened.

The module is the one of the build the page runs, not the newest one: the store
records the module file each page fetched (`app.<hash>.wasm`) and keeps it with
the script that logged. The dev build keeps the current and the previous module,
and the dev server keeps two parsed. A frame of an older build stays as it was.
During a hot swap, an instance that logs for the first time after the new module
was fetched is mapped with the new one.

**The browser's Wasm stack is not the Go stack.** Go unwinds the Wasm stack on
every goroutine switch and stack growth, and enters a function again only when
its callee returns. A recovered panic is logged after that, so the browser stack
of the log starts at the recovery and has none of the frames that panicked. The
file and line of a panic therefore come from Go's own trace. In `fwdev` builds
the recovered-panic log and the runtime error overlay now include that trace,
from the `panic` call down, with the line of each call. Go writes it from the
same line table, so it needs no mapping. `fw_crash_report` puts its frames in
`stack.app`, and `where` names the innermost one. `TestAgentBridgeContract`
panics through `outerPicks`, `sumPicks` (three calls of `pick` on three lines)
and `pick`, and checks the line of the call that failed. An unhandled panic in
a plain goroutine already prints Go's trace.

## fw_wasm_debug (part 3)

`fw_wasm_debug {file, line, actions?, timeoutMs?, step?, stepInto?, memory?}` sets breakpoints at the
line, runs the optional actions, waits up to `timeoutMs` (default 5000, at most
30000) for a pause, reads the stack, removes the breakpoints and resumes the
page. The page is therefore never left paused, and the call returns whether or
not it paused.

Each breakpoint is at the first instruction of a block of the line, or at a
call that resumes at the line. The breakpoint offsets come from `wasmsym`
(`Breakpoints`), so they follow the same map as the stacks. The page must be
running the module the dev build wrote: the tool compares the page's Wasm
bytecode, from `Debugger.getWasmBytecode`, with that module, and fails with a
reload hint when they differ.

| Requirement from #145 | Status | Evidence |
| --- | --- | --- |
| `break {file, line}` to Wasm breakpoints | built, block-granular | `TestBreakpointsReachTheLine` (go1.25.5 and go1.27.5): every offset reports the line. `TestAgentBridgeContract` breaks at `ui/app.go:109` in a click handler and pauses in `burnCPU` |
| `continue` | built (the call resumes the page) | the contract test's click finishes after the resume (`drive.passed`) |
| `stack` as Go frames with `file:line` | built | the paused stack in the contract test: `app/ui.burnCPU` at `ui/app.go:109`, then the click handler `app/ui.HomePage.func8` at line 70, then the framework's handler frames, all with Go file and line |
| timeout and self-resume | built | the contract test's `timeoutMs: 300` case: no pause, breakpoints removed, `resumed: false` |
| `step` by Go line | built, block-granular | the contract test steps `stepThree` over three lines, steps into `stepOne`, and steps in a one-line loop |
| `memory {addr, len}` | built | the contract test reads 32 bytes at a pause and refuses a range outside the memory |
| locals | **not possible from this data** | The line table has no variable names, types or locations. The pointer maps in `funcdata` name frame slots, not variables (see Pointer liveness maps) |

### Stepping

`step: N` (at most 20) steps the page from the pause by Wasm instructions, with
`Debugger.stepOver`, or `Debugger.stepInto` when `stepInto` is true, and ends a
step at the first position that **cannot be the line it started on**, or is in
another function. Calls into the Go runtime (allocation, write barriers, stack
growth) are stepped out of, not reported. Each stop has `function`, `file`,
`line`, `exact`, the `lines` of its block when not exact, and the instructions
it took. `steps` and `stepStopped` are in the result, `stack` is the stack
before the first step, and the page resumes afterwards.

Where this is imprecise:

- A stop that is not at a call is block-granular. A one-line block is certain.
  With several lines, `line` is the block's last line and `lines` lists them all:
  the page may be on any.
- Lines that share a block and have no call between them cannot be told apart, so
  a step passes over them together. A line with a call is told apart, because a
  call resumes from its own position.
- Entering a function, the first stop is its first block, which can also hold
  the `func` line.
- A loop on one line has no other line to reach. Stepping costs one browser round
  trip for each instruction (about 600 a second in the run that recorded this
  page), so the steps give up after 10 s, or 20000 instructions, and say so in
  `stepStopped`. A click in `actions` waits for its handler, so a run that
  steps for long can report that click as failed even though it ran.
- If the goroutine switches during a step, Go unwinds the Wasm stack and the next
  stop can be in a caller. This was not tested.

### Memory

`memory: {addr, len}` returns `len` bytes (at most 4096) of the instance's linear
memory at the pause, as hexadecimal. The paused frame's `module` scope exposes
the `WebAssembly.Memory`, which `Runtime.callFunctionOn` reads. It is raw page
memory: whatever the Go heap holds there, passwords and tokens included, and
nothing redacts it. It exists only for a managed browser of `fw dev`. A range
outside the memory gives a warning and no `memory`.

A line with no code is refused, not silently skipped. For example line 110
of the fixture's `burnCPU`, the statement inside the loop, has no entry in the
line table, because the table has no position for that line: the code
is reported as line 109, the loop's line.

## Pointer liveness maps

`funcdata` holds what the garbage collector needs, and it was read from a
go1.27.5 module for a function that keeps three `*T` results across calls and
has a `[4]*T` array passed by address:

| Data | What was read |
| --- | --- |
| `LocalsPointerMaps` | 5 bitmaps of 7 bits, one bit for each pointer-sized word of the frame's locals |
| `PCDATA_StackMapIndex` | the bitmap in force for each block: none (-1) before the first call, then one for each call's block |
| `ArgsPointerMaps` | 5 bitmaps of 0 bits: the function has no arguments |
| `StackObjects` | 1 record: the array, at frame offset -40, 32 bytes, all of them pointers |

So the answer for pointers is narrow. At a call, the data says **which words of
a frame hold live pointers**, and for a variable whose address is taken, its
offset and size. With the frame's stack pointer and the `memory` read, those
words give raw addresses. It does not give:

- which variable a word is: there are no names or types, and the compiler reuses
  a word for other values;
- what an address points to, or how long the value is;
- any variable that holds no pointer, or a pointer that is dead, or that lives
  only in a WebAssembly local, which is not in linear memory;
- anything at a pause that is not at a call: the bitmap in force is that of an
  earlier call.

`fw_wasm_debug` does not use it. Reading a slot also needs the stack pointer, a
WebAssembly global of the instance, and reading it from the browser was not
tried.

## Results of #142 (fw_cpu_profile)

`fw_cpu_profile` maps each Wasm frame with `Lookup` and reports the Go
`file` and `line` of the function in `top` and `appTop`. A function whose
samples fall on several lines is one entry, with the line of its heaviest
sample. A module that cannot be read gives `warnings` with the reason, and the
profile keeps the Wasm names. Go releases the line table does not read
(go1.28rc1) take the same path.

`TestAgentBridgeContract` checks the fixture's `burnCPU`: its file ends in
`ui/app.go` and its line is inside the function (`line 106` in the run that
recorded this page).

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
