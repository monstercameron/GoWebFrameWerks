package rxmodel_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ============================================================================
// Pure-Go Executable Reference Model for formal/rxmodel/RxAsync.tla (TST-3)
// ============================================================================

type asyncApplyRecord struct {
	respGen int
	curGen  int
	prevGen int
}

type resReq struct {
	gen int
	key int
}

type actReq struct {
	gen   int
	input int
}

type resSnapshot struct {
	state      rx.ResourceState
	loading    bool
	val        int
	hasVal     bool
	errCode    int
	appliedGen int
}

type actSnapshot struct {
	state      string // "idle", "pending", "success", "error"
	pending    bool
	val        int
	hasVal     bool
	errCode    int
	appliedGen int
}

// rxAsyncModel is a direct, zero-dependency Go implementation of RxAsync.tla.
type rxAsyncModel struct {
	// Resource state
	resKeepPrev     bool
	resOwnerAlive   bool
	resSourceKey    int
	resGen          int
	resState        rx.ResourceState
	resLoading      bool
	resVal          int
	resHasVal       bool
	resErrCode      int
	resInFlight     []resReq
	resAppliedGen   int
	resReadyKey     int
	resLastApply    asyncApplyRecord
	resDisposedSnap resSnapshot

	// Action state (ActionLatest generation model)
	actOwnerAlive   bool
	actGen          int
	actState        string
	actPending      bool
	actVal          int
	actHasVal       bool
	actErrCode      int
	actInFlight     []actReq
	actAppliedGen   int
	actSuccessInput int
	actLastApply    asyncApplyRecord
	actDisposedSnap actSnapshot
}

func newRxAsyncModel(initKey int, keepPrev bool) *rxAsyncModel {
	return &rxAsyncModel{
		resKeepPrev:   keepPrev,
		resOwnerAlive: true,
		resSourceKey:  initKey,
		resGen:        1,
		resState:      rx.ResourcePending,
		resLoading:    true,
		resInFlight:   []resReq{{gen: 1, key: initKey}},

		actOwnerAlive: true,
		actGen:        0,
		actState:      "idle",
	}
}

func (m *rxAsyncModel) clone() *rxAsyncModel {
	cp := *m
	cp.resInFlight = append([]resReq(nil), m.resInFlight...)
	cp.actInFlight = append([]actReq(nil), m.actInFlight...)
	return &cp
}

func (m *rxAsyncModel) resourceSourceChange(k int) (started bool, gen int) {
	if !m.resOwnerAlive || k == m.resSourceKey {
		return false, m.resGen
	}
	m.resSourceKey = k
	m.resGen++
	if m.resHasVal && m.resKeepPrev {
		m.resState = rx.ResourceRefreshing
	} else {
		m.resState = rx.ResourcePending
	}
	m.resLoading = true
	m.resErrCode = 0
	m.resInFlight = append(m.resInFlight, resReq{gen: m.resGen, key: k})
	return true, m.resGen
}

func (m *rxAsyncModel) resourceRefetch() (started bool, gen int) {
	if !m.resOwnerAlive {
		return false, m.resGen
	}
	m.resGen++
	if m.resHasVal && m.resKeepPrev {
		m.resState = rx.ResourceRefreshing
	} else {
		m.resState = rx.ResourcePending
	}
	m.resLoading = true
	m.resErrCode = 0
	m.resInFlight = append(m.resInFlight, resReq{gen: m.resGen, key: m.resSourceKey})
	return true, m.resGen
}

func (m *rxAsyncModel) resourceCompleteReady(idx int) {
	req := m.resInFlight[idx]
	m.resInFlight = append(m.resInFlight[:idx], m.resInFlight[idx+1:]...)
	if m.resOwnerAlive && req.gen == m.resGen {
		m.resLastApply = asyncApplyRecord{
			respGen: req.gen,
			curGen:  m.resGen,
			prevGen: m.resAppliedGen,
		}
		m.resState = rx.ResourceReady
		m.resLoading = false
		m.resVal = req.key
		m.resHasVal = true
		m.resErrCode = 0
		m.resAppliedGen = req.gen
		m.resReadyKey = req.key
	}
}

func (m *rxAsyncModel) resourceCompleteError(idx int, errCode int) {
	req := m.resInFlight[idx]
	m.resInFlight = append(m.resInFlight[:idx], m.resInFlight[idx+1:]...)
	if m.resOwnerAlive && req.gen == m.resGen {
		m.resLastApply = asyncApplyRecord{
			respGen: req.gen,
			curGen:  m.resGen,
			prevGen: m.resAppliedGen,
		}
		m.resState = rx.ResourceErrored
		m.resLoading = false
		m.resErrCode = errCode
		m.resAppliedGen = req.gen
	}
}

func (m *rxAsyncModel) resourceCancel() {
	if !m.resOwnerAlive {
		return
	}
	m.resGen++
	// Cancel returns an in-flight Resource to its last settled state: Ready with the
	// previous value, or Unresolved when there is none. A settled Resource is untouched.
	if m.resState != rx.ResourcePending && m.resState != rx.ResourceRefreshing {
		return
	}
	if m.resHasVal {
		m.resState = rx.ResourceReady
	} else {
		m.resState = rx.ResourceUnresolved
	}
	m.resLoading = false
}

func (m *rxAsyncModel) disposeResourceOwner() {
	if !m.resOwnerAlive {
		return
	}
	m.resOwnerAlive = false
	m.resDisposedSnap = resSnapshot{
		state:      m.resState,
		loading:    m.resLoading,
		val:        m.resVal,
		hasVal:     m.resHasVal,
		errCode:    m.resErrCode,
		appliedGen: m.resAppliedGen,
	}
}

func (m *rxAsyncModel) actionRun(in int) (started bool, gen int) {
	if !m.actOwnerAlive {
		return false, m.actGen
	}
	m.actGen++
	m.actState = "pending"
	m.actPending = true
	m.actErrCode = 0
	m.actInFlight = append(m.actInFlight, actReq{gen: m.actGen, input: in})
	return true, m.actGen
}

func (m *rxAsyncModel) actionCompleteSuccess(idx int) {
	req := m.actInFlight[idx]
	m.actInFlight = append(m.actInFlight[:idx], m.actInFlight[idx+1:]...)
	if m.actOwnerAlive && req.gen == m.actGen {
		m.actLastApply = asyncApplyRecord{
			respGen: req.gen,
			curGen:  m.actGen,
			prevGen: m.actAppliedGen,
		}
		m.actState = "success"
		m.actPending = false
		m.actVal = req.input
		m.actHasVal = true
		m.actErrCode = 0
		m.actAppliedGen = req.gen
		m.actSuccessInput = req.input
	}
}

func (m *rxAsyncModel) actionCompleteError(idx int, errCode int) {
	req := m.actInFlight[idx]
	m.actInFlight = append(m.actInFlight[:idx], m.actInFlight[idx+1:]...)
	if m.actOwnerAlive && req.gen == m.actGen {
		m.actLastApply = asyncApplyRecord{
			respGen: req.gen,
			curGen:  m.actGen,
			prevGen: m.actAppliedGen,
		}
		m.actState = "error"
		m.actPending = false
		m.actErrCode = errCode
		m.actAppliedGen = req.gen
	}
}

func (m *rxAsyncModel) actionReset() {
	if !m.actOwnerAlive {
		return
	}
	m.actGen++
	m.actState = "idle"
	m.actPending = false
	m.actVal = 0
	m.actHasVal = false
	m.actErrCode = 0
	m.actSuccessInput = 0
}

func (m *rxAsyncModel) disposeActionOwner() {
	if !m.actOwnerAlive {
		return
	}
	m.actOwnerAlive = false
	m.actDisposedSnap = actSnapshot{
		state:      m.actState,
		pending:    m.actPending,
		val:        m.actVal,
		hasVal:     m.actHasVal,
		errCode:    m.actErrCode,
		appliedGen: m.actAppliedGen,
	}
}

// verifyInvariants checks all 5 safety invariants from RxAsync.tla:
// TypeOK, NoStaleResourceOverwrite, NoStaleActionOverwrite,
// DisposedNeverMutatesState, ConsistentLoadingFlag.
func (m *rxAsyncModel) verifyInvariants() error {
	// 1. TypeOK
	if m.resGen < 1 || m.resAppliedGen < 0 || m.resErrCode < 0 {
		return fmt.Errorf("TypeOK violated for Resource: gen=%d appliedGen=%d err=%d", m.resGen, m.resAppliedGen, m.resErrCode)
	}
	if m.actGen < 0 || m.actAppliedGen < 0 || m.actErrCode < 0 {
		return fmt.Errorf("TypeOK violated for Action: gen=%d appliedGen=%d err=%d", m.actGen, m.actAppliedGen, m.actErrCode)
	}
	switch m.actState {
	case "idle", "pending", "success", "error":
	default:
		return fmt.Errorf("TypeOK violated: invalid actState %q", m.actState)
	}

	// 2. NoStaleResourceOverwrite
	if m.resAppliedGen > m.resGen {
		return fmt.Errorf("NoStaleResourceOverwrite: appliedGen %d > curGen %d", m.resAppliedGen, m.resGen)
	}
	if m.resLastApply != (asyncApplyRecord{}) {
		if m.resLastApply.respGen != m.resLastApply.curGen {
			return fmt.Errorf("NoStaleResourceOverwrite: stale respGen %d applied at curGen %d", m.resLastApply.respGen, m.resLastApply.curGen)
		}
		if m.resLastApply.prevGen >= m.resLastApply.respGen {
			return fmt.Errorf("NoStaleResourceOverwrite: non-monotonic apply prevGen=%d respGen=%d", m.resLastApply.prevGen, m.resLastApply.respGen)
		}
		if m.resAppliedGen != m.resLastApply.respGen {
			return fmt.Errorf("NoStaleResourceOverwrite: appliedGen %d != lastApply.respGen %d", m.resAppliedGen, m.resLastApply.respGen)
		}
	}
	if m.resHasVal && (m.resVal != m.resReadyKey || m.resReadyKey <= 0) {
		return fmt.Errorf("NoStaleResourceOverwrite: resVal=%d != resReadyKey=%d", m.resVal, m.resReadyKey)
	}
	if m.resState == rx.ResourceReady && (!m.resHasVal || m.resAppliedGen <= 0 || m.resVal != m.resReadyKey) {
		return fmt.Errorf("NoStaleResourceOverwrite: ready state inconsistent hasVal=%v appliedGen=%d val=%d key=%d",
			m.resHasVal, m.resAppliedGen, m.resVal, m.resReadyKey)
	}
	if (m.resState == rx.ResourcePending || m.resState == rx.ResourceRefreshing) && m.resAppliedGen >= m.resGen {
		return fmt.Errorf("NoStaleResourceOverwrite: loading resource has appliedGen %d >= curGen %d", m.resAppliedGen, m.resGen)
	}

	// 3. NoStaleActionOverwrite
	if m.actAppliedGen > m.actGen {
		return fmt.Errorf("NoStaleActionOverwrite: appliedGen %d > curGen %d", m.actAppliedGen, m.actGen)
	}
	if m.actLastApply != (asyncApplyRecord{}) {
		if m.actLastApply.respGen != m.actLastApply.curGen {
			return fmt.Errorf("NoStaleActionOverwrite: stale respGen %d applied at curGen %d", m.actLastApply.respGen, m.actLastApply.curGen)
		}
		if m.actLastApply.prevGen >= m.actLastApply.respGen {
			return fmt.Errorf("NoStaleActionOverwrite: non-monotonic apply prevGen=%d respGen=%d", m.actLastApply.prevGen, m.actLastApply.respGen)
		}
		if m.actAppliedGen != m.actLastApply.respGen {
			return fmt.Errorf("NoStaleActionOverwrite: appliedGen %d != lastApply.respGen %d", m.actAppliedGen, m.actLastApply.respGen)
		}
	}
	if m.actHasVal && (m.actVal != m.actSuccessInput || m.actSuccessInput <= 0) {
		return fmt.Errorf("NoStaleActionOverwrite: actVal=%d != actSuccessInput=%d", m.actVal, m.actSuccessInput)
	}
	if m.actState == "success" && (!m.actHasVal || m.actAppliedGen <= 0 || m.actVal != m.actSuccessInput) {
		return fmt.Errorf("NoStaleActionOverwrite: success state inconsistent hasVal=%v appliedGen=%d val=%d input=%d",
			m.actHasVal, m.actAppliedGen, m.actVal, m.actSuccessInput)
	}
	if m.actState == "pending" && m.actAppliedGen >= m.actGen {
		return fmt.Errorf("NoStaleActionOverwrite: pending action has appliedGen %d >= curGen %d", m.actAppliedGen, m.actGen)
	}

	// 4. DisposedNeverMutatesState
	if !m.resOwnerAlive {
		cur := resSnapshot{
			state:      m.resState,
			loading:    m.resLoading,
			val:        m.resVal,
			hasVal:     m.resHasVal,
			errCode:    m.resErrCode,
			appliedGen: m.resAppliedGen,
		}
		if cur != m.resDisposedSnap {
			return fmt.Errorf("DisposedNeverMutatesState (Resource): mutated from %+v to %+v", m.resDisposedSnap, cur)
		}
	}
	if !m.actOwnerAlive {
		cur := actSnapshot{
			state:      m.actState,
			pending:    m.actPending,
			val:        m.actVal,
			hasVal:     m.actHasVal,
			errCode:    m.actErrCode,
			appliedGen: m.actAppliedGen,
		}
		if cur != m.actDisposedSnap {
			return fmt.Errorf("DisposedNeverMutatesState (Action): mutated from %+v to %+v", m.actDisposedSnap, cur)
		}
	}

	// 5. ConsistentLoadingFlag
	wantResLoading := m.resState == rx.ResourcePending || m.resState == rx.ResourceRefreshing
	if m.resLoading != wantResLoading {
		return fmt.Errorf("ConsistentLoadingFlag (Resource): loading=%v for state=%v", m.resLoading, m.resState)
	}
	if m.resState == rx.ResourceRefreshing && (!m.resKeepPrev || !m.resHasVal) {
		return fmt.Errorf("ConsistentLoadingFlag (Resource): refreshing without keepPrev=%v hasVal=%v", m.resKeepPrev, m.resHasVal)
	}
	if m.resState == rx.ResourceReady && (!m.resHasVal || m.resErrCode != 0) {
		return fmt.Errorf("ConsistentLoadingFlag (Resource): ready with hasVal=%v err=%d", m.resHasVal, m.resErrCode)
	}
	if m.resState == rx.ResourceErrored && m.resErrCode == 0 {
		return fmt.Errorf("ConsistentLoadingFlag (Resource): errored with err=0")
	}
	if m.resLoading && m.resErrCode != 0 {
		return fmt.Errorf("ConsistentLoadingFlag (Resource): loading with non-zero err=%d", m.resErrCode)
	}

	wantActPending := m.actState == "pending"
	if m.actPending != wantActPending {
		return fmt.Errorf("ConsistentLoadingFlag (Action): pending=%v for state=%q", m.actPending, m.actState)
	}
	if m.actState == "success" && (!m.actHasVal || m.actErrCode != 0) {
		return fmt.Errorf("ConsistentLoadingFlag (Action): success with hasVal=%v err=%d", m.actHasVal, m.actErrCode)
	}
	if m.actState == "error" && m.actErrCode == 0 {
		return fmt.Errorf("ConsistentLoadingFlag (Action): error with err=0")
	}
	if m.actState == "idle" && (m.actHasVal || m.actVal != 0 || m.actErrCode != 0) {
		return fmt.Errorf("ConsistentLoadingFlag (Action): idle with hasVal=%v val=%d err=%d", m.actHasVal, m.actVal, m.actErrCode)
	}
	if m.actPending && m.actErrCode != 0 {
		return fmt.Errorf("ConsistentLoadingFlag (Action): pending with non-zero err=%d", m.actErrCode)
	}

	return nil
}

// ============================================================================
// 1. Exhaustive Finite-State BFS Model Check (mirroring RxAsync.cfg)
// ============================================================================

func TestRxAsyncExhaustiveModelBFS(t *testing.T) {
	const (
		maxGen      = 3
		maxTotalOps = 4
	)
	keys := []int{1, 2}
	inputs := []int{1, 2}
	errCodes := []int{1}

	encode := func(m *rxAsyncModel) string {
		return fmt.Sprintf(
			"R(%v,%v,%d,%d,%d,%v,%d,%v,%d,%d,%d,%v,%v,%v)|A(%v,%d,%s,%v,%d,%v,%d,%d,%d,%v,%v,%v)",
			m.resKeepPrev, m.resOwnerAlive, m.resSourceKey, m.resGen, m.resState,
			m.resLoading, m.resVal, m.resHasVal, m.resErrCode, m.resAppliedGen, m.resReadyKey,
			m.resLastApply, m.resDisposedSnap, m.resInFlight,
			m.actOwnerAlive, m.actGen, m.actState, m.actPending, m.actVal, m.actHasVal,
			m.actErrCode, m.actAppliedGen, m.actSuccessInput, m.actLastApply, m.actDisposedSnap,
			m.actInFlight,
		)
	}

	visited := make(map[string]struct{}, 16384)
	queue := []*rxAsyncModel{
		newRxAsyncModel(1, false),
		newRxAsyncModel(1, true),
	}
	for _, initState := range queue {
		if err := initState.verifyInvariants(); err != nil {
			t.Fatalf("init invariant failed: %v", err)
		}
		visited[encode(initState)] = struct{}{}
	}

	transitions := 0
	enqueue := func(next *rxAsyncModel) {
		transitions++
		if (next.resGen-1)+next.actGen > maxTotalOps {
			return
		}
		if err := next.verifyInvariants(); err != nil {
			t.Fatalf("BFS invariant violation after %d transitions: %v", transitions, err)
		}
		k := encode(next)
		if _, seen := visited[k]; !seen {
			visited[k] = struct{}{}
			queue = append(queue, next)
		}
	}

	for head := 0; head < len(queue); head++ {
		cur := queue[head]

		// Resource transitions
		if cur.resOwnerAlive && cur.resGen < maxGen {
			for _, k := range keys {
				if k != cur.resSourceKey {
					next := cur.clone()
					next.resourceSourceChange(k)
					enqueue(next)
				}
			}
			nextRefetch := cur.clone()
			nextRefetch.resourceRefetch()
			enqueue(nextRefetch)

			nextCancel := cur.clone()
			nextCancel.resourceCancel()
			enqueue(nextCancel)
		}
		for i := range cur.resInFlight {
			nextReady := cur.clone()
			nextReady.resourceCompleteReady(i)
			enqueue(nextReady)

			for _, ec := range errCodes {
				nextErr := cur.clone()
				nextErr.resourceCompleteError(i, ec)
				enqueue(nextErr)
			}
		}
		if cur.resOwnerAlive {
			nextDispose := cur.clone()
			nextDispose.disposeResourceOwner()
			enqueue(nextDispose)
		}

		// Action transitions
		if cur.actOwnerAlive && cur.actGen < maxGen {
			for _, in := range inputs {
				nextRun := cur.clone()
				nextRun.actionRun(in)
				enqueue(nextRun)
			}
			nextReset := cur.clone()
			nextReset.actionReset()
			enqueue(nextReset)
		}
		for i := range cur.actInFlight {
			nextOk := cur.clone()
			nextOk.actionCompleteSuccess(i)
			enqueue(nextOk)

			for _, ec := range errCodes {
				nextErr := cur.clone()
				nextErr.actionCompleteError(i, ec)
				enqueue(nextErr)
			}
		}
		if cur.actOwnerAlive {
			nextDispose := cur.clone()
			nextDispose.disposeActionOwner()
			enqueue(nextDispose)
		}
	}

	if len(visited) < 1000 {
		t.Fatalf("unexpectedly small BFS state space: %d distinct states", len(visited))
	}
	t.Logf("RxAsync BFS verified %d distinct states (%d transitions), 0 invariant violations", len(visited), transitions)
}

// ============================================================================
// Harness Driving Pure-Go Model AND Real rx.Resource + rx.Action in Lockstep
// ============================================================================

type asyncOutcome struct {
	val     int
	errCode int
}

type flightHandle struct {
	arg  int
	ctx  context.Context
	gate chan asyncOutcome
}

type trackedFlight struct {
	gen    int
	handle *flightHandle
}

type asyncErr struct {
	code int
}

func (e asyncErr) Error() string {
	return fmt.Sprintf("async-err-%d", e.code)
}

func errCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ae asyncErr
	if errors.As(err, &ae) {
		return ae.code
	}
	return -1
}

type realResSnapshot struct {
	state    rx.ResourceState
	loading  bool
	readyVal int
	readyOK  bool
	peekVal  int
	peekOK   bool
	errCode  int
}

type realActSnapshot struct {
	pending bool
	val     int
	hasVal  bool
	errCode int
}

func captureRealRes(r *rx.Resource[int]) realResSnapshot {
	rv, rok := r.Data(rx.Untracked())
	pv, pok := r.PeekData()
	return realResSnapshot{
		state:    r.State(rx.Untracked()),
		loading:  r.IsLoading(rx.Untracked()),
		readyVal: rv,
		readyOK:  rok,
		peekVal:  pv,
		peekOK:   pok,
		errCode:  errCodeOf(r.Err(rx.Untracked())),
	}
}

func captureRealAct(a *rx.Action[int, int]) realActSnapshot {
	v, ok := a.Data(rx.Untracked())
	return realActSnapshot{
		pending: a.IsPending(rx.Untracked()),
		val:     v,
		hasVal:  ok,
		errCode: errCodeOf(a.Err(rx.Untracked())),
	}
}

type asyncDiffHarness struct {
	t     testing.TB
	model *rxAsyncModel

	resCtx     context.Context
	resOwner   *rx.Owner
	resSrc     *rx.Signal[int]
	res        *rx.Resource[int]
	resSpawned chan *flightHandle
	resFlights []trackedFlight
	resFrozen  *realResSnapshot

	actCtx     context.Context
	actOwner   *rx.Owner
	act        *rx.Action[int, int]
	actSpawned chan *flightHandle
	actFlights []trackedFlight
	actFrozen  *realActSnapshot

	// done is closed by close so a fetcher still blocked on its gate is released on every
	// path, including a t.Fatalf that skips the normal teardown.
	done   chan struct{}
	closed bool
}

func newAsyncDiffHarness(t testing.TB, initKey int, keepPrev bool) *asyncDiffHarness {
	t.Helper()
	resCtx, resOwner := rx.NewRootContext(context.Background())
	actCtx, actOwner := rx.NewRootContext(context.Background())

	h := &asyncDiffHarness{
		t:          t,
		model:      newRxAsyncModel(initKey, keepPrev),
		resCtx:     resCtx,
		resOwner:   resOwner,
		resSrc:     rx.New(initKey),
		resSpawned: make(chan *flightHandle, 64),
		actCtx:     actCtx,
		actOwner:   actOwner,
		actSpawned: make(chan *flightHandle, 64),
		done:       make(chan struct{}),
	}

	var resOpts []rx.ResourceOption[int]
	if keepPrev {
		resOpts = append(resOpts, rx.WithKeepPrevious[int]())
	}

	h.res = rx.NewResourceSource(resCtx, h.resSrc.Get, func(fctx context.Context, key int) (int, error) {
		fh := &flightHandle{
			arg:  key,
			ctx:  fctx,
			gate: make(chan asyncOutcome, 1),
		}
		h.resSpawned <- fh
		var out asyncOutcome
		select {
		case out = <-fh.gate:
		case <-h.done:
			return 0, fctx.Err()
		}
		if out.errCode != 0 {
			return 0, asyncErr{code: out.errCode}
		}
		return out.val, nil
	}, resOpts...)

	h.act = rx.NewAction(actCtx, func(actx context.Context, in int) (int, error) {
		fh := &flightHandle{
			arg:  in,
			ctx:  actx,
			gate: make(chan asyncOutcome, 1),
		}
		h.actSpawned <- fh
		var out asyncOutcome
		select {
		case out = <-fh.gate:
		case <-h.done:
			return 0, actx.Err()
		}
		if out.errCode != 0 {
			return 0, asyncErr{code: out.errCode}
		}
		return out.val, nil
	}, rx.WithConcurrency(rx.ActionLatest))

	synctest.Wait()
	select {
	case fh := <-h.resSpawned:
		if fh.arg != initKey {
			t.Fatalf("initial Resource fetch arg=%d, want %d", fh.arg, initKey)
		}
		h.resFlights = append(h.resFlights, trackedFlight{gen: 1, handle: fh})
	default:
		t.Fatalf("initial Resource fetch did not start")
	}

	h.verify("init")
	return h
}

func (h *asyncDiffHarness) close() {
	if h.closed {
		return
	}
	h.closed = true
	defer synctest.Wait()
	defer close(h.done)
	if h.model.resOwnerAlive {
		h.resOwner.Dispose()
	}
	if h.model.actOwnerAlive {
		h.actOwner.Dispose()
	}
	for _, f := range h.resFlights {
		f.handle.gate <- asyncOutcome{val: f.handle.arg}
	}
	h.resFlights = nil
	for _, f := range h.actFlights {
		f.handle.gate <- asyncOutcome{val: f.handle.arg}
	}
	h.actFlights = nil
}

func (h *asyncDiffHarness) stepResourceSourceChange(k int) {
	started, gen := h.model.resourceSourceChange(k)
	h.resSrc.Set(k)
	synctest.Wait()
	if started {
		select {
		case fh := <-h.resSpawned:
			if fh.arg != k {
				h.t.Fatalf("ResourceSourceChange(%d) spawned fetch with arg=%d", k, fh.arg)
			}
			h.resFlights = append(h.resFlights, trackedFlight{gen: gen, handle: fh})
		default:
			h.t.Fatalf("ResourceSourceChange(%d) expected new fetch goroutine", k)
		}
	} else {
		select {
		case fh := <-h.resSpawned:
			h.t.Fatalf("ResourceSourceChange(%d) unexpectedly spawned fetch (arg=%d) while ownerAlive=%v", k, fh.arg, h.model.resOwnerAlive)
		default:
		}
	}
	h.verify(fmt.Sprintf("ResourceSourceChange(%d)", k))
}

func (h *asyncDiffHarness) stepResourceRefetch() {
	started, gen := h.model.resourceRefetch()
	h.res.Refetch()
	synctest.Wait()
	if started {
		select {
		case fh := <-h.resSpawned:
			if fh.arg != h.model.resSourceKey {
				h.t.Fatalf("ResourceRefetch spawned fetch with arg=%d, want %d", fh.arg, h.model.resSourceKey)
			}
			h.resFlights = append(h.resFlights, trackedFlight{gen: gen, handle: fh})
		default:
			h.t.Fatalf("ResourceRefetch expected new fetch goroutine")
		}
	} else {
		select {
		case fh := <-h.resSpawned:
			h.t.Fatalf("ResourceRefetch unexpectedly spawned fetch (arg=%d) after dispose", fh.arg)
		default:
		}
	}
	h.verify("ResourceRefetch")
}

func (h *asyncDiffHarness) stepResourceComplete(idx int, errCode int) {
	flight := h.resFlights[idx]
	h.resFlights = append(h.resFlights[:idx], h.resFlights[idx+1:]...)

	if errCode == 0 {
		h.model.resourceCompleteReady(idx)
		flight.handle.gate <- asyncOutcome{val: flight.handle.arg}
	} else {
		h.model.resourceCompleteError(idx, errCode)
		flight.handle.gate <- asyncOutcome{errCode: errCode}
	}
	synctest.Wait()
	h.verify(fmt.Sprintf("ResourceComplete(gen=%d,key=%d,err=%d)", flight.gen, flight.handle.arg, errCode))
}

func (h *asyncDiffHarness) stepResourceCancel() {
	h.model.resourceCancel()
	h.res.Cancel()
	synctest.Wait()
	h.verify("ResourceCancel")
}

func (h *asyncDiffHarness) stepDisposeResourceOwner() {
	wasAlive := h.model.resOwnerAlive
	if wasAlive {
		snap := captureRealRes(h.res)
		h.resFrozen = &snap
	}
	h.model.disposeResourceOwner()
	h.resOwner.Dispose()
	synctest.Wait()
	h.verify("DisposeResourceOwner")
}

func (h *asyncDiffHarness) stepActionRun(in int) {
	started, gen := h.model.actionRun(in)
	h.act.Submit(in)
	synctest.Wait()
	if started {
		select {
		case fh := <-h.actSpawned:
			if fh.arg != in {
				h.t.Fatalf("ActionRun(%d) spawned execution with arg=%d", in, fh.arg)
			}
			h.actFlights = append(h.actFlights, trackedFlight{gen: gen, handle: fh})
		default:
			h.t.Fatalf("ActionRun(%d) expected new goroutine", in)
		}
	} else {
		select {
		case fh := <-h.actSpawned:
			h.t.Fatalf("ActionRun(%d) unexpectedly spawned goroutine after dispose (arg=%d)", in, fh.arg)
		default:
		}
	}
	h.verify(fmt.Sprintf("ActionRun(%d)", in))
}

func (h *asyncDiffHarness) stepActionComplete(idx int, errCode int) {
	flight := h.actFlights[idx]
	h.actFlights = append(h.actFlights[:idx], h.actFlights[idx+1:]...)

	if errCode == 0 {
		h.model.actionCompleteSuccess(idx)
		flight.handle.gate <- asyncOutcome{val: flight.handle.arg}
	} else {
		h.model.actionCompleteError(idx, errCode)
		flight.handle.gate <- asyncOutcome{errCode: errCode}
	}
	synctest.Wait()
	h.verify(fmt.Sprintf("ActionComplete(gen=%d,in=%d,err=%d)", flight.gen, flight.handle.arg, errCode))
}

func (h *asyncDiffHarness) stepActionReset() {
	h.model.actionReset()
	h.act.Reset()
	synctest.Wait()
	h.verify("ActionReset")
}

func (h *asyncDiffHarness) stepDisposeActionOwner() {
	wasAlive := h.model.actOwnerAlive
	if wasAlive {
		snap := captureRealAct(h.act)
		h.actFrozen = &snap
	}
	h.model.disposeActionOwner()
	h.actOwner.Dispose()
	synctest.Wait()
	h.verify("DisposeActionOwner")
}

func (h *asyncDiffHarness) verify(step string) {
	h.t.Helper()
	if err := h.model.verifyInvariants(); err != nil {
		h.t.Fatalf("step %s: formal model invariant violated: %v", step, err)
	}

	// Verify real Resource matches model
	rs := captureRealRes(h.res)
	if rs.state != h.model.resState {
		h.t.Fatalf("step %s: Resource.State got %v, model wants %v", step, rs.state, h.model.resState)
	}
	if rs.loading != h.model.resLoading {
		h.t.Fatalf("step %s: Resource.Loading got %v, model wants %v", step, rs.loading, h.model.resLoading)
	}
	wantReadyOK := h.model.resHasVal && (h.model.resState == rx.ResourceReady || (h.model.resState == rx.ResourceRefreshing && h.model.resKeepPrev))
	wantReadyVal := 0
	if wantReadyOK {
		wantReadyVal = h.model.resVal
	}
	if rs.readyOK != wantReadyOK || rs.readyVal != wantReadyVal {
		h.t.Fatalf("step %s: Resource.Ready got (%d, %v), model wants (%d, %v)", step, rs.readyVal, rs.readyOK, wantReadyVal, wantReadyOK)
	}
	wantPeekVal := 0
	if h.model.resHasVal {
		wantPeekVal = h.model.resVal
	}
	if rs.peekOK != h.model.resHasVal || rs.peekVal != wantPeekVal {
		h.t.Fatalf("step %s: Resource.Peek got (%d, %v), model wants (%d, %v)", step, rs.peekVal, rs.peekOK, wantPeekVal, h.model.resHasVal)
	}
	if rs.errCode != h.model.resErrCode {
		h.t.Fatalf("step %s: Resource.Err code got %d, model wants %d", step, rs.errCode, h.model.resErrCode)
	}
	if h.resFrozen != nil && rs != *h.resFrozen {
		h.t.Fatalf("step %s: real Resource mutated after Owner.Dispose: before=%+v after=%+v", step, *h.resFrozen, rs)
	}

	// Verify real Action matches model
	as := captureRealAct(h.act)
	if as.pending != h.model.actPending {
		h.t.Fatalf("step %s: Action.Pending got %v, model wants %v", step, as.pending, h.model.actPending)
	}
	wantActVal := 0
	if h.model.actHasVal {
		wantActVal = h.model.actVal
	}
	if as.hasVal != h.model.actHasVal || as.val != wantActVal {
		h.t.Fatalf("step %s: Action.Value got (%d, %v), model wants (%d, %v)", step, as.val, as.hasVal, wantActVal, h.model.actHasVal)
	}
	if as.errCode != h.model.actErrCode {
		h.t.Fatalf("step %s: Action.Err code got %d, model wants %d", step, as.errCode, h.model.actErrCode)
	}
	if h.actFrozen != nil && as != *h.actFrozen {
		h.t.Fatalf("step %s: real Action mutated after Owner.Dispose: before=%+v after=%+v", step, *h.actFrozen, as)
	}
}

// ============================================================================
// 2. Targeted Deterministic Differential Scenarios
// ============================================================================

func TestRxAsyncTargetedScenarios(t *testing.T) {
	t.Run("Resource_OutOfOrderStaleRejection_KeepPreviousFalseAndTrue", func(t *testing.T) {
		for _, keepPrev := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				h := newAsyncDiffHarness(t, 1, keepPrev)
				defer h.close()

				// Source changes 1 -> 2 -> 3 while gen 1 and gen 2 are still in flight.
				h.stepResourceSourceChange(2)
				h.stepResourceSourceChange(3)

				// Gen 1 (stale) tries to resolve Ready while gen 3 is still loading -> must be rejected!
				h.stepResourceComplete(0, 0)
				if !h.res.IsLoading(rx.Untracked()) {
					t.Fatalf("stale gen 1 cleared Loading while gen 3 is in flight")
				}

				// Gen 3 (current) resolves Ready(3).
				h.stepResourceComplete(1, 0)
				if v, ok := h.res.Data(rx.Untracked()); !ok || v != 3 {
					t.Fatalf("expected Ready(3), got (%d, %v)", v, ok)
				}

				// Gen 2 (stale) arrives late with Error(1) -> must NEVER overwrite Ready(3)!
				h.stepResourceComplete(0, 1)
				if v, ok := h.res.Data(rx.Untracked()); !ok || v != 3 {
					t.Fatalf("stale gen 2 error overwrote Ready(3): got (%d, %v)", v, ok)
				}

				// Source change 3 -> 1 tests Pending vs Refreshing when keepPrevious varies.
				h.stepResourceSourceChange(1)
				if keepPrev {
					if h.res.State(rx.Untracked()) != rx.ResourceRefreshing {
						t.Fatalf("expected ResourceRefreshing with keepPrev=true, got %v", h.res.State(rx.Untracked()))
					}
					if v, ok := h.res.Data(rx.Untracked()); !ok || v != 3 {
						t.Fatalf("expected previous Ready(3) during Refreshing, got (%d, %v)", v, ok)
					}
				} else {
					if h.res.State(rx.Untracked()) != rx.ResourcePending {
						t.Fatalf("expected ResourcePending with keepPrev=false, got %v", h.res.State(rx.Untracked()))
					}
				}

				// Refetch cancels gen 4, starts gen 5; gen 4 completes late and is ignored.
				h.stepResourceRefetch()
				h.stepResourceComplete(0, 0) // stale gen 4
				h.stepResourceComplete(0, 0) // current gen 5
			})
		}
	})

	t.Run("Resource_CancelRestoresSettledStateAndOwnerDisposeFreezes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newAsyncDiffHarness(t, 1, true)
			defer h.close()

			// Resolve gen 1 -> Ready(1).
			h.stepResourceComplete(0, 0)

			// Start gen 2, then Cancel(); verify context was cancelled and late completion is rejected.
			h.stepResourceSourceChange(2)
			cancelledCtx := h.resFlights[0].handle.ctx
			h.stepResourceCancel()
			if cancelledCtx.Err() == nil {
				t.Fatalf("expected Resource.Cancel() to cancel in-flight fetch context")
			}
			if got := h.res.State(rx.Untracked()); got != rx.ResourceReady {
				t.Fatalf("Resource.Cancel() state got %v, want %v (restored settled state)", got, rx.ResourceReady)
			}
			h.stepResourceComplete(0, 1) // late error from cancelled gen 2 must be ignored

			// Start gen 4 via Refetch, then Dispose owner; verify context cancelled & state frozen forever.
			h.stepResourceRefetch()
			disposedCtx := h.resFlights[0].handle.ctx
			h.stepDisposeResourceOwner()
			if disposedCtx.Err() == nil {
				t.Fatalf("expected Owner.Dispose() to cancel in-flight Resource fetch context")
			}

			// Late completion, source mutation, and Refetch after Dispose must NEVER mutate state.
			h.stepResourceComplete(0, 0)
			h.stepResourceSourceChange(3)
			h.stepResourceRefetch()
		})
	})

	t.Run("Action_OverlappingOutOfOrderResetAndDispose", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newAsyncDiffHarness(t, 1, false)
			defer h.close()

			// Overlapping submissions: gen 1 (in=10), gen 2 (in=20), gen 3 (in=30).
			h.stepActionRun(10)
			ctx1 := h.actFlights[0].handle.ctx
			h.stepActionRun(20)
			if ctx1.Err() == nil {
				t.Fatalf("expected ActionLatest to cancel prior in-flight context")
			}
			h.stepActionRun(30)

			// Gen 1 (stale) finishes while gen 3 is pending -> rejected!
			h.stepActionComplete(0, 0)
			if !h.act.IsPending(rx.Untracked()) {
				t.Fatalf("stale action gen 1 cleared Pending while gen 3 is in flight")
			}

			// Gen 3 (current) succeeds with 30.
			h.stepActionComplete(1, 0)
			if v, ok := h.act.Data(rx.Untracked()); !ok || v != 30 {
				t.Fatalf("expected Action.Value=(30, true), got (%d, %v)", v, ok)
			}

			// Gen 2 (stale) finishes late with Error(1) -> must NOT overwrite Success(30)!
			h.stepActionComplete(0, 1)
			if v, ok := h.act.Data(rx.Untracked()); !ok || v != 30 || h.act.Err(rx.Untracked()) != nil {
				t.Fatalf("stale action gen 2 corrupted state: val=(%d,%v) err=%v", v, ok, h.act.Err(rx.Untracked()))
			}

			// Start gen 4 (in=40), then Reset(); late completion of gen 4 must be rejected.
			h.stepActionRun(40)
			ctx4 := h.actFlights[0].handle.ctx
			h.stepActionReset()
			if ctx4.Err() == nil {
				t.Fatalf("expected Action.Reset() to cancel in-flight context")
			}
			h.stepActionComplete(0, 0)

			// Start gen 6 (in=60), then Dispose owner; late completion & post-dispose Submit must not mutate state.
			h.stepActionRun(60)
			ctx6 := h.actFlights[0].handle.ctx
			h.stepDisposeActionOwner()
			if ctx6.Err() == nil {
				t.Fatalf("expected Owner.Dispose() to cancel in-flight Action context")
			}
			h.stepActionComplete(0, 0)
			h.stepActionRun(70)
		})
	})

	t.Run("NewResource_NonSource_RefetchCancelDispose", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			spawned := make(chan *flightHandle, 16)
			seq := 0
			res := rx.NewResource(ctx, func(fctx context.Context) (int, error) {
				seq++
				fh := &flightHandle{arg: seq, ctx: fctx, gate: make(chan asyncOutcome, 1)}
				spawned <- fh
				out := <-fh.gate
				if out.errCode != 0 {
					return 0, asyncErr{code: out.errCode}
				}
				return out.val, nil
			})
			synctest.Wait()
			f1 := <-spawned

			// Refetch starts f2; f1 completes late -> rejected.
			res.Refetch()
			synctest.Wait()
			f2 := <-spawned
			f1.gate <- asyncOutcome{val: 100}
			synctest.Wait()
			if !res.IsLoading(rx.Untracked()) {
				t.Fatalf("stale NewResource gen 1 cleared Loading")
			}

			f2.gate <- asyncOutcome{val: 200}
			synctest.Wait()
			if v, ok := res.Data(rx.Untracked()); !ok || v != 200 {
				t.Fatalf("expected Ready(200), got (%d, %v)", v, ok)
			}

			// Refetch starts f3; Dispose freezes state; f3 finishes late -> rejected.
			res.Refetch()
			synctest.Wait()
			f3 := <-spawned
			snap := captureRealRes(res)
			root.Dispose()
			synctest.Wait()
			f3.gate <- asyncOutcome{val: 300}
			synctest.Wait()
			if got := captureRealRes(res); got != snap {
				t.Fatalf("NewResource mutated after Dispose: before=%+v after=%+v", snap, got)
			}
		})
	})
}

// ============================================================================
// 3. Randomized Interleaved Differential Property Tests (2,000+ Traces)
// ============================================================================

func TestRxAsyncRandomizedDifferentialTraces(t *testing.T) {
	const (
		numTraces     = 2000
		stepsPerTrace = 14
	)

	rng := rand.New(rand.NewSource(20261218))
	totalSteps := 0
	staleResRejected := 0
	staleActRejected := 0
	postDisposeResCompletions := 0
	postDisposeActCompletions := 0

	// Run traces in batches inside synctest bubbles so every trace gets
	// deterministic synchronization AND automatic goroutine leak detection.
	const batchSize = 100
	for batchStart := 0; batchStart < numTraces; batchStart += batchSize {
		batchEnd := batchStart + batchSize
		if batchEnd > numTraces {
			batchEnd = numTraces
		}
		synctest.Test(t, func(t *testing.T) {
			for trace := batchStart; trace < batchEnd; trace++ {
				initKey := 1 + rng.Intn(3)
				keepPrev := rng.Intn(2) == 1
				h := newAsyncDiffHarness(t, initKey, keepPrev)
				defer h.close()

				for step := 0; step < stepsPerTrace; step++ {
					totalSteps++
					roll := rng.Intn(100)
					switch {
					case roll < 16:
						// Resource source key change (includes same-key no-op and new-key fetch)
						h.stepResourceSourceChange(1 + rng.Intn(4))

					case roll < 26:
						// Resource Refetch
						h.stepResourceRefetch()

					case roll < 44 && len(h.resFlights) > 0:
						// Complete arbitrary in-flight Resource request (out-of-order!)
						idx := rng.Intn(len(h.resFlights))
						isStale := h.resFlights[idx].gen != h.model.resGen
						isDisposed := !h.model.resOwnerAlive
						errCode := 0
						if rng.Intn(3) == 0 {
							errCode = 1 + rng.Intn(2)
						}
						h.stepResourceComplete(idx, errCode)
						if isDisposed {
							postDisposeResCompletions++
						} else if isStale {
							staleResRejected++
						}

					case roll < 50:
						// Resource Cancel
						h.stepResourceCancel()

					case roll < 54 && h.model.resOwnerAlive && step >= 4:
						// Dispose Resource Owner (leaving any in-flight fetches to complete later)
						h.stepDisposeResourceOwner()

					case roll < 70:
						// Action Run / Submit (overlapping runs!)
						h.stepActionRun(1 + rng.Intn(4))

					case roll < 88 && len(h.actFlights) > 0:
						// Complete arbitrary in-flight Action submission (out-of-order!)
						idx := rng.Intn(len(h.actFlights))
						isStale := h.actFlights[idx].gen != h.model.actGen
						isDisposed := !h.model.actOwnerAlive
						errCode := 0
						if rng.Intn(3) == 0 {
							errCode = 1 + rng.Intn(2)
						}
						h.stepActionComplete(idx, errCode)
						if isDisposed {
							postDisposeActCompletions++
						} else if isStale {
							staleActRejected++
						}

					case roll < 95 && h.model.actOwnerAlive:
						// Action Reset
						h.stepActionReset()

					case h.model.actOwnerAlive && step >= 4:
						// Dispose Action Owner
						h.stepDisposeActionOwner()

					default:
						// Drain any pending flight if available, else trigger a new run/refetch
						if len(h.resFlights) > 0 {
							h.stepResourceComplete(rng.Intn(len(h.resFlights)), 0)
						} else if len(h.actFlights) > 0 {
							h.stepActionComplete(rng.Intn(len(h.actFlights)), 0)
						} else {
							h.stepActionRun(1 + rng.Intn(4))
						}
					}
				}

				h.close()
			}
		})
	}

	if staleResRejected == 0 || staleActRejected == 0 || postDisposeResCompletions == 0 || postDisposeActCompletions == 0 {
		t.Fatalf("insufficient adversarial coverage: staleRes=%d staleAct=%d postDisposeRes=%d postDisposeAct=%d",
			staleResRejected, staleActRejected, postDisposeResCompletions, postDisposeActCompletions)
	}
	t.Logf("Verified %d interleaved traces (%d steps): staleResRejected=%d staleActRejected=%d postDisposeRes=%d postDisposeAct=%d — 0 invariant violations",
		numTraces, totalSteps, staleResRejected, staleActRejected, postDisposeResCompletions, postDisposeActCompletions)
}

// ============================================================================
// 4. Differential Property Tests for ActionDrop and ActionQueue Modes
// ============================================================================

func TestRxAsyncActionDropAndQueueDifferential(t *testing.T) {
	t.Run("ActionDrop_RandomizedTraces", func(t *testing.T) {
		rng := rand.New(rand.NewSource(4201))
		synctest.Test(t, func(t *testing.T) {
			for trace := 0; trace < 300; trace++ {
				ctx, root := rx.NewRootContext(context.Background())
				spawned := make(chan *flightHandle, 16)
				act := rx.NewAction(ctx, func(actx context.Context, in int) (int, error) {
					fh := &flightHandle{arg: in, ctx: actx, gate: make(chan asyncOutcome, 1)}
					spawned <- fh
					out := <-fh.gate
					if out.errCode != 0 {
						return 0, asyncErr{code: out.errCode}
					}
					return out.val, nil
				}, rx.WithConcurrency(rx.ActionDrop))

				// Pure reference model for ActionDrop
				ownerAlive := true
				running := false
				pending := false
				hasVal := false
				val := 0
				errCode := 0
				var activeFlight *flightHandle
				var orphaned []*flightHandle
				var frozen *realActSnapshot

				verify := func(step string) {
					t.Helper()
					got := captureRealAct(act)
					if got.pending != pending || got.hasVal != hasVal || got.val != val || got.errCode != errCode {
						t.Fatalf("trace %d %s: ActionDrop mismatch got=%+v want={pending:%v val:%d hasVal:%v err:%d}",
							trace, step, got, pending, val, hasVal, errCode)
					}
					if frozen != nil && got != *frozen {
						t.Fatalf("trace %d %s: ActionDrop mutated after dispose: before=%+v after=%+v", trace, step, *frozen, got)
					}
				}

				for step := 0; step < 10; step++ {
					switch rng.Intn(5) {
					case 0, 1: // Submit
						in := 1 + rng.Intn(5)
						act.Submit(in)
						synctest.Wait()
						if ownerAlive && !running {
							running = true
							pending = true
							errCode = 0
							select {
							case activeFlight = <-spawned:
								if activeFlight.arg != in {
									t.Fatalf("ActionDrop arg=%d want %d", activeFlight.arg, in)
								}
							default:
								t.Fatalf("ActionDrop did not start when idle")
							}
						} else {
							select {
							case fh := <-spawned:
								t.Fatalf("ActionDrop unexpectedly spawned (arg=%d) while running=%v alive=%v", fh.arg, running, ownerAlive)
							default:
							}
						}
						verify("Submit")

					case 2: // Complete active or orphaned
						if len(orphaned) > 0 && (activeFlight == nil || rng.Intn(2) == 0) {
							fh := orphaned[0]
							orphaned = orphaned[1:]
							fh.gate <- asyncOutcome{val: fh.arg, errCode: rng.Intn(2)}
							synctest.Wait()
							verify("CompleteOrphaned")
						} else if activeFlight != nil {
							fh := activeFlight
							activeFlight = nil
							ec := rng.Intn(2)
							fh.gate <- asyncOutcome{val: fh.arg, errCode: ec}
							synctest.Wait()
							if ownerAlive {
								running = false
								pending = false
								if ec != 0 {
									errCode = ec
								} else {
									val = fh.arg
									hasVal = true
									errCode = 0
								}
							}
							verify("CompleteActive")
						}

					case 3: // Reset (while alive)
						if ownerAlive {
							if activeFlight != nil {
								orphaned = append(orphaned, activeFlight)
								activeFlight = nil
							}
							running = false
							pending = false
							hasVal = false
							val = 0
							errCode = 0
							act.Reset()
							synctest.Wait()
							verify("Reset")
						}

					case 4: // Dispose
						if ownerAlive && step >= 3 {
							snap := captureRealAct(act)
							frozen = &snap
							ownerAlive = false
							if activeFlight != nil {
								orphaned = append(orphaned, activeFlight)
								activeFlight = nil
							}
							running = false
							root.Dispose()
							synctest.Wait()
							verify("Dispose")
						}
					}
				}

				if ownerAlive {
					root.Dispose()
				}
				if activeFlight != nil {
					activeFlight.gate <- asyncOutcome{val: activeFlight.arg}
				}
				for _, fh := range orphaned {
					fh.gate <- asyncOutcome{val: fh.arg}
				}
				synctest.Wait()
			}
		})
	})

	t.Run("ActionQueue_FIFOAndResetDisposeTraces", func(t *testing.T) {
		rng := rand.New(rand.NewSource(4202))
		synctest.Test(t, func(t *testing.T) {
			for trace := 0; trace < 300; trace++ {
				ctx, root := rx.NewRootContext(context.Background())
				spawned := make(chan *flightHandle, 32)
				act := rx.NewAction(ctx, func(actx context.Context, in int) (int, error) {
					fh := &flightHandle{arg: in, ctx: actx, gate: make(chan asyncOutcome, 1)}
					spawned <- fh
					out := <-fh.gate
					if out.errCode != 0 {
						return 0, asyncErr{code: out.errCode}
					}
					return out.val, nil
				}, rx.WithConcurrency(rx.ActionQueue))

				// Pure FIFO queue reference model
				ownerAlive := true
				var queued []int
				var activeFlight *flightHandle
				var orphaned []*flightHandle
				pending := false
				hasVal := false
				val := 0
				errCode := 0
				var frozen *realActSnapshot

				verify := func(step string) {
					t.Helper()
					got := captureRealAct(act)
					if got.pending != pending || got.hasVal != hasVal || got.val != val || got.errCode != errCode {
						t.Fatalf("trace %d %s: ActionQueue mismatch got=%+v want={pending:%v val:%d hasVal:%v err:%d}",
							trace, step, got, pending, val, hasVal, errCode)
					}
					if frozen != nil && got != *frozen {
						t.Fatalf("trace %d %s: ActionQueue mutated after dispose: before=%+v after=%+v", trace, step, *frozen, got)
					}
				}

				for step := 0; step < 12; step++ {
					switch rng.Intn(5) {
					case 0, 1: // Submit
						in := 1 + rng.Intn(5)
						act.Submit(in)
						synctest.Wait()
						if ownerAlive {
							if activeFlight == nil {
								pending = true
								errCode = 0
								select {
								case activeFlight = <-spawned:
									if activeFlight.arg != in {
										t.Fatalf("ActionQueue first arg=%d want %d", activeFlight.arg, in)
									}
								default:
									t.Fatalf("ActionQueue did not start first item")
								}
							} else {
								queued = append(queued, in)
							}
						}
						verify("Submit")

					case 2: // Complete active or orphaned
						if len(orphaned) > 0 && (activeFlight == nil || rng.Intn(2) == 0) {
							fh := orphaned[0]
							orphaned = orphaned[1:]
							fh.gate <- asyncOutcome{val: fh.arg, errCode: rng.Intn(2)}
							synctest.Wait()
							verify("CompleteOrphaned")
						} else if activeFlight != nil {
							fh := activeFlight
							activeFlight = nil
							ec := rng.Intn(2)
							fh.gate <- asyncOutcome{val: fh.arg, errCode: ec}
							synctest.Wait()
							if ownerAlive {
								if ec != 0 {
									errCode = ec
								} else {
									val = fh.arg
									hasVal = true
									errCode = 0
								}
								if len(queued) > 0 {
									wantNext := queued[0]
									queued = queued[1:]
									select {
									case activeFlight = <-spawned:
										if activeFlight.arg != wantNext {
											t.Fatalf("ActionQueue FIFO violation: got %d, want %d", activeFlight.arg, wantNext)
										}
									default:
										t.Fatalf("ActionQueue did not dequeue next item %d", wantNext)
									}
								} else {
									pending = false
								}
							}
							verify("CompleteActive")
						}

					case 3: // Reset
						if ownerAlive {
							if activeFlight != nil {
								orphaned = append(orphaned, activeFlight)
								activeFlight = nil
							}
							queued = nil
							pending = false
							hasVal = false
							val = 0
							errCode = 0
							act.Reset()
							synctest.Wait()
							verify("Reset")
						}

					case 4: // Dispose
						if ownerAlive && step >= 3 {
							snap := captureRealAct(act)
							frozen = &snap
							ownerAlive = false
							if activeFlight != nil {
								orphaned = append(orphaned, activeFlight)
								activeFlight = nil
							}
							queued = nil
							root.Dispose()
							synctest.Wait()
							verify("Dispose")
						}
					}
				}

				if ownerAlive {
					root.Dispose()
				}
				if activeFlight != nil {
					activeFlight.gate <- asyncOutcome{val: activeFlight.arg}
				}
				for _, fh := range orphaned {
					fh.gate <- asyncOutcome{val: fh.arg}
				}
				synctest.Wait()
			}
		})
	})
}
