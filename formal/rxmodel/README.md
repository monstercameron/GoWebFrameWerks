# Formal Reactivity Semantics & Differential Model-Checking Suite (`gowebframewerks/rx`)

This package provides a formal specification, an executable zero-dependency reference interpreter, and a differential model-checking & fuzzing suite for GoWebFrameWerks's 2-phase push–pull reactivity engine (`rx/runtime.go` and `rx/signal.go`).

## Files

- [`RxScheduler.tla`](./RxScheduler.tla) — Complete TLA+ formal specification of the 2-phase push–pull scheduler, lazy memos with early cutoff and dynamic branch switching, synchronous `WatchSync` topological flushing, nested `Batch` coalescing, and hierarchical `Owner` disposal.
- [`RxScheduler.cfg`](./RxScheduler.cfg) — TLC bounded model-checking configuration (3 signals, 3 memos, 3 watches, 3 owners) checking all safety invariants.
- [`model.go`](./model.go) — Pure Go stdlib-only executable reference interpreter (`package rxmodel`) directly implementing the TLA+ state machine and verifying all formal invariants via `VerifyInvariants()` after every transition.
- [`diff_fuzz_test.go`](./diff_fuzz_test.go) — Differential test suite and native Go fuzzer driving `rxmodel.Model` and real `gowebframewerks/rx` in lockstep across targeted diamond/cleanup scenarios, 250 randomized reactive DAGs, and arbitrary fuzzed operation streams.

## Modeled Semantics

1. **Signals (`Signal[int]`)**: Equality cutoff (`next == prev` is a no-op), monotonic version counters, and inbox buffering when mutated during an active flush or computation evaluation.
2. **2-Phase Push–Pull Memos (`StateClean`, `StateCheck`, `StateDirty`, `StateDisposed`)**:
   - Push phase marks direct signal subscribers `StateDirty` and propagates `StateCheck` through memo subscribers without executing memos.
   - Pull phase lazily evaluates dirty memos on read (`Get`/`Peek`) or during dependency checks, applying **early cutoff** when recomputation yields an equal value (keeping version unchanged so clean/check dependents skip execution).
   - Dynamic conditional branches automatically unlink stale dependency edges on re-execution.
   - Cycle detection enforces `MaxFlushIterations = 100` (`FW-RX-CYCLE`).
3. **Deterministic Synchronous `WatchSync` Queue**: Min-heap ordered strictly by `(ownerDepth ASC, creationID ASC)`.
4. **Hierarchical `Owner` Tree & LIFO Cleanups**:
   - Post-order cascading disposal (newest child owners before parents; newest computations first; `Track.OnCleanup` LIFO before `Owner.OnCleanup` LIFO).
   - All subtree owners and computations are marked disposed before any cleanup runs, and computations disposed mid-flush never execute.
5. **Nested `Batch` Coalescing**: Multiple `Set` updates across nested batches coalesce into a single topological flush when the outermost batch exits.

## Formal Safety Invariants

| Invariant | Property Verified |
| --- | --- |
| `InvGlitchFree` | No computation ever observes an inconsistent mix of old and new values in a diamond DAG; every clean, alive memo matches the pure mathematical snapshot of current signals. |
| `InvTopoOrder` | Within any uninterrupted flush wave segment, shallower `ownerDepth` / earlier `creationID` computations strictly precede deeper / later dirty computations. |
| `InvCleanDisposal` | Disposing an owner cascades to all descendants; no disposed owner or computation ever executes or retains active dependency edges. |
| `InvEarlyCutoff` | Recomputing a memo to an unchanged value does not increment its version; downstream `StateCheck` computations whose dependencies kept the same versions return to `StateClean` without executing. |
| `InvCleanupLIFO` *(Go model)* | Both `Track.OnCleanup` and `Owner.OnCleanup` execute in strict LIFO order. |

> **Resolved finding (disposed `Memo.Get`/`Peek`):** During v1.0 development, `formal/rxmodel` uncovered a nil-pointer dereference in `rx/signal.go` where `finishDispose()` cleared `c.rt = nil` while `Memo.Get` unconditionally acquired `m.comp.rt.mu.Lock()`. That bug was fixed before `v1.0.0` (keeping `c.rt` immutable after creation and guarding `c.disposed.Load()` / `c.rt == nil`), verified by `TestCrossRuntimeMemoDisposeConcurrency` and `TestMemoCycleDetection` in `rx/`.

## Running TLC Model Checking

TLC runs automatically in CI on every push and pull request via the `tla-tlc` job in [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml).

To run TLC locally, install TLA+ Tools (`tla2tools.jar` or `tlc` CLI) and run:

```bash
tlc RxScheduler.tla -config RxScheduler.cfg
```

Or directly via Java:

```bash
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -config formal/rxmodel/RxScheduler.cfg formal/rxmodel/RxScheduler.tla
```

## Running the Go Differential Verifier & Fuzzer

From the repository root:

```bash
# Run targeted diamond/cleanup verification + 250 randomized DAG differential tests
go test -v -count=1 ./formal/rxmodel

# Run the native Go differential fuzzer (e.g. 10 seconds)
go test -fuzz=FuzzRxAgainstFormalModel -fuzztime=10s ./formal/rxmodel
```
