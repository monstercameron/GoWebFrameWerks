---- MODULE RxScheduler ----
(***************************************************************************)
(* Formal TLA+ specification of GoWebFrameWerks's 2-phase push-pull        *)
(* reactive scheduler (package rx: rx/runtime.go and rx/signal.go).        *)
(*                                                                         *)
(* Models:                                                                 *)
(*  - Signals with equality cutoff (next = cur is a no-op)                 *)
(*  - 2-phase push-pull lazy Memos (clean / check / dirty / disposed),     *)
(*    early cutoff when a memo recomputes to the same value, and dynamic   *)
(*    dependency switching (stale edges unlinked on branch flip)           *)
(*  - Synchronous WatchSync computations flushed deterministically in      *)
(*    (ownerDepth ASC, creationID ASC) topological priority order          *)
(*  - Hierarchical Owner tree with cascading child disposal (both idle     *)
(*    and mid-flush: disposed computations never execute or retain edges)  *)
(*  - Nested Batch coalescing (single flush at outermost EndBatch)         *)
(*  - Bounded flush iteration guard (FW-RX-CYCLE)                          *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS
    S1, S2, S3,          \* 3 Signals
    M1, M2, M3,          \* 3 Memos (diamond + early cutoff + dynamic branch)
    W1, W2, W3,          \* 3 Watches (across hierarchical Owner depths)
    O1, O2, O3,          \* 3 Owners: O1 (root, depth 0) -> O2 (depth 1) -> O3 (depth 2)
    Vals,                \* Finite set of signal integer values, e.g. {0, 1, 2}
    MaxBatch,            \* Maximum nested Batch depth for bounded model checking
    MaxFlushIter         \* Maximum per-computation runs per flush wave (FW-RX-CYCLE)

\* Entity domains
Signals == {S1, S2, S3}
Memos   == {M1, M2, M3}
Watches == {W1, W2, W3}
Owners  == {O1, O2, O3}
Sources == Signals \cup Memos
Comps   == Memos \cup Watches
States  == {"clean", "check", "dirty", "disposed"}

\* Owner hierarchy: O1 (root, depth 0) -> O2 (depth 1) -> O3 (depth 2)
OwnerParent(o) ==
    CASE o = O1 -> "none"
      [] o = O2 -> O1
      [] o = O3 -> O2
      [] OTHER  -> "none"

OwnerDepth(o) ==
    CASE o = O1 -> 0
      [] o = O2 -> 1
      [] o = O3 -> 2
      [] OTHER  -> 0

\* Subtree of owner o (o itself and all descendants)
OwnerSubtree(o) ==
    CASE o = O1 -> {O1, O2, O3}
      [] o = O2 -> {O2, O3}
      [] o = O3 -> {O3}
      [] OTHER  -> {}

\* Ownership mapping (every consumer's owner is equal to or a descendant of its memo deps)
CompOwner(c) ==
    CASE c = M1 -> O1
      [] c = M2 -> O1
      [] c = M3 -> O2
      [] c = W1 -> O1
      [] c = W2 -> O2
      [] c = W3 -> O3
      [] OTHER  -> O1

\* Monotonic creation IDs matching rx.Runtime.nextCreationID()
CreationID(c) ==
    CASE c = M1 -> 1
      [] c = M2 -> 2
      [] c = M3 -> 3
      [] c = W1 -> 4
      [] c = W2 -> 5
      [] c = W3 -> 6
      [] OTHER  -> 0

\* Priority comparator matching rx.compHeap.less: (ownerDepth ASC, creationID ASC)
PriorityLess(a, b) ==
    \/ OwnerDepth(CompOwner(a)) < OwnerDepth(CompOwner(b))
    \/ /\ OwnerDepth(CompOwner(a)) = OwnerDepth(CompOwner(b))
       /\ CreationID(a) < CreationID(b)

\* Mathematical (glitch-free denotational) semantics of each Memo given signal snapshot sv:
\*   M1 = S1 + 1                             (linear transform)
\*   M2 = S1 % 2                             (parity -> triggers early cutoff when S1: 0 -> 2)
\*   M3 = IF S3 = 0 THEN M1 + S2 ELSE M2 + S2 (dynamic branch + multi-level diamond)
IdealMemoVal(m, sv) ==
    CASE m = M1 -> sv[S1] + 1
      [] m = M2 -> sv[S1] % 2
      [] m = M3 -> IF sv[S3] = 0
                   THEN (sv[S1] + 1) + sv[S2]
                   ELSE (sv[S1] % 2) + sv[S2]
      [] OTHER  -> 0

\* Exact dynamic dependency set of each Memo given signal snapshot sv
MemoExprDeps(m, sv) ==
    CASE m = M1 -> {S1}
      [] m = M2 -> {S1}
      [] m = M3 -> IF sv[S3] = 0 THEN {S3, M1, S2} ELSE {S3, M2, S2}
      [] OTHER  -> {}

\* Mathematical (glitch-free denotational) semantics of each Watch given signal snapshot sv:
\*   W1 = S1 + M1           (classic diamond S1 -> M1 -> W1 & S1 -> W1)
\*   W2 = M2                (early cutoff observer: skips execution when M2 unchanged)
\*   W3 = S1 + M3           (multi-level dynamic diamond: S1 -> M1/M2 -> M3 -> W3 & S1 -> W3)
IdealWatchVal(w, sv) ==
    CASE w = W1 -> sv[S1] + IdealMemoVal(M1, sv)
      [] w = W2 -> IdealMemoVal(M2, sv)
      [] w = W3 -> sv[S1] + IdealMemoVal(M3, sv)
      [] OTHER  -> 0

WatchExprDeps(w) ==
    CASE w = W1 -> {S1, M1}
      [] w = W2 -> {M2}
      [] w = W3 -> {S1, M3}
      [] OTHER  -> {}

(***************************************************************************)
(* State Variables                                                         *)
(***************************************************************************)
VARIABLES
    sigVal,       \* [Signals -> Vals]                 current signal values
    sigVer,       \* [Signals -> Nat]                  monotonic signal version counters
    memoVal,      \* [Memos -> Nat]                    cached memo values
    memoVer,      \* [Memos -> Nat]                    monotonic memo version counters (early cutoff)
    compState,    \* [Comps -> States]                 clean / check / dirty / disposed
    deps,         \* [Comps -> SUBSET Sources]         active dependency edges per computation
    seenVer,      \* [Comps -> [Sources -> Nat]]       last observed version per dependency
    inQueue,      \* [Watches -> BOOLEAN]              whether watch is queued in priority heap
    ownerAlive,   \* [Owners -> BOOLEAN]               whether owner has not been disposed
    batchDepth,   \* 0..MaxBatch                       current nested Batch depth
    flushing,     \* BOOLEAN                           whether flush loop is active
    flushWave,    \* Nat                               monotone flush generation counter
    flushRuns,    \* [Watches -> Nat]                  per-wave run counter (FW-RX-CYCLE guard)
    flushTrace    \* Seq(Record)                       execution trace for current/last flush wave

vars == <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
          inQueue, ownerAlive, batchDepth, flushing, flushWave, flushRuns, flushTrace>>

SourceVer(src, sv, mv) ==
    IF src \in Signals THEN sv[src] ELSE mv[src]

(***************************************************************************)
(* Helper: Pull-phase evaluation of Level-1 Memos (M1, M2)                 *)
(***************************************************************************)
PullL1(m, curState, curVal, curVer, curDeps, curSeen) ==
    IF curState[m] \in {"clean", "disposed"} THEN
        [st |-> curState[m], val |-> curVal[m], ver |-> curVer[m],
         dp |-> curDeps[m], sn |-> curSeen[m]]
    ELSE IF curState[m] = "check" /\ (\A d \in curDeps[m] : sigVer[d] = curSeen[m][d]) THEN
        \* Early cutoff: no upstream version changed -> return to clean without recomputing
        [st |-> "clean", val |-> curVal[m], ver |-> curVer[m],
         dp |-> curDeps[m], sn |-> curSeen[m]]
    ELSE
        LET newVal  == IdealMemoVal(m, sigVal)
            changed == (curVer[m] = 0) \/ (newVal # curVal[m])
            newVer  == IF changed THEN curVer[m] + 1 ELSE curVer[m]
            newDeps == MemoExprDeps(m, sigVal)
            newSeen == [s \in Sources |-> IF s \in newDeps THEN sigVer[s] ELSE 0]
        IN [st |-> "clean", val |-> newVal, ver |-> newVer,
            dp |-> newDeps, sn |-> newSeen]

(***************************************************************************)
(* Helper: Pull-phase evaluation of M3 (Level-2 Memo with dynamic branch)  *)
(***************************************************************************)
PullM3(curState, curVal, curVer, curDeps, curSeen) ==
    IF curState[M3] \in {"clean", "disposed"} THEN
        [st |-> curState, val |-> curVal, ver |-> curVer,
         dp |-> curDeps, sn |-> curSeen]
    ELSE
        \* Step 1: If stateCheck, check existing deps (pulling whichever L1 memo is in curDeps[M3]).
        LET pullDepM1 == M1 \in curDeps[M3]
            pullDepM2 == M2 \in curDeps[M3]
            r1a == IF pullDepM1
                   THEN PullL1(M1, curState, curVal, curVer, curDeps, curSeen)
                   ELSE [st |-> curState[M1], val |-> curVal[M1], ver |-> curVer[M1],
                         dp |-> curDeps[M1], sn |-> curSeen[M1]]
            r2a == IF pullDepM2
                   THEN PullL1(M2, curState, curVal, curVer, curDeps, curSeen)
                   ELSE [st |-> curState[M2], val |-> curVal[M2], ver |-> curVer[M2],
                         dp |-> curDeps[M2], sn |-> curSeen[M2]]
            stA  == [curState EXCEPT ![M1] = r1a.st, ![M2] = r2a.st]
            valA == [curVal   EXCEPT ![M1] = r1a.val, ![M2] = r2a.val]
            verA == [curVer   EXCEPT ![M1] = r1a.ver, ![M2] = r2a.ver]
            dpA  == [curDeps  EXCEPT ![M1] = r1a.dp,  ![M2] = r2a.dp]
            snA  == [curSeen  EXCEPT ![M1] = r1a.sn,  ![M2] = r2a.sn]
            depChanged == \E d \in curDeps[M3] : SourceVer(d, sigVer, verA) # curSeen[M3][d]
        IN IF curState[M3] = "check" /\ ~depChanged THEN
            \* Early cutoff for M3: all existing dependencies kept the same version
            [st |-> [stA EXCEPT ![M3] = "clean"],
             val |-> valA, ver |-> verA, dp |-> dpA, sn |-> snA]
        ELSE
            \* Evaluate M3 body: read S3, then pull active branch (M1 if S3=0 else M2), then read S2
            LET activeBranch == IF sigVal[S3] = 0 THEN M1 ELSE M2
                rb == PullL1(activeBranch, stA, valA, verA, dpA, snA)
                stB  == [stA  EXCEPT ![activeBranch] = rb.st]
                valB == [valA EXCEPT ![activeBranch] = rb.val]
                verB == [verA EXCEPT ![activeBranch] = rb.ver]
                dpB  == [dpA  EXCEPT ![activeBranch] = rb.dp]
                snB  == [snA  EXCEPT ![activeBranch] = rb.sn]
                newVal  == valB[activeBranch] + sigVal[S2]
                changed == (verB[M3] = 0) \/ (newVal # valB[M3])
                newVer  == IF changed THEN verB[M3] + 1 ELSE verB[M3]
                newDeps == {S3, activeBranch, S2}
                newSeen == [s \in Sources |->
                                IF s \in newDeps THEN SourceVer(s, sigVer, verB)
                                ELSE 0]
            IN [st  |-> [stB  EXCEPT ![M3] = "clean"],
                val |-> [valB EXCEPT ![M3] = newVal],
                ver |-> [verB EXCEPT ![M3] = newVer],
                dp  |-> [dpB  EXCEPT ![M3] = newDeps],
                sn  |-> [snB  EXCEPT ![M3] = newSeen]]

\* Unified memo pull helper for any memo m \in Memos
PullMemo(m, curState, curVal, curVer, curDeps, curSeen) ==
    IF m = M3 THEN
        PullM3(curState, curVal, curVer, curDeps, curSeen)
    ELSE
        LET r == PullL1(m, curState, curVal, curVer, curDeps, curSeen)
        IN [st  |-> [curState EXCEPT ![m] = r.st],
            val |-> [curVal   EXCEPT ![m] = r.val],
            ver |-> [curVer   EXCEPT ![m] = r.ver],
            dp  |-> [curDeps  EXCEPT ![m] = r.dp],
            sn  |-> [curSeen  EXCEPT ![m] = r.sn]]

(***************************************************************************)
(* Initial State (post-mount consistent DAG at S1=0, S2=0, S3=0)           *)
(***************************************************************************)
InitSigVal == [s \in Signals |-> 0]
InitSigVer == [s \in Signals |-> 0]
InitMemoVer == [m \in Memos |-> 1]

Init ==
    /\ sigVal     = InitSigVal
    /\ sigVer     = InitSigVer
    /\ memoVal    = [m \in Memos |-> IdealMemoVal(m, InitSigVal)]
    /\ memoVer    = InitMemoVer
    /\ compState  = [c \in Comps |-> "clean"]
    /\ deps       = [c \in Comps |->
                        IF c \in Memos THEN MemoExprDeps(c, InitSigVal)
                        ELSE WatchExprDeps(c)]
    /\ seenVer    = [c \in Comps |->
                        [s \in Sources |->
                            IF s \in (IF c \in Memos THEN MemoExprDeps(c, InitSigVal) ELSE WatchExprDeps(c))
                            THEN SourceVer(s, InitSigVer, InitMemoVer)
                            ELSE 0]]
    /\ inQueue    = [w \in Watches |-> FALSE]
    /\ ownerAlive = [o \in Owners |-> TRUE]
    /\ batchDepth = 0
    /\ flushing   = FALSE
    /\ flushWave  = 0
    /\ flushRuns  = [w \in Watches |-> 0]
    /\ flushTrace = <<>>

(***************************************************************************)
(* Transition 1: SetSignal(s, v)                                           *)
(*  - Equality cutoff: if v = sigVal[s], transition is a no-op             *)
(*  - Push phase: direct subscribers -> "dirty", memo downstream -> "check"*)
(*  - If batchDepth = 0 and any watch queued, starts a new flush wave      *)
(***************************************************************************)
SetSignal(s, v) ==
    /\ ~flushing
    /\ s \in Signals
    /\ v \in Vals
    /\ IF v = sigVal[s] THEN
           \* Equality cutoff: completely unchanged
           UNCHANGED vars
       ELSE
           LET directComps == {c \in Comps : compState[c] # "disposed" /\ s \in deps[c]}
               dirtyMemos  == directComps \cap Memos
               checkLvl1   == {c \in Comps :
                                compState[c] # "disposed" /\ (\E m \in dirtyMemos : m \in deps[c])}
               affectedMemos == dirtyMemos \cup (checkLvl1 \cap Memos)
               checkLvl2   == {c \in Comps :
                                compState[c] # "disposed" /\ (\E m \in affectedMemos : m \in deps[c])}
               allCheck    == checkLvl1 \cup checkLvl2
               nextState   == [c \in Comps |->
                                IF c \in directComps THEN "dirty"
                                ELSE IF c \in allCheck /\ compState[c] = "clean" THEN "check"
                                ELSE compState[c]]
               nextQueue   == [w \in Watches |->
                                inQueue[w] \/ (w \in directComps) \/ (w \in allCheck)]
               startFlush  == (batchDepth = 0) /\ (\E w \in Watches : nextQueue[w])
           IN /\ sigVal'     = [sigVal EXCEPT ![s] = v]
              /\ sigVer'     = [sigVer EXCEPT ![s] = @ + 1]
              /\ compState'  = nextState
              /\ inQueue'    = nextQueue
              /\ flushing'   = startFlush
              /\ flushWave'  = IF startFlush THEN flushWave + 1 ELSE flushWave
              /\ flushRuns'  = IF startFlush THEN [w \in Watches |-> 0] ELSE flushRuns
              /\ flushTrace' = IF startFlush THEN <<>> ELSE flushTrace
              /\ UNCHANGED <<memoVal, memoVer, deps, seenVer, ownerAlive, batchDepth>>

(***************************************************************************)
(* Transition 2: BeginBatch                                                *)
(***************************************************************************)
BeginBatch ==
    /\ ~flushing
    /\ batchDepth < MaxBatch
    /\ batchDepth' = batchDepth + 1
    /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
                   inQueue, ownerAlive, flushing, flushWave, flushRuns, flushTrace>>

(***************************************************************************)
(* Transition 3: EndBatch                                                  *)
(*  - Decrements batchDepth; outermost exit triggers single coalesced flush*)
(***************************************************************************)
EndBatch ==
    /\ ~flushing
    /\ batchDepth > 0
    /\ LET nextDepth  == batchDepth - 1
           startFlush == (nextDepth = 0) /\ (\E w \in Watches : inQueue[w])
       IN /\ batchDepth' = nextDepth
          /\ flushing'   = startFlush
          /\ flushWave'  = IF startFlush THEN flushWave + 1 ELSE flushWave
          /\ flushRuns'  = IF startFlush THEN [w \in Watches |-> 0] ELSE flushRuns
          /\ flushTrace' = IF startFlush THEN <<>> ELSE flushTrace
          /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
                         inQueue, ownerAlive>>

(***************************************************************************)
(* Transition 4: EvalMemo(m)                                               *)
(*  - Lazy pull evaluation of a dirty/check alive Memo (e.g. Memo.Peek())  *)
(***************************************************************************)
EvalMemo(m) ==
    /\ ~flushing
    /\ m \in Memos
    /\ compState[m] \in {"check", "dirty"}
    /\ LET res == PullMemo(m, compState, memoVal, memoVer, deps, seenVer)
       IN /\ compState' = res.st
          /\ memoVal'   = res.val
          /\ memoVer'   = res.ver
          /\ deps'      = res.dp
          /\ seenVer'   = res.sn
          /\ UNCHANGED <<sigVal, sigVer, inQueue, ownerAlive, batchDepth,
                         flushing, flushWave, flushRuns, flushTrace>>

(***************************************************************************)
(* Transition 5: FlushStep                                                 *)
(*  - Pops minimum queued Watch in (ownerDepth ASC, creationID ASC) order  *)
(*  - If stateDisposed: skips without executing                            *)
(*  - If stateCheck: pulls memo deps; if none changed -> early cutoff!     *)
(*  - If stateDirty (or deps changed): pulls deps, executes, records trace *)
(***************************************************************************)
FlushStep ==
    /\ flushing
    /\ IF ~\E w \in Watches : inQueue[w] THEN
           \* Queue drained -> finish flush wave and clear transient wave trace
           /\ flushing'   = FALSE
           /\ flushRuns'  = [w \in Watches |-> 0]
           /\ flushTrace' = <<>>
           /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
                          inQueue, ownerAlive, batchDepth, flushWave>>
       ELSE
           \* Pop deterministic minimum watch by (ownerDepth ASC, creationID ASC)
           LET w == CHOOSE x \in Watches :
                        /\ inQueue[x]
                        /\ \A y \in Watches : (inQueue[y] /\ y # x) => PriorityLess(x, y)
               nextQueue == [inQueue EXCEPT ![w] = FALSE]
           IN IF compState[w] = "disposed" THEN
               \* Disposed mid-flush: skip completely
               /\ inQueue' = nextQueue
               /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
                              ownerAlive, batchDepth, flushing, flushWave, flushRuns, flushTrace>>
           ELSE
               \* Pull any memo dependency of w (each watch in our DAG reads at most 1 memo)
               LET pulled ==
                       CASE w = W1 -> PullMemo(M1, compState, memoVal, memoVer, deps, seenVer)
                         [] w = W2 -> PullMemo(M2, compState, memoVal, memoVer, deps, seenVer)
                         [] w = W3 -> PullMemo(M3, compState, memoVal, memoVer, deps, seenVer)
                         [] OTHER  -> [st |-> compState, val |-> memoVal, ver |-> memoVer,
                                       dp |-> deps, sn |-> seenVer]
                   depChanged == \E d \in deps[w] : SourceVer(d, sigVer, pulled.ver) # seenVer[w][d]
               IN IF compState[w] = "check" /\ ~depChanged THEN
                   \* Early cutoff: memo recomputed to same value -> watch stays clean & skipped
                   /\ compState' = [pulled.st EXCEPT ![w] = "clean"]
                   /\ memoVal'   = pulled.val
                   /\ memoVer'   = pulled.ver
                   /\ deps'      = pulled.dp
                   /\ seenVer'   = pulled.sn
                   /\ inQueue'   = nextQueue
                   /\ UNCHANGED <<sigVal, sigVer, ownerAlive, batchDepth,
                                  flushing, flushWave, flushRuns, flushTrace>>
               ELSE
                   \* Execute watch w with freshly pulled memos
                   /\ flushRuns[w] < MaxFlushIter
                   /\ LET obsVal ==
                              CASE w = W1 -> sigVal[S1] + pulled.val[M1]
                                [] w = W2 -> pulled.val[M2]
                                [] w = W3 -> sigVal[S1] + pulled.val[M3]
                                [] OTHER  -> 0
                          wDeps == WatchExprDeps(w)
                          wSeen == [s \in Sources |->
                                        IF s \in wDeps THEN SourceVer(s, sigVer, pulled.ver)
                                        ELSE 0]
                          ev == [wave          |-> flushWave,
                                 comp          |-> w,
                                 depth         |-> OwnerDepth(CompOwner(w)),
                                 cid           |-> CreationID(w),
                                 obs           |-> obsVal,
                                 expected      |-> IdealWatchVal(w, sigVal),
                                 aliveAtExec   |-> ownerAlive[CompOwner(w)] /\ compState[w] # "disposed",
                                 depVerChanged |-> depChanged]
                      IN /\ compState'  = [pulled.st EXCEPT ![w] = "clean"]
                         /\ memoVal'    = pulled.val
                         /\ memoVer'    = pulled.ver
                         /\ deps'       = [pulled.dp EXCEPT ![w] = wDeps]
                         /\ seenVer'    = [pulled.sn EXCEPT ![w] = wSeen]
                         /\ inQueue'    = nextQueue
                         /\ flushRuns'  = [flushRuns EXCEPT ![w] = @ + 1]
                         /\ flushTrace' = Append(flushTrace, ev)
                         /\ UNCHANGED <<sigVal, sigVer, ownerAlive, batchDepth, flushing, flushWave>>

(***************************************************************************)
(* Transition 6: DisposeOwner(o)                                           *)
(*  - Can occur both idle AND mid-flush                                    *)
(*  - Cascades synchronously to all descendant owners                      *)
(*  - Marks all owned computations "disposed" and unlinks all dep edges    *)
(***************************************************************************)
DisposeOwner(o) ==
    /\ o \in Owners
    /\ ownerAlive[o]
    /\ LET sub == OwnerSubtree(o)
           deadComps == {c \in Comps : CompOwner(c) \in sub}
       IN /\ ownerAlive' = [x \in Owners |-> IF x \in sub THEN FALSE ELSE ownerAlive[x]]
          /\ compState'  = [c \in Comps  |-> IF c \in deadComps THEN "disposed" ELSE compState[c]]
          /\ deps'       = [c \in Comps  |-> IF c \in deadComps THEN {} ELSE deps[c]]
          /\ seenVer'    = [c \in Comps  |-> IF c \in deadComps THEN [s \in Sources |-> 0] ELSE seenVer[c]]
          /\ inQueue'    = [w \in Watches |-> IF w \in deadComps THEN FALSE ELSE inQueue[w]]
          /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, batchDepth,
                         flushing, flushWave, flushRuns, flushTrace>>

(***************************************************************************)
(* Next-State Relation & Specification                                     *)
(***************************************************************************)
Next ==
    \/ \E s \in Signals, v \in Vals : SetSignal(s, v)
    \/ BeginBatch
    \/ EndBatch
    \/ \E m \in Memos : EvalMemo(m)
    \/ FlushStep
    \/ \E o \in Owners : DisposeOwner(o)

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* Type Invariant                                                          *)
(***************************************************************************)
TypeOK ==
    /\ sigVal     \in [Signals -> Vals]
    /\ sigVer     \in [Signals -> Nat]
    /\ memoVal    \in [Memos -> Nat]
    /\ memoVer    \in [Memos -> Nat]
    /\ compState  \in [Comps -> States]
    /\ deps       \in [Comps -> SUBSET Sources]
    /\ seenVer    \in [Comps -> [Sources -> Nat]]
    /\ inQueue    \in [Watches -> BOOLEAN]
    /\ ownerAlive \in [Owners -> BOOLEAN]
    /\ batchDepth \in 0..MaxBatch
    /\ flushing   \in BOOLEAN
    /\ flushWave  \in Nat
    /\ flushRuns  \in [Watches -> 0..MaxFlushIter]

(***************************************************************************)
(* Safety Invariant 1: Glitch-Freedom (InvGlitchFree)                      *)
(*  1. Every watch execution in flushTrace observed the exact atomic       *)
(*     mathematical snapshot of sigVal (zero diamond glitches).            *)
(*  2. Every clean, alive memo holds the exact mathematical value for the  *)
(*     current sigVal.                                                     *)
(***************************************************************************)
InvGlitchFree ==
    /\ \A i \in 1..Len(flushTrace) :
           flushTrace[i].obs = flushTrace[i].expected
    /\ \A m \in Memos :
           compState[m] = "clean" => memoVal[m] = IdealMemoVal(m, sigVal)

(***************************************************************************)
(* Safety Invariant 2: Deterministic Topological Order (InvTopoOrder)      *)
(*  Within any flush wave, shallower ownerDepth / earlier creationID runs  *)
(*  strictly before deeper/later dirty computations.                       *)
(***************************************************************************)
InvTopoOrder ==
    \A i, j \in 1..Len(flushTrace) :
        (i < j /\ flushTrace[i].wave = flushTrace[j].wave) =>
            \/ flushTrace[i].depth < flushTrace[j].depth
            \/ /\ flushTrace[i].depth = flushTrace[j].depth
               /\ flushTrace[i].cid < flushTrace[j].cid

(***************************************************************************)
(* Safety Invariant 3: Clean Disposal (InvCleanDisposal)                   *)
(*  1. Disposed owners have no alive descendant owners.                    *)
(*  2. Every computation owned by a disposed owner is disposed.            *)
(*  3. No disposed computation retains any active dependency edge.         *)
(*  4. No disposed owner or computation ever executes.                     *)
(***************************************************************************)
InvCleanDisposal ==
    /\ \A o \in Owners :
           ~ownerAlive[o] => (\A ch \in OwnerSubtree(o) : ~ownerAlive[ch])
    /\ \A c \in Comps :
           ~ownerAlive[CompOwner(c)] => compState[c] = "disposed"
    /\ \A c \in Comps :
           compState[c] = "disposed" => deps[c] = {}
    /\ \A i \in 1..Len(flushTrace) :
           flushTrace[i].aliveAtExec

(***************************************************************************)
(* Safety Invariant 4: Early Cutoff & Version Consistency (InvEarlyCutoff) *)
(*  1. Every watch execution during a flush had at least one dependency    *)
(*     whose version actually changed (early-cutoff memos with unchanged   *)
(*     value never cause downstream clean/check watches to execute).       *)
(*  2. Every clean computation's tracked dependency versions match the     *)
(*     current source versions.                                            *)
(***************************************************************************)
InvEarlyCutoff ==
    /\ \A i \in 1..Len(flushTrace) :
           flushTrace[i].depVerChanged
    /\ \A c \in Comps :
           compState[c] = "clean" =>
               (\A d \in deps[c] : seenVer[c][d] = SourceVer(d, sigVer, memoVer))

(***************************************************************************)
(* State-space bound for TLC finite model checking                         *)
(***************************************************************************)
StateConstraint ==
    /\ sigVer[S1] + sigVer[S2] + sigVer[S3] <= 3
    /\ flushWave <= 2

====
