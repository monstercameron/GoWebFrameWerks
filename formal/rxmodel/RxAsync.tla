---- MODULE RxAsync ----
(***************************************************************************)
(* Formal TLA+ specification of GoWebFrameWerks's asynchronous reactive    *)
(* primitives: Resource and Action (package rx: rx/async.go; TST-3).       *)
(*                                                                         *)
(* Models:                                                                 *)
(*  - Resource (rx.NewResource / rx.NewResourceSource):                    *)
(*    * Reactive source key changes -> Loading (Pending or Refreshing when *)
(*      WithKeepPrevious is enabled and a value already exists)            *)
(*    * Monotonic generation-tagged async fetches (reqID)                  *)
(*    * Arbitrary out-of-order async completion (Ready or Errored) with    *)
(*      strict stale response rejection (respGen # curGen NEVER overwrites *)
(*      newer Ready/Errored/Loading state)                                 *)
(*    * Refetch, Cancel (restores settled state), Owner.Dispose freezing   *)
(*  - Action (rx.NewAction with ActionLatest monotonic generation):        *)
(*    * Run(input) -> Pending -> Success(out) / Error(err)                 *)
(*    * Monotonic submission generation rejecting stale completions        *)
(*    * Reset invalidating in-flight submissions and restoring idle state  *)
(*    * Owner.Dispose cancellation & state freezing                        *)
(*                                                                         *)
(* Safety invariants verified:                                             *)
(*  - TypeOK                                                               *)
(*  - NoStaleResourceOverwrite                                             *)
(*  - NoStaleActionOverwrite                                               *)
(*  - DisposedNeverMutatesState                                            *)
(*  - ConsistentLoadingFlag                                                *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets

CONSTANTS
    Keys,        \* Finite set of positive integer Resource source keys, e.g. {1, 2}
    Inputs,      \* Finite set of positive integer Action inputs, e.g. {1, 2}
    ErrCodes,    \* Finite set of positive integer error codes, e.g. {1}
    MaxGen,      \* Finite generation bound for TLC state-space exploration
    MaxTotalOps  \* Joint bound on total Resource + Action operations for TLC

\* Sentinel integer for "no error" / "zero value" (keeps all record fields uniform).
NoErr     == 0
AllErrs   == {NoErr} \cup ErrCodes
ResVals   == {0} \cup Keys
ActVals   == {0} \cup Inputs
ResStates == {"unresolved", "pending", "refreshing", "ready", "errored"}
ActStates == {"idle", "pending", "success", "error"}

InitKey == CHOOSE k \in Keys : TRUE

\* Uniform record domains (zero mixed types for TLC compatibility)
ResReqRecord ==
    [gen : 1..MaxGen,
     key : Keys]

ActReqRecord ==
    [gen   : 1..MaxGen,
     input : Inputs]

ApplyRecord ==
    [respGen : 0..MaxGen,
     curGen  : 0..MaxGen,
     prevGen : 0..MaxGen]

NoApply ==
    [respGen |-> 0,
     curGen  |-> 0,
     prevGen |-> 0]

ResSnapRecord ==
    [state      : ResStates,
     loading    : BOOLEAN,
     val        : ResVals,
     hasVal     : BOOLEAN,
     err        : AllErrs,
     appliedGen : 0..MaxGen]

NoResSnap ==
    [state      |-> "unresolved",
     loading    |-> FALSE,
     val        |-> 0,
     hasVal     |-> FALSE,
     err        |-> NoErr,
     appliedGen |-> 0]

ActSnapRecord ==
    [state      : ActStates,
     pending    : BOOLEAN,
     val        : ActVals,
     hasVal     : BOOLEAN,
     err        : AllErrs,
     appliedGen : 0..MaxGen]

NoActSnap ==
    [state      |-> "idle",
     pending    |-> FALSE,
     val        |-> 0,
     hasVal     |-> FALSE,
     err        |-> NoErr,
     appliedGen |-> 0]

(***************************************************************************)
(* State Variables                                                         *)
(***************************************************************************)
VARIABLES
    \* Resource state machine variables
    resKeepPrev,     \* BOOLEAN             WithKeepPrevious() configuration
    resOwnerAlive,   \* BOOLEAN             whether Resource's Owner is alive
    resSourceKey,    \* Keys                current reactive source signal key
    resGen,          \* 1..MaxGen           monotonic Resource reqID generation
    resState,        \* ResStates           unresolved/pending/refreshing/ready/errored
    resLoading,      \* BOOLEAN             derived Loading() flag
    resVal,          \* ResVals             most recent Ready value (0 if none)
    resHasVal,       \* BOOLEAN             whether Resource has resolved at least once
    resErr,          \* AllErrs             most recent fetch error (NoErr if nil)
    resInFlight,     \* SUBSET ResReqRecord pending/cancelled async fetch goroutines
    resAppliedGen,   \* 0..MaxGen           generation of last applied completion
    resReadyKey,     \* ResVals             source key of last applied Ready value
    resLastApply,    \* ApplyRecord         audit record of last state-mutating completion
    resDisposedSnap, \* ResSnapRecord       frozen Resource state captured at Owner.Dispose

    \* Action state machine variables
    actOwnerAlive,   \* BOOLEAN             whether Action's Owner is alive
    actGen,          \* 0..MaxGen           monotonic Action submission generation
    actState,        \* ActStates           idle/pending/success/error
    actPending,      \* BOOLEAN             derived Pending() flag
    actVal,          \* ActVals             most recent successful output (0 if none)
    actHasVal,       \* BOOLEAN             whether Action has a current successful output
    actErr,          \* AllErrs             most recent Action error (NoErr if nil)
    actInFlight,     \* SUBSET ActReqRecord pending/cancelled async Action goroutines
    actAppliedGen,   \* 0..MaxGen           generation of last applied completion
    actSuccessInput, \* ActVals             input corresponding to last applied Success
    actLastApply,    \* ApplyRecord         audit record of last state-mutating completion
    actDisposedSnap  \* ActSnapRecord       frozen Action state captured at Owner.Dispose

resVars == <<resKeepPrev, resOwnerAlive, resSourceKey, resGen, resState,
             resLoading, resVal, resHasVal, resErr, resInFlight,
             resAppliedGen, resReadyKey, resLastApply, resDisposedSnap>>

actVars == <<actOwnerAlive, actGen, actState, actPending, actVal, actHasVal,
             actErr, actInFlight, actAppliedGen, actSuccessInput,
             actLastApply, actDisposedSnap>>

vars == <<resKeepPrev, resOwnerAlive, resSourceKey, resGen, resState,
          resLoading, resVal, resHasVal, resErr, resInFlight,
          resAppliedGen, resReadyKey, resLastApply, resDisposedSnap,
          actOwnerAlive, actGen, actState, actPending, actVal, actHasVal,
          actErr, actInFlight, actAppliedGen, actSuccessInput,
          actLastApply, actDisposedSnap>>

(***************************************************************************)
(* Initial State                                                           *)
(*  - Resource constructed via NewResourceSource(src=InitKey): immediately *)
(*    starts generation 1 fetch in "pending" state (both keepPrev modes).  *)
(*  - Action constructed via NewAction(ActionLatest): starts "idle".       *)
(***************************************************************************)
Init ==
    /\ resKeepPrev     \in BOOLEAN
    /\ resOwnerAlive   = TRUE
    /\ resSourceKey    = InitKey
    /\ resGen          = 1
    /\ resState        = "pending"
    /\ resLoading      = TRUE
    /\ resVal          = 0
    /\ resHasVal       = FALSE
    /\ resErr          = NoErr
    /\ resInFlight     = {[gen |-> 1, key |-> InitKey]}
    /\ resAppliedGen   = 0
    /\ resReadyKey     = 0
    /\ resLastApply    = NoApply
    /\ resDisposedSnap = NoResSnap
    /\ actOwnerAlive   = TRUE
    /\ actGen          = 0
    /\ actState        = "idle"
    /\ actPending      = FALSE
    /\ actVal          = 0
    /\ actHasVal       = FALSE
    /\ actErr          = NoErr
    /\ actInFlight     = {}
    /\ actAppliedGen   = 0
    /\ actSuccessInput = 0
    /\ actLastApply    = NoApply
    /\ actDisposedSnap = NoActSnap

(***************************************************************************)
(* Resource Transitions                                                    *)
(***************************************************************************)

\* R1: Reactive source signal changes to a distinct key k -> starts a new
\* generation fetch. Older in-flight fetches remain in resInFlight so TLC
\* exhaustively verifies stale response rejection on out-of-order delivery.
ResourceSourceChange(k) ==
    /\ resOwnerAlive
    /\ k \in Keys
    /\ k # resSourceKey
    /\ resGen < MaxGen
    /\ LET nextGen   == resGen + 1
           nextState == IF resHasVal /\ resKeepPrev THEN "refreshing" ELSE "pending"
       IN /\ resSourceKey' = k
          /\ resGen'       = nextGen
          /\ resState'     = nextState
          /\ resLoading'   = TRUE
          /\ resErr'       = NoErr
          /\ resInFlight'  = resInFlight \cup {[gen |-> nextGen, key |-> k]}
          /\ UNCHANGED <<resKeepPrev, resOwnerAlive, resVal, resHasVal,
                         resAppliedGen, resReadyKey, resLastApply, resDisposedSnap>>
          /\ UNCHANGED actVars

\* R2: Explicit Resource.Refetch() starts a new generation fetch for current key.
ResourceRefetch ==
    /\ resOwnerAlive
    /\ resGen < MaxGen
    /\ LET nextGen   == resGen + 1
           nextState == IF resHasVal /\ resKeepPrev THEN "refreshing" ELSE "pending"
       IN /\ resGen'      = nextGen
          /\ resState'    = nextState
          /\ resLoading'  = TRUE
          /\ resErr'      = NoErr
          /\ resInFlight' = resInFlight \cup {[gen |-> nextGen, key |-> resSourceKey]}
          /\ UNCHANGED <<resKeepPrev, resOwnerAlive, resSourceKey, resVal, resHasVal,
                         resAppliedGen, resReadyKey, resLastApply, resDisposedSnap>>
          /\ UNCHANGED actVars

\* R3: Async fetch req finishes with Ready(req.key).
\* Rejected without mutating any state if stale (req.gen # resGen) or disposed.
ResourceCompleteReady(req) ==
    /\ req \in resInFlight
    /\ resInFlight' = resInFlight \ {req}
    /\ IF resOwnerAlive /\ req.gen = resGen THEN
           /\ resState'      = "ready"
           /\ resLoading'    = FALSE
           /\ resVal'        = req.key
           /\ resHasVal'     = TRUE
           /\ resErr'        = NoErr
           /\ resAppliedGen' = req.gen
           /\ resReadyKey'   = req.key
           /\ resLastApply'  = [respGen |-> req.gen,
                                curGen  |-> resGen,
                                prevGen |-> resAppliedGen]
       ELSE
           /\ UNCHANGED <<resState, resLoading, resVal, resHasVal, resErr,
                          resAppliedGen, resReadyKey, resLastApply>>
    /\ UNCHANGED <<resKeepPrev, resOwnerAlive, resSourceKey, resGen, resDisposedSnap>>
    /\ UNCHANGED actVars

\* R4: Async fetch req finishes with Error(e).
\* Rejected without mutating any state if stale (req.gen # resGen) or disposed.
ResourceCompleteError(req, e) ==
    /\ req \in resInFlight
    /\ e \in ErrCodes
    /\ resInFlight' = resInFlight \ {req}
    /\ IF resOwnerAlive /\ req.gen = resGen THEN
           /\ resState'      = "errored"
           /\ resLoading'    = FALSE
           /\ resErr'        = e
           /\ resAppliedGen' = req.gen
           /\ resLastApply'  = [respGen |-> req.gen,
                                curGen  |-> resGen,
                                prevGen |-> resAppliedGen]
       ELSE
           /\ UNCHANGED <<resState, resLoading, resErr, resAppliedGen, resLastApply>>
    /\ UNCHANGED <<resKeepPrev, resOwnerAlive, resSourceKey, resGen,
                   resVal, resHasVal, resReadyKey, resDisposedSnap>>
    /\ UNCHANGED actVars

\* R5: Resource.Cancel() invalidates all in-flight generations via reqID.Add(1) and returns
\* a pending/refreshing Resource to its last settled state: ready with the previous value,
\* or unresolved when there is none. A settled Resource keeps its state.
ResourceCancel ==
    /\ resOwnerAlive
    /\ resGen < MaxGen
    /\ resGen' = resGen + 1
    /\ IF resState \in {"pending", "refreshing"}
         THEN /\ resState'   = IF resHasVal THEN "ready" ELSE "unresolved"
              /\ resLoading' = FALSE
         ELSE UNCHANGED <<resState, resLoading>>
    /\ UNCHANGED <<resKeepPrev, resOwnerAlive, resSourceKey,
                   resVal, resHasVal, resErr, resInFlight, resAppliedGen,
                   resReadyKey, resLastApply, resDisposedSnap>>
    /\ UNCHANGED actVars

\* R6: Owner.Dispose() cancels and freezes Resource state permanently.
\* Remaining resInFlight items stay eligible to complete later to prove
\* DisposedNeverMutatesState.
DisposeResourceOwner ==
    /\ resOwnerAlive
    /\ resOwnerAlive'   = FALSE
    /\ resDisposedSnap' = [state      |-> resState,
                           loading    |-> resLoading,
                           val        |-> resVal,
                           hasVal     |-> resHasVal,
                           err        |-> resErr,
                           appliedGen |-> resAppliedGen]
    /\ UNCHANGED <<resKeepPrev, resSourceKey, resGen, resState, resLoading,
                   resVal, resHasVal, resErr, resInFlight, resAppliedGen,
                   resReadyKey, resLastApply>>
    /\ UNCHANGED actVars

(***************************************************************************)
(* Action Transitions                                                      *)
(***************************************************************************)

\* A1: Action.Submit(in) in ActionLatest mode starts a new monotonic generation.
\* Older in-flight submissions remain in actInFlight so TLC exhaustively
\* verifies stale completion rejection on out-of-order delivery.
ActionRun(in) ==
    /\ actOwnerAlive
    /\ in \in Inputs
    /\ actGen < MaxGen
    /\ LET nextGen == actGen + 1
       IN /\ actGen'      = nextGen
          /\ actState'    = "pending"
          /\ actPending'  = TRUE
          /\ actErr'      = NoErr
          /\ actInFlight' = actInFlight \cup {[gen |-> nextGen, input |-> in]}
          /\ UNCHANGED <<actOwnerAlive, actVal, actHasVal, actAppliedGen,
                         actSuccessInput, actLastApply, actDisposedSnap>>
          /\ UNCHANGED resVars

\* A2: Async Action execution req finishes with Success(req.input).
\* Rejected without mutating any state if stale (req.gen # actGen) or disposed.
ActionCompleteSuccess(req) ==
    /\ req \in actInFlight
    /\ actInFlight' = actInFlight \ {req}
    /\ IF actOwnerAlive /\ req.gen = actGen THEN
           /\ actState'        = "success"
           /\ actPending'      = FALSE
           /\ actVal'          = req.input
           /\ actHasVal'       = TRUE
           /\ actErr'          = NoErr
           /\ actAppliedGen'   = req.gen
           /\ actSuccessInput' = req.input
           /\ actLastApply'    = [respGen |-> req.gen,
                                  curGen  |-> actGen,
                                  prevGen |-> actAppliedGen]
       ELSE
           /\ UNCHANGED <<actState, actPending, actVal, actHasVal, actErr,
                          actAppliedGen, actSuccessInput, actLastApply>>
    /\ UNCHANGED <<actOwnerAlive, actGen, actDisposedSnap>>
    /\ UNCHANGED resVars

\* A3: Async Action execution req finishes with Error(e).
\* Rejected without mutating any state if stale (req.gen # actGen) or disposed.
ActionCompleteError(req, e) ==
    /\ req \in actInFlight
    /\ e \in ErrCodes
    /\ actInFlight' = actInFlight \ {req}
    /\ IF actOwnerAlive /\ req.gen = actGen THEN
           /\ actState'      = "error"
           /\ actPending'    = FALSE
           /\ actErr'        = e
           /\ actAppliedGen' = req.gen
           /\ actLastApply'  = [respGen |-> req.gen,
                                curGen  |-> actGen,
                                prevGen |-> actAppliedGen]
       ELSE
           /\ UNCHANGED <<actState, actPending, actErr, actAppliedGen, actLastApply>>
    /\ UNCHANGED <<actOwnerAlive, actGen, actVal, actHasVal,
                   actSuccessInput, actDisposedSnap>>
    /\ UNCHANGED resVars

\* A4: Action.Reset() increments generation (invalidating in-flight runs)
\* and resets Pending, Value, HasVal, and Err to zero/idle state.
ActionReset ==
    /\ actOwnerAlive
    /\ actGen < MaxGen
    /\ actGen'          = actGen + 1
    /\ actState'        = "idle"
    /\ actPending'      = FALSE
    /\ actVal'          = 0
    /\ actHasVal'       = FALSE
    /\ actErr'          = NoErr
    /\ actSuccessInput' = 0
    /\ UNCHANGED <<actOwnerAlive, actInFlight, actAppliedGen,
                   actLastApply, actDisposedSnap>>
    /\ UNCHANGED resVars

\* A5: Owner.Dispose() cancels and freezes Action state permanently.
DisposeActionOwner ==
    /\ actOwnerAlive
    /\ actOwnerAlive'   = FALSE
    /\ actDisposedSnap' = [state      |-> actState,
                           pending    |-> actPending,
                           val        |-> actVal,
                           hasVal     |-> actHasVal,
                           err        |-> actErr,
                           appliedGen |-> actAppliedGen]
    /\ UNCHANGED <<actGen, actState, actPending, actVal, actHasVal, actErr,
                   actInFlight, actAppliedGen, actSuccessInput, actLastApply>>
    /\ UNCHANGED resVars

(***************************************************************************)
(* Next-State Relation & Specification                                     *)
(***************************************************************************)
Next ==
    \/ \E k \in Keys : ResourceSourceChange(k)
    \/ ResourceRefetch
    \/ \E req \in resInFlight : ResourceCompleteReady(req)
    \/ \E req \in resInFlight, e \in ErrCodes : ResourceCompleteError(req, e)
    \/ ResourceCancel
    \/ DisposeResourceOwner
    \/ \E in \in Inputs : ActionRun(in)
    \/ \E req \in actInFlight : ActionCompleteSuccess(req)
    \/ \E req \in actInFlight, e \in ErrCodes : ActionCompleteError(req, e)
    \/ ActionReset
    \/ DisposeActionOwner

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* Safety Invariant 1: TypeOK                                              *)
(***************************************************************************)
TypeOK ==
    /\ resKeepPrev     \in BOOLEAN
    /\ resOwnerAlive   \in BOOLEAN
    /\ resSourceKey    \in Keys
    /\ resGen          \in 1..MaxGen
    /\ resState        \in ResStates
    /\ resLoading      \in BOOLEAN
    /\ resVal          \in ResVals
    /\ resHasVal       \in BOOLEAN
    /\ resErr          \in AllErrs
    /\ \A r \in resInFlight : r \in ResReqRecord
    /\ resAppliedGen   \in 0..MaxGen
    /\ resReadyKey     \in ResVals
    /\ resLastApply    \in ApplyRecord
    /\ resDisposedSnap \in ResSnapRecord
    /\ actOwnerAlive   \in BOOLEAN
    /\ actGen          \in 0..MaxGen
    /\ actState        \in ActStates
    /\ actPending      \in BOOLEAN
    /\ actVal          \in ActVals
    /\ actHasVal       \in BOOLEAN
    /\ actErr          \in AllErrs
    /\ \A r \in actInFlight : r \in ActReqRecord
    /\ actAppliedGen   \in 0..MaxGen
    /\ actSuccessInput \in ActVals
    /\ actLastApply    \in ApplyRecord
    /\ actDisposedSnap \in ActSnapRecord

(***************************************************************************)
(* Safety Invariant 2: NoStaleResourceOverwrite                            *)
(*  A response with respGen # curGen NEVER overwrites Ready/Errored/Loading*)
(*  state; applied generations are strictly monotonic and bounded by curGen*)
(***************************************************************************)
NoStaleResourceOverwrite ==
    /\ resAppliedGen <= resGen
    /\ resLastApply # NoApply =>
           /\ resLastApply.respGen = resLastApply.curGen
           /\ resLastApply.prevGen < resLastApply.respGen
           /\ resAppliedGen = resLastApply.respGen
    /\ resHasVal => (resVal = resReadyKey /\ resReadyKey \in Keys)
    /\ resState = "ready" =>
           /\ resHasVal
           /\ resAppliedGen > 0
           /\ resVal = resReadyKey
    /\ resState \in {"pending", "refreshing"} =>
           resAppliedGen < resGen

(***************************************************************************)
(* Safety Invariant 3: NoStaleActionOverwrite                              *)
(*  A completion with respGen # actGen NEVER overwrites a newer submission *)
(*  or settled Success/Error/Idle state; applied generations are monotonic.*)
(***************************************************************************)
NoStaleActionOverwrite ==
    /\ actAppliedGen <= actGen
    /\ actLastApply # NoApply =>
           /\ actLastApply.respGen = actLastApply.curGen
           /\ actLastApply.prevGen < actLastApply.respGen
           /\ actAppliedGen = actLastApply.respGen
    /\ actHasVal => (actVal = actSuccessInput /\ actSuccessInput \in Inputs)
    /\ actState = "success" =>
           /\ actHasVal
           /\ actAppliedGen > 0
           /\ actVal = actSuccessInput
    /\ actState = "pending" =>
           actAppliedGen < actGen

(***************************************************************************)
(* Safety Invariant 4: DisposedNeverMutatesState                           *)
(*  Once an Owner is disposed, neither Resource nor Action ever mutates    *)
(*  its reactive state signals, even if in-flight async work finishes late.*)
(***************************************************************************)
DisposedNeverMutatesState ==
    /\ (~resOwnerAlive =>
            /\ resState      = resDisposedSnap.state
            /\ resLoading    = resDisposedSnap.loading
            /\ resVal        = resDisposedSnap.val
            /\ resHasVal     = resDisposedSnap.hasVal
            /\ resErr        = resDisposedSnap.err
            /\ resAppliedGen = resDisposedSnap.appliedGen)
    /\ (~actOwnerAlive =>
            /\ actState      = actDisposedSnap.state
            /\ actPending    = actDisposedSnap.pending
            /\ actVal        = actDisposedSnap.val
            /\ actHasVal     = actDisposedSnap.hasVal
            /\ actErr        = actDisposedSnap.err
            /\ actAppliedGen = actDisposedSnap.appliedGen)

(***************************************************************************)
(* Safety Invariant 5: ConsistentLoadingFlag                               *)
(*  Resource.Loading() and Action.Pending() always agree with their        *)
(*  underlying lifecycle states, error flags, and value availability.      *)
(***************************************************************************)
ConsistentLoadingFlag ==
    /\ resLoading = (resState \in {"pending", "refreshing"})
    /\ (resState = "refreshing" => (resKeepPrev /\ resHasVal))
    /\ (resState = "ready"      => (resHasVal /\ resErr = NoErr))
    /\ (resState = "errored"    => (resErr # NoErr))
    /\ (resLoading              => (resErr = NoErr))
    /\ actPending = (actState = "pending")
    /\ (actState = "success"    => (actHasVal /\ actErr = NoErr))
    /\ (actState = "error"      => (actErr # NoErr))
    /\ (actState = "idle"       => (~actHasVal /\ actVal = 0 /\ actErr = NoErr))
    /\ (actPending              => (actErr = NoErr))

(***************************************************************************)
(* State-space bound for TLC finite model checking                         *)
(***************************************************************************)
StateConstraint ==
    (resGen - 1) + actGen <= MaxTotalOps

====
