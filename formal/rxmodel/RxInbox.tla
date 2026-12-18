---- MODULE RxInbox ----
(***************************************************************************)
(* Formal TLA+ specification of GoWebFrameWerks's cross-goroutine          *)
(* Signal.Set inbox and single-runtime flush scheduler                     *)
(* (package rx: rx/runtime.go and rx/signal.go; TST-3 / STATE-12).         *)
(*                                                                         *)
(* Models:                                                                 *)
(*  - RuntimeGoroutine (UI/runtime thread) vs WorkerGoroutines             *)
(*    (app.Go, rx.After/rx.Every timers, RPC callbacks)                    *)
(*  - Buffered FIFO cross-goroutine mutation inbox (worker writes enqueue  *)
(*    concurrently whether the runtime is idle, batched, or mid-flush)     *)
(*  - Direct synchronous writes on RuntimeGoroutine (immediate read-after- *)
(*    write visibility on Signal.Get/Peek, draining any prior inbox items  *)
(*    in FIFO order first)                                                 *)
(*  - Single-runtime Flush draining the inbox atomically in FIFO order     *)
(*    before propagating 2-phase push-pull Memos and Effects               *)
(*  - Nested Batch coalescing and hierarchical Owner disposal (both idle   *)
(*    and mid-flush, including while worker writes sit queued in inbox)    *)
(*                                                                         *)
(* Safety invariants verified:                                             *)
(*  - NoLostWrites                                                         *)
(*  - FIFOOrderingPerSender                                                *)
(*  - ReadAfterWriteOnRuntime                                              *)
(*  - GlitchFreeAfterInboxFlush                                            *)
(*  - DisposedOwnerSilence                                                 *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS
    RuntimeGoroutine,    \* Single UI/runtime goroutine identifier (e.g. rt)
    WorkerGoroutines,    \* Finite set of background goroutines (e.g. {w1, w2})
    S1, S2,              \* 2 Signals
    M1, M2,              \* 2 Memos forming a diamond: M1 = S1 + 1, M2 = M1 + S2
    E1, E2,              \* 2 Effects/Watches across hierarchical Owner depths
    O1, O2,              \* 2 Owners: O1 (root, depth 0) -> O2 (child, depth 1)
    Vals,                \* Finite set of signal integer values, e.g. {0, 1}
    MaxInboxLen,         \* Bound on buffered cross-goroutine inbox length
    MaxWritesPerSender,  \* Bound on writes per sender goroutine
    MaxTotalWrites,      \* Bound on total writes across all goroutines for TLC
    MaxBatch             \* Maximum nested Batch depth on RuntimeGoroutine

\* Entity domains
Goroutines == {RuntimeGoroutine} \cup WorkerGoroutines
Signals    == {S1, S2}
Memos      == {M1, M2}
Effects    == {E1, E2}
Owners     == {O1, O2}
Sources    == Signals \cup Memos
Comps      == Memos \cup Effects
States     == {"clean", "check", "dirty", "disposed"}

WriteRecord ==
    [sender : Goroutines,
     seq    : 1..MaxWritesPerSender,
     sig    : Signals,
     val    : Vals]

\* Uniform sentinel record matching the exact schema of lastRuntimeWrite entries
\* so TLC never compares a string against a record value.
NoRuntimeWrite ==
    [seq      |-> 0,
     val      |-> 0,
     applyIdx |-> 0]

\* Owner hierarchy: O1 (root, depth 0) -> O2 (child, depth 1)
OwnerDepth(o) ==
    CASE o = O1 -> 0
      [] o = O2 -> 1
      [] OTHER  -> 0

OwnerSubtree(o) ==
    CASE o = O1 -> {O1, O2}
      [] o = O2 -> {O2}
      [] OTHER  -> {}

\* Ownership mapping (every consumer's owner is equal to or a descendant of its memo deps)
CompOwner(c) ==
    CASE c = M1 -> O1
      [] c = M2 -> O2
      [] c = E1 -> O1
      [] c = E2 -> O2
      [] OTHER  -> O1

\* Monotonic creation IDs matching rx.Runtime.nextCreationID()
CreationID(c) ==
    CASE c = M1 -> 1
      [] c = M2 -> 2
      [] c = E1 -> 3
      [] c = E2 -> 4
      [] OTHER  -> 0

\* Priority comparator matching rx.compHeap.less: (ownerDepth ASC, creationID ASC)
PriorityLess(a, b) ==
    \/ OwnerDepth(CompOwner(a)) < OwnerDepth(CompOwner(b))
    \/ /\ OwnerDepth(CompOwner(a)) = OwnerDepth(CompOwner(b))
       /\ CreationID(a) < CreationID(b)

\* Mathematical (glitch-free denotational) semantics of each Memo given signal snapshot sv:
\*   M1 = S1 + 1
\*   M2 = M1 + S2 = (S1 + 1) + S2
IdealMemoVal(m, sv) ==
    CASE m = M1 -> sv[S1] + 1
      [] m = M2 -> (sv[S1] + 1) + sv[S2]
      [] OTHER  -> 0

MemoExprDeps(m) ==
    CASE m = M1 -> {S1}
      [] m = M2 -> {M1, S2}
      [] OTHER  -> {}

\* Mathematical (glitch-free denotational) semantics of each Effect given signal snapshot sv:
\*   E1 = S1 + M1 (classic diamond: S1 -> M1 -> E1 and S1 -> E1)
\*   E2 = S1 + M2 (multi-level diamond: S1 -> M1 -> M2 -> E2, S2 -> M2 -> E2, S1 -> E2)
IdealEffectVal(e, sv) ==
    CASE e = E1 -> sv[S1] + IdealMemoVal(M1, sv)
      [] e = E2 -> sv[S1] + IdealMemoVal(M2, sv)
      [] OTHER  -> 0

EffectExprDeps(e) ==
    CASE e = E1 -> {S1, M1}
      [] e = E2 -> {S1, M2}
      [] OTHER  -> {}

\* Recursive sum of function f over finite set S
RECURSIVE SumOver(_, _)
SumOver(f, S) ==
    IF S = {} THEN 0
    ELSE LET x == CHOOSE y \in S : TRUE
         IN f[x] + SumOver(f, S \ {x})

(***************************************************************************)
(* State Variables                                                         *)
(***************************************************************************)
VARIABLES
    sigVal,           \* [Signals -> Vals]             current signal values
    sigVer,           \* [Signals -> Nat]              monotonic signal version counters
    memoVal,          \* [Memos -> Nat]                cached memo values
    memoVer,          \* [Memos -> Nat]                monotonic memo version counters (early cutoff)
    compState,        \* [Comps -> States]             clean / check / dirty / disposed
    deps,             \* [Comps -> SUBSET Sources]     active dependency edges per computation
    seenVer,          \* [Comps -> [Sources -> Nat]]   last observed version per dependency
    inQueue,          \* [Effects -> BOOLEAN]          whether effect is queued in priority heap
    ownerAlive,       \* [Owners -> BOOLEAN]           whether owner has not been disposed
    batchDepth,       \* 0..MaxBatch                   current nested Batch depth on RuntimeGoroutine
    flushing,         \* BOOLEAN                       whether single-runtime flush loop is active
    flushWave,        \* Nat                           monotone flush generation counter
    inbox,            \* Seq(WriteRecord)              buffered FIFO cross-goroutine mutation inbox
    senderSeq,        \* [Goroutines -> 0..MaxWritesPerSender] per-sender monotonic write sequence
    appliedLog,       \* Seq(WriteRecord)              linearized sequence of applied writes
    lastRuntimeWrite, \* [Signals -> Record]           last direct write issued by RuntimeGoroutine (NoRuntimeWrite if none)
    effectTrace       \* Seq(Record)                   effect executions during current flush wave

vars == <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
          inQueue, ownerAlive, batchDepth, flushing, flushWave,
          inbox, senderSeq, appliedLog, lastRuntimeWrite, effectTrace>>

\* Runtime goroutine direct read: Get(s) / Peek()
Get(s) == sigVal[s]

SourceVer(src, sv, mv) ==
    IF src \in Signals THEN sv[src] ELSE mv[src]

(***************************************************************************)
(* Helper: Apply a single signal write (push phase, zero user code runs)   *)
(***************************************************************************)
ApplyOneWrite(s, v, sv, sver, cs, dp, iq) ==
    IF v = sv[s] THEN
        \* Equality cutoff: signal value unchanged, no version bump or dirty push
        [sv |-> sv, sver |-> sver, cs |-> cs, iq |-> iq]
    ELSE
        LET directComps   == {c \in Comps : cs[c] # "disposed" /\ s \in dp[c]}
            dirtyMemos    == directComps \cap Memos
            checkLvl1     == {c \in Comps :
                                cs[c] # "disposed" /\ (\E m \in dirtyMemos : m \in dp[c])}
            affectedMemos == dirtyMemos \cup (checkLvl1 \cap Memos)
            checkLvl2     == {c \in Comps :
                                cs[c] # "disposed" /\ (\E m \in affectedMemos : m \in dp[c])}
            allCheck      == checkLvl1 \cup checkLvl2
            nextState     == [c \in Comps |->
                                IF c \in directComps THEN "dirty"
                                ELSE IF c \in allCheck /\ cs[c] = "clean" THEN "check"
                                ELSE cs[c]]
            nextQueue     == [e \in Effects |->
                                iq[e] \/ (e \in directComps) \/ (e \in allCheck)]
        IN [sv   |-> [sv EXCEPT ![s] = v],
            sver |-> [sver EXCEPT ![s] = @ + 1],
            cs   |-> nextState,
            iq   |-> nextQueue]

\* Drain a sequence of write messages atomically in strict FIFO order
RECURSIVE ApplyWrites(_, _, _, _, _, _)
ApplyWrites(msgs, sv, sver, cs, dp, iq) ==
    IF Len(msgs) = 0 THEN
        [sv |-> sv, sver |-> sver, cs |-> cs, iq |-> iq]
    ELSE
        LET msg == Head(msgs)
            one == ApplyOneWrite(msg.sig, msg.val, sv, sver, cs, dp, iq)
        IN ApplyWrites(Tail(msgs), one.sv, one.sver, one.cs, dp, one.iq)

(***************************************************************************)
(* Helpers: Pull-phase evaluation of M1 (Level-1) and M2 (Level-2) Memos   *)
(***************************************************************************)
PullM1(curState, curVal, curVer, curDeps, curSeen) ==
    IF curState[M1] \in {"clean", "disposed"} THEN
        [st |-> curState[M1], val |-> curVal[M1], ver |-> curVer[M1],
         dp |-> curDeps[M1], sn |-> curSeen[M1]]
    ELSE IF curState[M1] = "check" /\ (\A d \in curDeps[M1] : sigVer[d] = curSeen[M1][d]) THEN
        [st |-> "clean", val |-> curVal[M1], ver |-> curVer[M1],
         dp |-> curDeps[M1], sn |-> curSeen[M1]]
    ELSE
        LET newVal  == IdealMemoVal(M1, sigVal)
            changed == (curVer[M1] = 0) \/ (newVal # curVal[M1])
            newVer  == IF changed THEN curVer[M1] + 1 ELSE curVer[M1]
            newDeps == MemoExprDeps(M1)
            newSeen == [s \in Sources |-> IF s \in newDeps THEN sigVer[s] ELSE 0]
        IN [st |-> "clean", val |-> newVal, ver |-> newVer,
            dp |-> newDeps, sn |-> newSeen]

PullM2(curState, curVal, curVer, curDeps, curSeen) ==
    IF curState[M2] \in {"clean", "disposed"} THEN
        [st |-> curState, val |-> curVal, ver |-> curVer,
         dp |-> curDeps, sn |-> curSeen]
    ELSE
        LET r1   == PullM1(curState, curVal, curVer, curDeps, curSeen)
            stA  == [curState EXCEPT ![M1] = r1.st]
            valA == [curVal   EXCEPT ![M1] = r1.val]
            verA == [curVer   EXCEPT ![M1] = r1.ver]
            dpA  == [curDeps  EXCEPT ![M1] = r1.dp]
            snA  == [curSeen  EXCEPT ![M1] = r1.sn]
            depChanged == \E d \in curDeps[M2] : SourceVer(d, sigVer, verA) # curSeen[M2][d]
        IN IF curState[M2] = "check" /\ ~depChanged THEN
            [st  |-> [stA EXCEPT ![M2] = "clean"],
             val |-> valA, ver |-> verA, dp |-> dpA, sn |-> snA]
        ELSE
            LET newVal  == valA[M1] + sigVal[S2]
                changed == (verA[M2] = 0) \/ (newVal # valA[M2])
                newVer  == IF changed THEN verA[M2] + 1 ELSE verA[M2]
                newDeps == MemoExprDeps(M2)
                newSeen == [s \in Sources |->
                                IF s \in newDeps THEN SourceVer(s, sigVer, verA)
                                ELSE 0]
            IN [st  |-> [stA  EXCEPT ![M2] = "clean"],
                val |-> [valA EXCEPT ![M2] = newVal],
                ver |-> [verA EXCEPT ![M2] = newVer],
                dp  |-> [dpA  EXCEPT ![M2] = newDeps],
                sn  |-> [snA  EXCEPT ![M2] = newSeen]]

PullMemo(m, curState, curVal, curVer, curDeps, curSeen) ==
    IF m = M2 THEN
        PullM2(curState, curVal, curVer, curDeps, curSeen)
    ELSE
        LET r == PullM1(curState, curVal, curVer, curDeps, curSeen)
        IN [st  |-> [curState EXCEPT ![M1] = r.st],
            val |-> [curVal   EXCEPT ![M1] = r.val],
            ver |-> [curVer   EXCEPT ![M1] = r.ver],
            dp  |-> [curDeps  EXCEPT ![M1] = r.dp],
            sn  |-> [curSeen  EXCEPT ![M1] = r.sn]]

(***************************************************************************)
(* Initial State (post-mount consistent DAG at S1=0, S2=0, empty inbox)    *)
(***************************************************************************)
InitSigVal  == [s \in Signals |-> 0]
InitSigVer  == [s \in Signals |-> 0]
InitMemoVer == [m \in Memos   |-> 1]

Init ==
    /\ sigVal           = InitSigVal
    /\ sigVer           = InitSigVer
    /\ memoVal          = [m \in Memos |-> IdealMemoVal(m, InitSigVal)]
    /\ memoVer          = InitMemoVer
    /\ compState        = [c \in Comps |-> "clean"]
    /\ deps             = [c \in Comps |->
                            IF c \in Memos THEN MemoExprDeps(c)
                            ELSE EffectExprDeps(c)]
    /\ seenVer          = [c \in Comps |->
                            [s \in Sources |->
                                IF s \in (IF c \in Memos THEN MemoExprDeps(c) ELSE EffectExprDeps(c))
                                THEN SourceVer(s, InitSigVer, InitMemoVer)
                                ELSE 0]]
    /\ inQueue          = [e \in Effects |-> FALSE]
    /\ ownerAlive       = [o \in Owners |-> TRUE]
    /\ batchDepth       = 0
    /\ flushing         = FALSE
    /\ flushWave        = 0
    /\ inbox            = <<>>
    /\ senderSeq        = [g \in Goroutines |-> 0]
    /\ appliedLog       = <<>>
    /\ lastRuntimeWrite = [s \in Signals |-> NoRuntimeWrite]
    /\ effectTrace      = <<>>

(***************************************************************************)
(* Transition 1: WorkerSetSignal(g, s, v)                                  *)
(*  - Background goroutine (app.Go, timer, RPC callback) writes to s       *)
(*  - Buffers mutation in FIFO cross-goroutine inbox and acknowledges it   *)
(*  - May fire concurrently while runtime is idle, batched, or mid-flush   *)
(***************************************************************************)
WorkerSetSignal(g, s, v) ==
    /\ g \in WorkerGoroutines
    /\ s \in Signals
    /\ v \in Vals
    /\ senderSeq[g] < MaxWritesPerSender
    /\ Len(inbox) < MaxInboxLen
    /\ LET msg == [sender |-> g, seq |-> senderSeq[g] + 1, sig |-> s, val |-> v]
       IN /\ inbox'     = Append(inbox, msg)
          /\ senderSeq' = [senderSeq EXCEPT ![g] = @ + 1]
          /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
                         inQueue, ownerAlive, batchDepth, flushing, flushWave,
                         appliedLog, lastRuntimeWrite, effectTrace>>

(***************************************************************************)
(* Transition 2: RuntimeSetSignal(s, v)                                    *)
(*  - Direct write on RuntimeGoroutine (UI/runtime thread)                 *)
(*  - Drains any prior buffered inbox items in FIFO order, then applies    *)
(*    (RuntimeGoroutine, seq, s, v) directly to sigVal so Get(s) = v       *)
(*    immediately upon return                                              *)
(*  - Starts a synchronous flush wave if batchDepth = 0 and effects queued *)
(***************************************************************************)
RuntimeSetSignal(s, v) ==
    /\ ~flushing
    /\ s \in Signals
    /\ v \in Vals
    /\ senderSeq[RuntimeGoroutine] < MaxWritesPerSender
    /\ LET rtMsg      == [sender |-> RuntimeGoroutine,
                          seq    |-> senderSeq[RuntimeGoroutine] + 1,
                          sig    |-> s,
                          val    |-> v]
           batchMsgs  == Append(inbox, rtMsg)
           res        == ApplyWrites(batchMsgs, sigVal, sigVer, compState, deps, inQueue)
           newApplied == appliedLog \o batchMsgs
           startFlush == (batchDepth = 0) /\ (\E e \in Effects : res.iq[e])
       IN /\ sigVal'           = res.sv
          /\ sigVer'           = res.sver
          /\ compState'        = res.cs
          /\ inQueue'          = res.iq
          /\ inbox'            = <<>>
          /\ senderSeq'        = [senderSeq EXCEPT ![RuntimeGoroutine] = @ + 1]
          /\ appliedLog'       = newApplied
          /\ lastRuntimeWrite' = [lastRuntimeWrite EXCEPT ![s] =
                                    [seq      |-> rtMsg.seq,
                                     val      |-> v,
                                     applyIdx |-> Len(newApplied)]]
          /\ flushing'         = startFlush
          /\ flushWave'        = IF startFlush THEN flushWave + 1 ELSE flushWave
          /\ effectTrace'      = IF startFlush THEN <<>> ELSE effectTrace
          /\ UNCHANGED <<memoVal, memoVer, deps, seenVer, ownerAlive, batchDepth>>

(***************************************************************************)
(* Transition 3: StartInboxFlush                                           *)
(*  - RuntimeGoroutine wakes up (or Flush() is called) when inbox /= <<>>  *)
(*  - Atomically drains the entire inbox in FIFO order before propagating  *)
(*    memos and effects                                                    *)
(***************************************************************************)
StartInboxFlush ==
    /\ ~flushing
    /\ batchDepth = 0
    /\ Len(inbox) > 0
    /\ LET res        == ApplyWrites(inbox, sigVal, sigVer, compState, deps, inQueue)
           startFlush == \E e \in Effects : res.iq[e]
       IN /\ sigVal'      = res.sv
          /\ sigVer'      = res.sver
          /\ compState'   = res.cs
          /\ inQueue'     = res.iq
          /\ inbox'       = <<>>
          /\ appliedLog'  = appliedLog \o inbox
          /\ flushing'    = startFlush
          /\ flushWave'   = IF startFlush THEN flushWave + 1 ELSE flushWave
          /\ effectTrace' = IF startFlush THEN <<>> ELSE effectTrace
          /\ UNCHANGED <<memoVal, memoVer, deps, seenVer, ownerAlive, batchDepth,
                         senderSeq, lastRuntimeWrite>>

(***************************************************************************)
(* Transition 4: FlushStep                                                 *)
(*  - Single-runtime flush loop:                                           *)
(*    1. If new cross-goroutine writes arrived in inbox, drain atomically  *)
(*       in FIFO order BEFORE running the next effect                      *)
(*    2. Else if effect queue is empty, complete the flush wave            *)
(*    3. Else pop minimum effect by (ownerDepth ASC, creationID ASC),      *)
(*       skip if disposed, pull memo deps (with early cutoff), and run     *)
(***************************************************************************)
FlushStep ==
    /\ flushing
    /\ IF Len(inbox) > 0 THEN
           LET res == ApplyWrites(inbox, sigVal, sigVer, compState, deps, inQueue)
           IN /\ sigVal'     = res.sv
              /\ sigVer'     = res.sver
              /\ compState'  = res.cs
              /\ inQueue'    = res.iq
              /\ inbox'      = <<>>
              /\ appliedLog' = appliedLog \o inbox
              /\ UNCHANGED <<memoVal, memoVer, deps, seenVer, ownerAlive, batchDepth,
                             flushing, flushWave, senderSeq, lastRuntimeWrite, effectTrace>>
       ELSE IF ~\E e \in Effects : inQueue[e] THEN
           /\ flushing'    = FALSE
           /\ effectTrace' = <<>>
           /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
                          inQueue, ownerAlive, batchDepth, flushWave, inbox,
                          senderSeq, appliedLog, lastRuntimeWrite>>
       ELSE
           LET e == CHOOSE x \in Effects :
                        /\ inQueue[x]
                        /\ \A y \in Effects : (inQueue[y] /\ y # x) => PriorityLess(x, y)
               nextQueue == [inQueue EXCEPT ![e] = FALSE]
           IN IF compState[e] = "disposed" THEN
               /\ inQueue' = nextQueue
               /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
                              ownerAlive, batchDepth, flushing, flushWave, inbox,
                              senderSeq, appliedLog, lastRuntimeWrite, effectTrace>>
           ELSE
               LET pulled ==
                       CASE e = E1 -> PullMemo(M1, compState, memoVal, memoVer, deps, seenVer)
                         [] e = E2 -> PullMemo(M2, compState, memoVal, memoVer, deps, seenVer)
                         [] OTHER  -> [st |-> compState, val |-> memoVal, ver |-> memoVer,
                                       dp |-> deps, sn |-> seenVer]
                   depChanged == \E d \in deps[e] : SourceVer(d, sigVer, pulled.ver) # seenVer[e][d]
               IN IF compState[e] = "check" /\ ~depChanged THEN
                   /\ compState' = [pulled.st EXCEPT ![e] = "clean"]
                   /\ memoVal'   = pulled.val
                   /\ memoVer'   = pulled.ver
                   /\ deps'      = pulled.dp
                   /\ seenVer'   = pulled.sn
                   /\ inQueue'   = nextQueue
                   /\ UNCHANGED <<sigVal, sigVer, ownerAlive, batchDepth, flushing, flushWave,
                                  inbox, senderSeq, appliedLog, lastRuntimeWrite, effectTrace>>
               ELSE
                   LET obsVal ==
                           CASE e = E1 -> sigVal[S1] + pulled.val[M1]
                             [] e = E2 -> sigVal[S1] + pulled.val[M2]
                             [] OTHER  -> 0
                       eDeps == EffectExprDeps(e)
                       eSeen == [s \in Sources |->
                                    IF s \in eDeps THEN SourceVer(s, sigVer, pulled.ver)
                                    ELSE 0]
                       ev == [wave        |-> flushWave,
                              comp        |-> e,
                              obs         |-> obsVal,
                              expected    |-> IdealEffectVal(e, sigVal),
                              aliveAtExec |-> ownerAlive[CompOwner(e)] /\ compState[e] # "disposed"]
                   IN /\ compState'   = [pulled.st EXCEPT ![e] = "clean"]
                      /\ memoVal'     = pulled.val
                      /\ memoVer'     = pulled.ver
                      /\ deps'        = [pulled.dp EXCEPT ![e] = eDeps]
                      /\ seenVer'     = [pulled.sn EXCEPT ![e] = eSeen]
                      /\ inQueue'     = nextQueue
                      /\ effectTrace' = Append(effectTrace, ev)
                      /\ UNCHANGED <<sigVal, sigVer, ownerAlive, batchDepth, flushing, flushWave,
                                     inbox, senderSeq, appliedLog, lastRuntimeWrite>>

(***************************************************************************)
(* Transition 5: BeginBatch / EndBatch (on RuntimeGoroutine)               *)
(***************************************************************************)
BeginBatch ==
    /\ ~flushing
    /\ batchDepth < MaxBatch
    /\ batchDepth' = batchDepth + 1
    /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
                   inQueue, ownerAlive, flushing, flushWave, inbox,
                   senderSeq, appliedLog, lastRuntimeWrite, effectTrace>>

EndBatch ==
    /\ ~flushing
    /\ batchDepth > 0
    /\ LET nextDepth  == batchDepth - 1
           startFlush == (nextDepth = 0) /\ ((\E e \in Effects : inQueue[e]) \/ Len(inbox) > 0)
       IN /\ batchDepth'  = nextDepth
          /\ flushing'    = startFlush
          /\ flushWave'   = IF startFlush THEN flushWave + 1 ELSE flushWave
          /\ effectTrace' = IF startFlush THEN <<>> ELSE effectTrace
          /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, compState, deps, seenVer,
                         inQueue, ownerAlive, inbox, senderSeq, appliedLog, lastRuntimeWrite>>

(***************************************************************************)
(* Transition 6: EvalMemo(m) (lazy pull on RuntimeGoroutine, e.g. Peek())  *)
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
                         flushing, flushWave, inbox, senderSeq, appliedLog,
                         lastRuntimeWrite, effectTrace>>

(***************************************************************************)
(* Transition 7: DisposeOwner(o)                                           *)
(*  - Can occur idle, mid-flush, or while worker writes sit in inbox       *)
(*  - Cascades to descendant owners, marks owned computations disposed,    *)
(*    unlinks all dependency edges, and removes disposed effects from      *)
(*    inQueue while leaving inbox intact to test DisposedOwnerSilence      *)
(***************************************************************************)
DisposeOwner(o) ==
    /\ o \in Owners
    /\ ownerAlive[o]
    /\ LET sub       == OwnerSubtree(o)
           deadComps == {c \in Comps : CompOwner(c) \in sub}
       IN /\ ownerAlive' = [x \in Owners |-> IF x \in sub THEN FALSE ELSE ownerAlive[x]]
          /\ compState'  = [c \in Comps  |-> IF c \in deadComps THEN "disposed" ELSE compState[c]]
          /\ deps'       = [c \in Comps  |-> IF c \in deadComps THEN {} ELSE deps[c]]
          /\ seenVer'    = [c \in Comps  |-> IF c \in deadComps THEN [s \in Sources |-> 0] ELSE seenVer[c]]
          /\ inQueue'    = [e \in Effects |-> IF e \in deadComps THEN FALSE ELSE inQueue[e]]
          /\ UNCHANGED <<sigVal, sigVer, memoVal, memoVer, batchDepth, flushing, flushWave,
                         inbox, senderSeq, appliedLog, lastRuntimeWrite, effectTrace>>

(***************************************************************************)
(* Next-State Relation & Specification                                     *)
(***************************************************************************)
Next ==
    \/ \E g \in WorkerGoroutines, s \in Signals, v \in Vals : WorkerSetSignal(g, s, v)
    \/ \E s \in Signals, v \in Vals : RuntimeSetSignal(s, v)
    \/ StartInboxFlush
    \/ FlushStep
    \/ BeginBatch
    \/ EndBatch
    \/ \E m \in Memos : EvalMemo(m)
    \/ \E o \in Owners : DisposeOwner(o)

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* Helper: Index of the latest applied write to signal s in appliedLog     *)
(***************************************************************************)
LastAppliedIdx(s) ==
    CHOOSE j \in 1..Len(appliedLog) :
        /\ appliedLog[j].sig = s
        /\ \A k \in (j+1)..Len(appliedLog) : appliedLog[k].sig # s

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
    /\ inQueue    \in [Effects -> BOOLEAN]
    /\ ownerAlive \in [Owners -> BOOLEAN]
    /\ batchDepth \in 0..MaxBatch
    /\ flushing   \in BOOLEAN
    /\ flushWave  \in Nat
    /\ Len(inbox) \in 0..MaxInboxLen
    /\ \A i \in 1..Len(inbox) : inbox[i] \in WriteRecord
    /\ senderSeq  \in [Goroutines -> 0..MaxWritesPerSender]
    /\ \A i \in 1..Len(appliedLog) : appliedLog[i] \in WriteRecord
    /\ \A s \in Signals :
           \/ lastRuntimeWrite[s] = NoRuntimeWrite
           \/ /\ DOMAIN lastRuntimeWrite[s] = {"seq", "val", "applyIdx"}
              /\ lastRuntimeWrite[s].seq \in 1..MaxWritesPerSender
              /\ lastRuntimeWrite[s].val \in Vals
              /\ lastRuntimeWrite[s].applyIdx \in 1..Len(appliedLog)

(***************************************************************************)
(* Invariant 1: NoLostWrites                                               *)
(*  Every acknowledged write is either still buffered in inbox awaiting    *)
(*  drain or has been applied; once a flush completes (inbox empty and     *)
(*  not flushing), every acknowledged write is applied and every signal's  *)
(*  state reflects its latest applied write.                               *)
(***************************************************************************)
NoLostWrites ==
    /\ \A g \in Goroutines :
           \A k \in 1..senderSeq[g] :
               \/ (\E i \in 1..Len(inbox) : inbox[i].sender = g /\ inbox[i].seq = k)
               \/ (\E j \in 1..Len(appliedLog) : appliedLog[j].sender = g /\ appliedLog[j].seq = k)
    /\ (~flushing /\ Len(inbox) = 0) =>
           /\ \A g \in Goroutines :
                  \A k \in 1..senderSeq[g] :
                      \E j \in 1..Len(appliedLog) :
                          appliedLog[j].sender = g /\ appliedLog[j].seq = k
           /\ \A s \in Signals :
                  (\E j \in 1..Len(appliedLog) : appliedLog[j].sig = s) =>
                      sigVal[s] = appliedLog[LastAppliedIdx(s)].val

(***************************************************************************)
(* Invariant 2: FIFOOrderingPerSender                                      *)
(*  Two writes from the same sender goroutine are never buffered or        *)
(*  applied out of order.                                                  *)
(***************************************************************************)
FIFOOrderingPerSender ==
    /\ \A i, j \in 1..Len(appliedLog) :
           (i < j /\ appliedLog[i].sender = appliedLog[j].sender) =>
               appliedLog[i].seq < appliedLog[j].seq
    /\ \A i, j \in 1..Len(inbox) :
           (i < j /\ inbox[i].sender = inbox[j].sender) =>
               inbox[i].seq < inbox[j].seq
    /\ \A i \in 1..Len(appliedLog), j \in 1..Len(inbox) :
           (appliedLog[i].sender = inbox[j].sender) =>
               appliedLog[i].seq < inbox[j].seq

(***************************************************************************)
(* Invariant 3: ReadAfterWriteOnRuntime                                    *)
(*  After Set(s, v) returns on RuntimeGoroutine (or after Flush() finishes *)
(*  with an empty inbox), Get(s) reflects v unless superseded by a later   *)
(*  applied write to s.                                                    *)
(***************************************************************************)
ReadAfterWriteOnRuntime ==
    /\ \A s \in Signals :
           lastRuntimeWrite[s] # NoRuntimeWrite =>
               \/ Get(s) = lastRuntimeWrite[s].val
               \/ \E k \in (lastRuntimeWrite[s].applyIdx + 1)..Len(appliedLog) :
                      appliedLog[k].sig = s
    /\ (~flushing /\ Len(inbox) = 0) =>
           \A i \in 1..Len(appliedLog) :
               \/ Get(appliedLog[i].sig) = appliedLog[i].val
               \/ \E k \in (i + 1)..Len(appliedLog) :
                      appliedLog[k].sig = appliedLog[i].sig

(***************************************************************************)
(* Invariant 4: GlitchFreeAfterInboxFlush                                  *)
(*  1. Every clean memo agrees with the current signal snapshot.           *)
(*  2. After any inbox drain flush completes (idle, unbatched, empty inbox *)
(*     and effect queue), every alive derived memo is clean and agrees     *)
(*     with its dependencies.                                              *)
(*  3. Every effect execution observed a glitch-free atomic snapshot.      *)
(***************************************************************************)
GlitchFreeAfterInboxFlush ==
    /\ \A m \in Memos :
           compState[m] = "clean" => memoVal[m] = IdealMemoVal(m, sigVal)
    /\ (~flushing /\ batchDepth = 0 /\ Len(inbox) = 0 /\ ~\E e \in Effects : inQueue[e]) =>
           \A m \in Memos :
               ownerAlive[CompOwner(m)] =>
                   (compState[m] = "clean" /\ memoVal[m] = IdealMemoVal(m, sigVal))
    /\ \A i \in 1..Len(effectTrace) :
           effectTrace[i].obs = effectTrace[i].expected

(***************************************************************************)
(* Invariant 5: DisposedOwnerSilence                                       *)
(*  Disposed owners cascade to descendants, unlink all dependency edges,   *)
(*  never remain queued, and never execute effects from queued inbox       *)
(*  writes.                                                                *)
(***************************************************************************)
DisposedOwnerSilence ==
    /\ \A o \in Owners :
           ~ownerAlive[o] => (\A ch \in OwnerSubtree(o) : ~ownerAlive[ch])
    /\ \A c \in Comps :
           ~ownerAlive[CompOwner(c)] => compState[c] = "disposed"
    /\ \A c \in Comps :
           compState[c] = "disposed" => deps[c] = {}
    /\ \A e \in Effects :
           compState[e] = "disposed" => ~inQueue[e]
    /\ \A i \in 1..Len(effectTrace) :
           effectTrace[i].aliveAtExec

(***************************************************************************)
(* State-space bound for TLC finite model checking                         *)
(***************************************************************************)
StateConstraint ==
    /\ SumOver(senderSeq, Goroutines) <= MaxTotalWrites
    /\ flushWave <= 2

====
