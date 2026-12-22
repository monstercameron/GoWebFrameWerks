# Formal Reactivity Semantics & Differential Model-Checking Suite (`gowebframewerks/rx`)

This package provides a formal specification, an executable zero-dependency reference interpreter, and a differential model-checking & fuzzing suite for GoWebFrameWerks's 2-phase push–pull reactivity engine (`rx/runtime.go` and `rx/signal.go`).

## Files

- [`RxScheduler.tla`](./RxScheduler.tla) — Complete TLA+ formal specification of the 2-phase push–pull scheduler, lazy memos with early cutoff and dynamic branch switching, synchronous `WatchSync` topological flushing, nested `Batch` coalescing, and hierarchical `Owner` disposal.
- [`RxScheduler.cfg`](./RxScheduler.cfg) — TLC bounded model-checking configuration (3 signals, 3 memos, 3 watches, 3 owners) checking all safety invariants.
- [`RxInbox.tla`](./RxInbox.tla) — TLA+ formal specification extending the reactivity model with `RuntimeGoroutine` vs `WorkerGoroutines`, a buffered FIFO cross-goroutine mutation inbox, direct runtime writes, and atomic FIFO inbox drain before memo/effect propagation (TST-3 / STATE-12).
- [`RxInbox.cfg`](./RxInbox.cfg) — TLC bounded model-checking configuration verifying `NoLostWrites`, `FIFOOrderingPerSender`, `ReadAfterWriteOnRuntime`, `GlitchFreeAfterInboxFlush`, and `DisposedOwnerSilence`.
- [`RxAsync.tla`](./RxAsync.tla) — TLA+ formal specification of asynchronous reactive primitives `Resource` (source key changes, `Loading`/`Pending`/`Refreshing`, generation-tagged out-of-order fetch completion, stale response rejection, `Refetch`, `Cancel`, `Owner.Dispose`) and `Action` (`Run`, `Pending`, `Success`/`Error`, monotonic submission generation, `Reset`, `Owner.Dispose`) (TST-3).
- [`RxAsync.cfg`](./RxAsync.cfg) — TLC bounded model-checking configuration verifying `TypeOK`, `NoStaleResourceOverwrite`, `NoStaleActionOverwrite`, `DisposedNeverMutatesState`, and `ConsistentLoadingFlag`.
- [`model.go`](./model.go) — Pure Go stdlib-only executable reference interpreter (`package rxmodel`) directly implementing the TLA+ state machine and verifying all formal invariants via `VerifyInvariants()` after every transition.
- [`diff_fuzz_test.go`](./diff_fuzz_test.go) — Differential test suite and native Go fuzzer driving `rxmodel.Model` and real `gowebframewerks/rx` in lockstep across targeted diamond/cleanup scenarios, 250 randomized reactive DAGs, and arbitrary fuzzed operation streams.
- [`rxasync_test.go`](./rxasync_test.go) — Exhaustive finite-state BFS verifier (~96k distinct states matching `RxAsync.cfg`) plus deterministic and randomized differential property tests executing 2,000+ interleaved `Resource` and `Action` traces against both the pure-Go reference model and real `rx.NewResource` / `rx.NewResourceSource` / `rx.NewAction`.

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

> **Resolved finding (disposed `Memo.Get`/`Peek`):** During early development, `formal/rxmodel` uncovered a potential nil-pointer dereference in `rx/signal.go` if `finishDispose()` cleared `c.rt` while `Memo.Get` acquired `m.comp.rt.mu.Lock()`. That issue is resolved: `c.rt` stays immutable after creation and `Memo.Get`/`Peek` guard `c.disposed.Load()` and `c.rt == nil` cleanly (verified by `TestCrossRuntimeMemoDisposeConcurrency` and `TestMemoCycleDetection` in `rx/`).

## Verified TLC Model-Checking Results

Latest verified exhaustive breadth-first search run for `RxScheduler.tla` (TLC2 Version 2026.12.16.022133, 4 workers):`TLC2 Version 2026.12.16.022133`, 4 workers):

- **States generated:** `884,834`
- **Distinct states found:** `96,057` (`0` states left on queue)
- **Complete state graph depth:** `19`
- **Invariant violations / errors:** `0` (`InvGlitchFree`, `InvTopoOrder`, `InvCleanDisposal`, `InvEarlyCutoff`)

## Running TLC Model Checking

TLC model checking is verified **locally / on-demand** rather than in GitHub Actions (keeping CI lightweight without a JVM/TLA+ state-space job), with the verified `RxScheduler.tla` result (`884,834` states generated, `0` errors) recorded in the run log, not committed to the repository. Meanwhile, Go's executable reference interpreter and differential fuzz suite (`./formal/rxmodel`, including the `FuzzRxAgainstFormalModel` seed corpus) run automatically on every CI push and pull request via `go test ./...` in [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml).

To run TLC locally for all three specifications, install TLA+ Tools (`tla2tools.jar` or `tlc` CLI) and run:

```bash
# 2-phase push-pull scheduler model
tlc RxScheduler.tla -config RxScheduler.cfg

# Cross-goroutine inbox and read-after-write model
tlc RxInbox.tla -config RxInbox.cfg

# Async Resource & Action generation/disposal model
tlc RxAsync.tla -config RxAsync.cfg
```

Or directly via Java from the repository root:

```bash
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -config formal/rxmodel/RxScheduler.cfg formal/rxmodel/RxScheduler.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -config formal/rxmodel/RxInbox.cfg formal/rxmodel/RxInbox.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -config formal/rxmodel/RxAsync.cfg formal/rxmodel/RxAsync.tla
```

## Running the Go Differential Verifier & Fuzzer

From the repository root:

```bash
# Run targeted diamond/cleanup verification + 250 randomized DAG differential tests
go test -v -count=1 ./formal/rxmodel

# Run the native Go differential fuzzer (e.g. 10 seconds)
go test -fuzz=FuzzRxAgainstFormalModel -fuzztime=10s ./formal/rxmodel
```

## Cross-Goroutine Inbox & Read-After-Write Semantics (STATE-12)

GoWebFrameWerks's reactive engine (`rx/signal.go`, `rx/runtime.go`) isolates scheduler state per `*rx.Runtime` while permitting concurrent `Signal.Set` mutations from both the UI/runtime goroutine and background goroutines (`app.Go`, `rx.After`/`rx.Every` timers, and RPC callbacks).

### Exact Visibility Guarantees

| Caller Context | `Signal.Get` / `Signal.Peek` after `Set(v)` returns | Derived `Memo.Get` / `Memo.Peek` | `WatchSync` / `Effect` Execution |
| --- | --- | --- | --- |
| **UI / Runtime goroutine (idle, unbatched)** | **Immediate:** reflects `v` (unless superseded by a later concurrent write). | **Immediate:** dirty memos pull lazily on read or during the synchronous flush before `Set` returns. | **Synchronous:** runs in `(ownerDepth ASC, creationID ASC)` order before `Set` returns. |
| **UI / Runtime goroutine (inside `rx.Batch`)** | **Immediate:** reflects `v` immediately on the next line inside the batch. | **Immediate on pull:** `Memo.Get`/`Peek` evaluates lazily against the latest signal snapshot. | **Deferred & coalesced:** runs once in topological order when the outermost `Batch` exits. |
| **UI / Runtime goroutine (re-entrant inside `WatchSync`/`Effect` during flush)** | **Immediate:** `s.val` and `s.ver` update synchronously under `s.mu` before `Set` returns. | **Consistent after drain:** `Memo.Get`/`Peek` drains `rt.inbox` before pulling. *(Calling `Set` inside a `Memo` panics with `FW-RX-MEMO-WRITE` in dev builds.)* | **Inbox-buffered FIFO:** subscriber notifications append to `rt.inbox` and are drained atomically in FIFO order by the active flush loop before the next computation runs. |
| **Background goroutine (`app.Go`, `rx.After`/`rx.Every` timers, RPC callbacks)** | **Immediate to subsequent reads:** `s.val`/`s.ver` update atomically under `s.mu` (`!js \|\| !wasm`; zero-cost cooperative scheduling on single-threaded `js/wasm`). Concurrent writers are linearized per signal. | **Consistent on read or post-flush:** if the target runtime was flushing or evaluating a memo, notifications buffer in `rt.inbox`; `Memo.Get`/`Peek` and `rt.Flush()` drain `rt.inbox` atomically in FIFO order before evaluating memos. | **Drained on target runtime:** if the target runtime is idle and unbatched, `Set` flushes under `rt.mu`; if busy (`flushing` or `evaluating > 0`), notifications buffer in `rt.inbox` and are drained atomically in FIFO order before the flush completes (or on `EndBatch` / explicit `rt.Flush()`). |

### Concurrency & Lifecycle Contracts

1. **No Lost Writes (`NoLostWrites`):** Every acknowledged `Signal.Set(v)` is either buffered in the runtime inbox awaiting drain or already applied; once `Flush()` completes (inbox empty, not flushing), every acknowledged write has been applied and each signal reflects its latest applied write.
2. **Per-Sender FIFO Ordering (`FIFOOrderingPerSender`):** Two sequential writes from the same goroutine are never buffered or applied out of order. Writes from *distinct* goroutines may interleave arbitrarily across the mutex/inbox boundary, and the runtime serializes them deterministically when draining.
3. **Read-After-Write on the Runtime Goroutine (`ReadAfterWriteOnRuntime`):** After `sig.Set(v)` returns on the runtime goroutine—or after `rt.Flush()` completes with an empty inbox—`sig.Get(t)` and `sig.Peek()` reflect `v` unless superseded by a strictly later write to `sig`.
4. **Glitch-Free Convergence After Inbox Drain (`GlitchFreeAfterInboxFlush`):** `Flush` drains pending inbox entries atomically in FIFO order before propagating memos and effects, ensuring every derived memo agrees with its dependencies after flush and no effect observes a torn diamond snapshot.
5. **Disposed Owner Silence (`DisposedOwnerSilence`):** Disposing an `Owner` cascades to all descendants, marks owned computations `stateDisposed`, unlinks dependency edges, and removes disposed effects from the flush queue. Queued inbox writes drained after disposal never execute effects belonging to disposed owners. In addition, `app.Go` and `rx.After`/`rx.Every` check `ctx.Err()` and `owner.Disposed()` prior to invoking callbacks.

### Formal Model (`RxInbox.tla` / `RxInbox.cfg`)

[`RxInbox.tla`](./RxInbox.tla) formally models `RuntimeGoroutine` vs `WorkerGoroutines`, the buffered cross-goroutine mutation inbox, direct runtime writes, atomic FIFO inbox drain during `Flush`, nested `Batch` coalescing, and idle/mid-flush `Owner` disposal.

| Invariant | Property Verified in `RxInbox.cfg` |
| --- | --- |
| `NoLostWrites` | Every acknowledged write is conserved (in `inbox` or `appliedLog`) and reflected in `sigVal` after flush completes. |
| `FIFOOrderingPerSender` | Two writes from the same sender goroutine are never buffered or applied out of order. |
| `ReadAfterWriteOnRuntime` | After `Set(s, v)` returns on `RuntimeGoroutine` (or after `Flush()` completes), `Get(s)` reflects `v` unless superseded by a later applied write. |
| `GlitchFreeAfterInboxFlush` | Every clean memo matches `IdealMemoVal`, every alive memo is clean and agrees with its dependencies after inbox flush completes, and every effect observes an atomic snapshot. |
| `DisposedOwnerSilence` | Disposed owners cascade cleanly, retain no active edges or queue entries, and never execute effects from queued inbox writes. |

To model-check `RxInbox.tla` locally with TLA+ Tools:

```bash
tlc RxInbox.tla -config RxInbox.cfg
# or via Java:
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -config formal/rxmodel/RxInbox.cfg formal/rxmodel/RxInbox.tla
```

## Async `Resource` & `Action` Formal Model (`RxAsync.tla` / `RxAsync.cfg`)

[`RxAsync.tla`](./RxAsync.tla) formally models GoWebFrameWerks's asynchronous reactive primitives (`rx/async.go`):

- **`Resource` (`rx.NewResource` / `rx.NewResourceSource`)**: Reactive source key changes transition into `Pending` (or `Refreshing` when `WithKeepPrevious()` is enabled and a prior value exists), increment a monotonic request generation (`reqID`), cancel the prior context, and reject any out-of-order stale completion (`respGen # curGen`) so older responses never overwrite newer `Ready`, `Errored`, or `Loading` states. `Refetch`, `Cancel` (returns an in-flight Resource to its last settled state: `Ready` with the previous value, else `Unresolved`), and `Owner.Dispose` (freezes the state) are modeled with full late-response arrival. `WithKeepOnError()` is not part of the model; `rx/keep_on_error_test.go` covers it.
- **`Action` (`rx.NewAction`)**: Monotonic submission generation for `Run`/`Submit` (`ActionLatest`) transitioning `Idle` → `Pending` → `Success` / `Error`, rejecting stale out-of-order completions, invalidating in-flight runs on `Reset`, and freezing state on `Owner.Dispose`. (`rxasync_test.go` also differentially verifies `ActionDrop` and `ActionQueue`.)

| Invariant | Property Verified in `RxAsync.cfg` & `rxasync_test.go` |
| --- | --- |
| `TypeOK` | All Resource and Action state variables, uniform sentinel records (`NoApply`, `NoResSnap`, `NoActSnap`), and in-flight request sets remain within finite typed domains. |
| `NoStaleResourceOverwrite` | A fetch completion with `respGen # curGen` never mutates `Ready`, `Errored`, or `Loading` state; applied generations are strictly monotonic and `resVal` always agrees with the accepted ready key. |
| `NoStaleActionOverwrite` | A completion with `respGen # actGen` never overwrites a newer submission or settled state; applied generations are strictly monotonic and `actVal` always agrees with the accepted input. |
| `DisposedNeverMutatesState` | Once `Owner.Dispose` runs, neither `Resource` nor `Action` ever mutates its reactive state signals, even if in-flight async work finishes later. |
| `ConsistentLoadingFlag` | `Resource.Loading()` equals `state \in {"pending", "refreshing"}`, `Action.Pending()` equals `state = "pending"`, loading/pending states always have `err = nil`, `Ready`/`Success` always carry a value with `err = nil`, and `Errored`/`Error` always carry a non-zero error. |

TLC model checking for `RxAsync.tla` runs locally / on-demand (not in GitHub Actions), while the exhaustive finite-state Go BFS check (`TestRxAsyncExhaustiveModelBFS`, 95,990 distinct states) and 2,000+ randomized lockstep differential traces against real `rx.Resource` / `rx.Action` (`rxasync_test.go`) run automatically on every CI push and PR via `go test ./...`.
