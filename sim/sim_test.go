//go:build !js || !wasm

package sim_test

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/replay"
	"github.com/monstercameron/GoWebFrameWerks/sim"
)

// ---------------------------------------------------------------------------
// Simulated Notepad + Multi-Tab Notes UI Model
// ---------------------------------------------------------------------------

// notepadTab models a single browser tab's isolated UI state.
type notepadTab struct {
	// Single-tab autosave notepad fields.
	editorText       string
	dirty            bool
	debounceDeadline int64
	previewOpen      bool

	// Multi-tab notes fields.
	localIDs []string
	notes    map[string]string
}

// notesAppModel simulates a 1- or 2-tab GoWebFrameWerks Notes/Notepad UI with
// configurable bugs so the simulation engine can both catch bugs and verify
// the fixed implementation under identical fault profiles.
type notesAppModel struct {
	tabCount      int
	flushOnReload bool // fix 1: flush debounced draft before reload / sync draft
	useKeyScan    bool // fix 2: derive note list by scanning shared store keys + BroadcastChannel
	profile       sim.FaultProfile
	multiTabMode  bool

	// Simulated browser runtime state.
	nowMs          int64
	storage        map[string]string
	tabs           []notepadTab
	pendingSync    bool
	lastStepSynced bool
	offline        bool
	nextNoteSeq    int

	// Ghost state (reference oracle).
	expectedText map[int]string    // per-tab expected notepad text (single-tab mode)
	expectedNote map[string]string // all notes ever created across all tabs (multi-tab mode)
}

func newSingleTabBuggyNotepad() *notesAppModel {
	return &notesAppModel{
		tabCount:      1,
		flushOnReload: false,
		useKeyScan:    true,
		multiTabMode:  false,
		profile: sim.FaultProfile{
			ReloadProb: 0.025,
			MaxTickMs:  450,
		},
	}
}

func newMultiTabBuggyNotes() *notesAppModel {
	return &notesAppModel{
		tabCount:      2,
		flushOnReload: true,
		useKeyScan:    false,
		multiTabMode:  true,
		profile: sim.FaultProfile{
			ReloadProb: 0.03,
			MaxTickMs:  400,
		},
	}
}

func newFixedMultiTabNotes() *notesAppModel {
	return &notesAppModel{
		tabCount:      2,
		flushOnReload: true,
		useKeyScan:    true,
		multiTabMode:  true,
		profile: sim.FaultProfile{
			StorageBlockProb: 0.02,
			WriteFailProb:    0.02,
			NetworkDropProb:  0.04,
			ReloadProb:       0.06,
			MaxTickMs:        600,
		},
	}
}

func (m *notesAppModel) Reset(_ uint64) {
	m.nowMs = 0
	m.storage = make(map[string]string)
	m.tabs = make([]notepadTab, m.tabCount)
	for i := range m.tabs {
		m.tabs[i] = notepadTab{
			notes: make(map[string]string),
		}
	}
	m.pendingSync = false
	m.lastStepSynced = false
	m.offline = false
	m.nextNoteSeq = 0
	m.expectedText = make(map[int]string, m.tabCount)
	m.expectedNote = make(map[string]string)
}

func (m *notesAppModel) GenerateStep(rng *rand.Rand, idx int) sim.Step {
	tab := 0
	if m.tabCount > 1 {
		tab = rng.IntN(m.tabCount)
	}

	// Reload fault governed by FaultProfile.
	if m.profile.ShouldReload(rng) {
		return sim.Step{
			Index: idx,
			Tab:   tab,
			Kind:  sim.StepReload,
			Name:  "reload",
			Arg:   "/notepad",
		}
	}

	// Network drop fault governed by FaultProfile.
	if m.profile.ShouldDropNetwork(rng) {
		name := "offline"
		if m.offline {
			name = "online"
		}
		return sim.Step{
			Index: idx,
			Tab:   tab,
			Kind:  sim.StepFault,
			Name:  name,
		}
	}

	if !m.multiTabMode {
		// Single-tab Notepad workload: typing, UI clicks, manual saves, and clock ticks.
		switch rng.IntN(10) {
		case 0, 1, 2, 3:
			return sim.Step{
				Index: idx,
				Tab:   0,
				Kind:  sim.StepAction,
				Name:  "type",
				Arg:   fmt.Sprintf("draft-%d-%03d", idx, rng.IntN(1000)),
			}
		case 4, 5, 6:
			return sim.Step{
				Index:     idx,
				Tab:       0,
				Kind:      sim.StepTick,
				Name:      "tick",
				AdvanceMs: m.profile.TickMs(rng),
			}
		case 7, 8:
			return sim.Step{
				Index: idx,
				Tab:   0,
				Kind:  sim.StepAction,
				Name:  "toggle_preview",
			}
		default:
			return sim.Step{
				Index: idx,
				Tab:   0,
				Kind:  sim.StepAction,
				Name:  "manual_save",
			}
		}
	}

	// Multi-tab Notes + Notepad workload.
	switch rng.IntN(12) {
	case 0, 1, 2:
		return sim.Step{
			Index: idx,
			Tab:   tab,
			Kind:  sim.StepAction,
			Name:  "create_note",
			Arg:   fmt.Sprintf("n%d-t%d:%04d", idx, tab, rng.IntN(10000)),
		}
	case 3, 4:
		return sim.Step{
			Index: idx,
			Tab:   tab,
			Kind:  sim.StepAction,
			Name:  "type",
			Arg:   fmt.Sprintf("scratch-%d-%03d", idx, rng.IntN(1000)),
		}
	case 5, 6:
		return sim.Step{
			Index:     idx,
			Tab:       tab,
			Kind:      sim.StepTick,
			Name:      "tick",
			AdvanceMs: m.profile.TickMs(rng),
		}
	case 7, 8:
		return sim.Step{
			Index: idx,
			Tab:   tab,
			Kind:  sim.StepSync,
			Name:  "broadcast_sync",
		}
	case 9, 10:
		return sim.Step{
			Index: idx,
			Tab:   tab,
			Kind:  sim.StepAction,
			Name:  "toggle_preview",
		}
	default:
		return sim.Step{
			Index: idx,
			Tab:   tab,
			Kind:  sim.StepAction,
			Name:  "manual_save",
		}
	}
}

func (m *notesAppModel) draftKey(tab int) string {
	return "draft:" + strconv.Itoa(tab)
}

func (m *notesAppModel) flushTabDraft(tab int) {
	t := &m.tabs[tab]
	if !t.dirty {
		return
	}
	m.storage[m.draftKey(tab)] = t.editorText
	t.dirty = false
	t.debounceDeadline = 0
}

func (m *notesAppModel) scanSharedNotes() ([]string, map[string]string) {
	const prefix = "note:"
	ids := make([]string, 0)
	notes := make(map[string]string)
	for k, v := range m.storage {
		if strings.HasPrefix(k, prefix) {
			id := strings.TrimPrefix(k, prefix)
			ids = append(ids, id)
			notes[id] = v
		}
	}
	slices.Sort(ids)
	return ids, notes
}

func (m *notesAppModel) readIndexedNotes() ([]string, map[string]string) {
	raw := m.storage["index"]
	if raw == "" {
		return nil, make(map[string]string)
	}
	parts := strings.Split(raw, ",")
	ids := make([]string, 0, len(parts))
	notes := make(map[string]string, len(parts))
	for _, id := range parts {
		if id == "" {
			continue
		}
		ids = append(ids, id)
		notes[id] = m.storage["note:"+id]
	}
	return ids, notes
}

func (m *notesAppModel) refreshTabFromStore(tab int) {
	t := &m.tabs[tab]
	if m.useKeyScan {
		ids, notes := m.scanSharedNotes()
		t.localIDs = ids
		t.notes = notes
	} else {
		ids, notes := m.readIndexedNotes()
		t.localIDs = ids
		t.notes = notes
	}
}

func (m *notesAppModel) Apply(step sim.Step) error {
	tab := step.Tab
	if tab < 0 || tab >= len(m.tabs) {
		tab = 0
	}
	m.lastStepSynced = false

	switch step.Kind {
	case sim.StepAction:
		t := &m.tabs[tab]
		switch step.Name {
		case "type":
			t.editorText = step.Arg
			t.dirty = true
			t.debounceDeadline = m.nowMs + 500 // 500ms autosave debounce
			m.expectedText[tab] = step.Arg
			if m.flushOnReload {
				// Synchronous draft backup guarantees zero loss even on abrupt reload.
				m.storage[m.draftKey(tab)] = t.editorText
			}

		case "manual_save":
			m.flushTabDraft(tab)

		case "toggle_preview":
			t.previewOpen = !t.previewOpen

		case "create_note":
			id, body, hasSep := strings.Cut(step.Arg, ":")
			if !hasSep || id == "" {
				m.nextNoteSeq++
				id = fmt.Sprintf("note-%d-%d", tab, m.nextNoteSeq)
				body = step.Arg
			}
			m.storage["note:"+id] = body
			m.expectedNote[id] = body
			if m.useKeyScan {
				// Fixed design: store under note:<id> and scan keys on sync/broadcast.
				m.refreshTabFromStore(tab)
				m.pendingSync = true
			} else {
				// Buggy design: each tab keeps its own stale localIDs slice and
				// overwrites the shared "index" key, clobbering other tabs' entries.
				if !slices.Contains(t.localIDs, id) {
					t.localIDs = append(t.localIDs, id)
				}
				t.notes[id] = body
				m.storage["index"] = strings.Join(t.localIDs, ",")
				m.pendingSync = true
			}
		}

	case sim.StepTick:
		if step.AdvanceMs > 0 {
			m.nowMs += step.AdvanceMs
		}
		for i := range m.tabs {
			if m.tabs[i].dirty && m.nowMs >= m.tabs[i].debounceDeadline {
				m.flushTabDraft(i)
			}
		}

	case sim.StepReload:
		if m.flushOnReload {
			m.flushTabDraft(tab)
		}
		// Reload discards in-memory UI state and hydrates from persisted storage.
		reloaded := notepadTab{
			editorText: m.storage[m.draftKey(tab)],
			notes:      make(map[string]string),
		}
		m.tabs[tab] = reloaded
		m.refreshTabFromStore(tab)

	case sim.StepSync:
		// BroadcastChannel sync: every tab re-hydrates shared note state.
		for i := range m.tabs {
			m.refreshTabFromStore(i)
		}
		m.pendingSync = false
		m.lastStepSynced = true

	case sim.StepFault:
		switch step.Name {
		case "offline":
			m.offline = true
		case "online":
			m.offline = false
		}
	}

	return nil
}

func (m *notesAppModel) CheckInvariants() []sim.InvariantViolation {
	var violations []sim.InvariantViolation

	// Invariant 1: no_typed_text_lost — every tab's visible editor text must
	// match what the user typed, even across debounced autosaves and reloads.
	for i := range m.tabs {
		want := m.expectedText[i]
		got := m.tabs[i].editorText
		if got != want {
			violations = append(violations, sim.InvariantViolation{
				Name:   "no_typed_text_lost",
				Detail: fmt.Sprintf("tab %d lost typed text: want %q, got %q", i, want, got),
			})
		}
	}

	// Invariant 2: tabs_converge_after_sync — after a BroadcastChannel sync,
	// all tabs must agree on the exact note set and retain every created note.
	if m.multiTabMode && m.lastStepSynced {
		expectedIDs := make([]string, 0, len(m.expectedNote))
		for id := range m.expectedNote {
			expectedIDs = append(expectedIDs, id)
		}
		slices.Sort(expectedIDs)

		for i, tab := range m.tabs {
			for _, id := range expectedIDs {
				gotBody, ok := tab.notes[id]
				if !ok {
					violations = append(violations, sim.InvariantViolation{
						Name:   "tabs_converge_after_sync",
						Detail: fmt.Sprintf("tab %d missing note %q after sync", i, id),
					})
					break
				}
				if gotBody != m.expectedNote[id] {
					violations = append(violations, sim.InvariantViolation{
						Name:   "tabs_converge_after_sync",
						Detail: fmt.Sprintf("tab %d note %q mismatch: want %q, got %q", i, id, m.expectedNote[id], gotBody),
					})
					break
				}
			}
		}

		// Also verify pairwise tab equality after sync.
		if len(m.tabs) > 1 && len(violations) == 0 {
			baseIDs := slices.Clone(m.tabs[0].localIDs)
			slices.Sort(baseIDs)
			for i := 1; i < len(m.tabs); i++ {
				otherIDs := slices.Clone(m.tabs[i].localIDs)
				slices.Sort(otherIDs)
				if !slices.Equal(baseIDs, otherIDs) {
					violations = append(violations, sim.InvariantViolation{
						Name:   "tabs_converge_after_sync",
						Detail: fmt.Sprintf("tab 0 (%v) and tab %d (%v) diverged after sync", baseIDs, i, otherIDs),
					})
					break
				}
			}
		}
	}

	return violations
}

func (m *notesAppModel) stateFingerprint() string {
	var b strings.Builder
	fmt.Fprintf(&b, "now=%d;offline=%t;", m.nowMs, m.offline)
	keys := make([]string, 0, len(m.storage))
	for k := range m.storage {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%s;", k, m.storage[k])
	}
	for i, tab := range m.tabs {
		fmt.Fprintf(&b, "t%d=%q|%v;", i, tab.editorText, tab.localIDs)
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestSimFindsAndShrinksReloadAutosaveLoss(t *testing.T) {
	model := newSingleTabBuggyNotepad()

	report := sim.Run(model, sim.Config{
		Seeds:           40,
		BaseSeed:        1,
		StepsPerSeed:    150,
		MaxShrinkRounds: 64,
	})

	if report.Passed() {
		t.Fatal("expected simulator to catch reload autosave loss, got 0 failures")
	}

	// Pick a failing run that naturally ran 40+ steps before hitting reload
	// inside the 500ms debounce window, proving ddmin shrinks a long trace.
	var longFailure *sim.Failure
	for i := range report.Failures {
		f := &report.Failures[i]
		if f.Violation.Name == "no_typed_text_lost" && len(f.OriginalSteps) >= 40 {
			longFailure = f
			break
		}
	}
	if longFailure == nil {
		t.Fatalf("expected at least one no_typed_text_lost failure with >= 40 original steps; got %d failures (max original len=%d)",
			len(report.Failures), maxOriginalLen(report.Failures))
	}

	t.Log("\n" + sim.FormatFailure(*longFailure))

	if len(longFailure.MinimalSteps) > 4 {
		t.Fatalf("expected minimal trace <= 4 steps, got %d steps:\n%s",
			len(longFailure.MinimalSteps), sim.FormatFailure(*longFailure))
	}
	if longFailure.ShrinkRounds == 0 {
		t.Fatalf("expected ShrinkRounds > 0 for 40+ step trace")
	}

	// Confirm the minimal trace is strictly type -> reload (2 steps).
	hasType := false
	hasReload := false
	for _, st := range longFailure.MinimalSteps {
		if st.Kind == sim.StepAction && st.Name == "type" {
			hasType = true
		}
		if st.Kind == sim.StepReload {
			hasReload = true
		}
	}
	if !hasType || !hasReload {
		t.Fatalf("expected minimal trace to contain type and reload steps, got %+v", longFailure.MinimalSteps)
	}

	// Replaying the shrunk steps must deterministically reproduce the exact same violation.
	replayed, hitIdx, ok := sim.ReplaySteps(model, longFailure.Seed, longFailure.MinimalSteps)
	if !ok {
		t.Fatalf("replaying MinimalSteps did not reproduce violation")
	}
	if replayed.Name != "no_typed_text_lost" {
		t.Fatalf("replayed violation = %q, want %q", replayed.Name, "no_typed_text_lost")
	}
	if hitIdx != len(longFailure.MinimalSteps)-1 {
		t.Fatalf("expected violation on final minimal step %d, got %d", len(longFailure.MinimalSteps)-1, hitIdx)
	}

	// FormatFailure should contain seed, invariant, and shrunk step summary.
	formatted := sim.FormatFailure(*longFailure)
	for _, needle := range []string{
		fmt.Sprintf("seed=%d", longFailure.Seed),
		"no_typed_text_lost",
		fmt.Sprintf("%d steps -> %d steps", len(longFailure.OriginalSteps), len(longFailure.MinimalSteps)),
	} {
		if !strings.Contains(formatted, needle) {
			t.Errorf("FormatFailure missing %q:\n%s", needle, formatted)
		}
	}

	// Export minimal reproduction to .fwreplay.json and verify clean DecodeJSON round-trip.
	raw := sim.ExportReplay(*longFailure, "/notepad")
	if len(raw) == 0 {
		t.Fatal("ExportReplay returned empty payload")
	}
	sess, err := replay.DecodeJSON(raw)
	if err != nil {
		t.Fatalf("replay.DecodeJSON failed on ExportReplay output: %v\nraw=%s", err, string(raw))
	}
	if sess.FormatVersion != replay.Version {
		t.Errorf("sess.FormatVersion = %d, want %d", sess.FormatVersion, replay.Version)
	}
	if sess.InitialURL != "/notepad" {
		t.Errorf("sess.InitialURL = %q, want %q", sess.InitialURL, "/notepad")
	}
	if sess.Seed != int64(longFailure.Seed) {
		t.Errorf("sess.Seed = %d, want %d", sess.Seed, longFailure.Seed)
	}
	if len(sess.Steps) != len(longFailure.MinimalSteps) {
		t.Errorf("len(sess.Steps) = %d, want %d", len(sess.Steps), len(longFailure.MinimalSteps))
	}
	if !strings.Contains(sess.ExpectedError, "no_typed_text_lost") {
		t.Errorf("sess.ExpectedError = %q, want substring %q", sess.ExpectedError, "no_typed_text_lost")
	}

	// Verify Replay export determinism (exporting twice produces identical bytes).
	raw2 := sim.ExportReplay(*longFailure, "/notepad")
	if !bytes.Equal(raw, raw2) {
		t.Errorf("ExportReplay is not deterministic:\nfirst:  %s\nsecond: %s", raw, raw2)
	}
}

func TestSimFindsAndShrinksMultiTabOverwrite(t *testing.T) {
	model := newMultiTabBuggyNotes()

	report := sim.Run(model, sim.Config{
		Seeds:              30,
		BaseSeed:           100,
		StepsPerSeed:       80,
		MaxShrinkRounds:    64,
		StopOnFirstFailure: true,
	})

	if len(report.Failures) != 1 {
		t.Fatalf("expected exactly 1 failure (StopOnFirstFailure=true), got %d", len(report.Failures))
	}

	f := report.Failures[0]
	t.Log("\n" + sim.FormatFailure(f))

	if f.Violation.Name != "tabs_converge_after_sync" {
		t.Fatalf("violation = %q, want %q", f.Violation.Name, "tabs_converge_after_sync")
	}
	if len(f.MinimalSteps) > 4 {
		t.Fatalf("expected minimal multi-tab overwrite trace <= 4 steps, got %d:\n%s",
			len(f.MinimalSteps), sim.FormatFailure(f))
	}
	if len(f.MinimalSteps) >= len(f.OriginalSteps) && len(f.OriginalSteps) > 3 {
		t.Fatalf("expected shrinking to reduce step count (%d -> %d)", len(f.OriginalSteps), len(f.MinimalSteps))
	}

	// Minimal trace must involve both tabs creating notes and a sync step.
	tabsSeen := make(map[int]bool)
	hasSync := false
	for _, st := range f.MinimalSteps {
		if st.Kind == sim.StepAction && st.Name == "create_note" {
			tabsSeen[st.Tab] = true
		}
		if st.Kind == sim.StepSync {
			hasSync = true
		}
	}
	if len(tabsSeen) < 2 || !hasSync {
		t.Fatalf("expected minimal trace to involve 2 tabs creating notes + sync, got %+v", f.MinimalSteps)
	}

	// Replaying MinimalSteps must reproduce the exact same convergence failure.
	replayed, _, ok := sim.ReplaySteps(model, f.Seed, f.MinimalSteps)
	if !ok || replayed.Name != "tabs_converge_after_sync" {
		t.Fatalf("ReplaySteps failed to reproduce tabs_converge_after_sync: ok=%t violation=%+v", ok, replayed)
	}

	// Exported replay JSON must decode cleanly too.
	raw := sim.ExportReplay(f, "/notes")
	sess, err := replay.DecodeJSON(raw)
	if err != nil {
		t.Fatalf("replay.DecodeJSON failed: %v", err)
	}
	if len(sess.Steps) != len(f.MinimalSteps) {
		t.Fatalf("decoded step count = %d, want %d", len(sess.Steps), len(f.MinimalSteps))
	}
}

func TestSimFixedAppPasses10000StepsDeterministically(t *testing.T) {
	model := newFixedMultiTabNotes()
	cfg := sim.Config{
		Seeds:           200,
		BaseSeed:        1000,
		StepsPerSeed:    50,
		MaxShrinkRounds: 64,
	}

	report := sim.Run(model, cfg)
	if report.SeedsRun != 200 {
		t.Fatalf("SeedsRun = %d, want 200", report.SeedsRun)
	}
	if report.TotalSteps != 10000 {
		t.Fatalf("TotalSteps = %d, want 10000", report.TotalSteps)
	}
	if !report.Passed() {
		t.Fatalf("expected 0 failures across 10,000 steps, got %d; first:\n%s",
			len(report.Failures), sim.FormatFailure(report.Failures[0]))
	}

	// Prove determinism on passing seeds: identical seed => identical step trace
	// and identical final state fingerprint.
	h := sim.NewHarness(model, sim.Config{StepsPerSeed: 50})
	for _, seed := range []uint64{1000, 1042, 1199} {
		traceA, violA := h.TraceSeed(seed)
		fpA := model.stateFingerprint()

		traceB, violB := h.TraceSeed(seed)
		fpB := model.stateFingerprint()

		if violA != nil || violB != nil {
			t.Fatalf("seed %d unexpectedly failed: %v / %v", seed, violA, violB)
		}
		if !slices.Equal(traceA, traceB) {
			t.Fatalf("seed %d produced non-deterministic step traces", seed)
		}
		if fpA != fpB {
			t.Fatalf("seed %d produced non-deterministic state:\nA=%s\nB=%s", seed, fpA, fpB)
		}
	}

	// Also prove determinism on a failing seed: same seed => identical original
	// trace, identical minimal trace, identical shrink rounds, identical JSON.
	buggy := newSingleTabBuggyNotepad()
	buggyCfg := sim.Config{
		Seeds:              10,
		BaseSeed:           7,
		StepsPerSeed:       150,
		MaxShrinkRounds:    64,
		StopOnFirstFailure: true,
	}
	runA := sim.Run(buggy, buggyCfg)
	runB := sim.Run(buggy, buggyCfg)
	if len(runA.Failures) != 1 || len(runB.Failures) != 1 {
		t.Fatalf("expected 1 failure in each buggy run, got %d and %d", len(runA.Failures), len(runB.Failures))
	}
	fa, fb := runA.Failures[0], runB.Failures[0]
	if fa.Seed != fb.Seed ||
		fa.Violation != fb.Violation ||
		fa.ShrinkRounds != fb.ShrinkRounds ||
		!slices.Equal(fa.OriginalSteps, fb.OriginalSteps) ||
		!slices.Equal(fa.MinimalSteps, fb.MinimalSteps) {
		t.Fatalf("buggy simulation was not deterministic across repeated runs:\nA=%+v\nB=%+v", fa, fb)
	}
	if !bytes.Equal(sim.ExportReplay(fa, "/notepad"), sim.ExportReplay(fb, "/notepad")) {
		t.Fatal("ExportReplay differed across identical deterministic runs")
	}
}

func maxOriginalLen(failures []sim.Failure) int {
	best := 0
	for _, f := range failures {
		if len(f.OriginalSteps) > best {
			best = len(f.OriginalSteps)
		}
	}
	return best
}

// ---------------------------------------------------------------------------
// Regression tests: exact Detail matching during Shrink & panic recovery
// ---------------------------------------------------------------------------

type multiErrorModel struct {
	mode        string // "apply_error" or "invariant"
	initialized bool
	armed       bool
	viol        *sim.InvariantViolation
}

func (m *multiErrorModel) Reset(_ uint64) {
	m.initialized = false
	m.armed = false
	m.viol = nil
}

func (m *multiErrorModel) GenerateStep(_ *rand.Rand, idx int) sim.Step {
	names := []string{"init", "noise_a", "arm", "noise_b", "trigger"}
	if idx < len(names) {
		return sim.Step{Index: idx, Kind: sim.StepAction, Name: names[idx]}
	}
	return sim.Step{Index: idx, Kind: sim.StepAction, Name: "noise_extra"}
}

func (m *multiErrorModel) Apply(step sim.Step) error {
	switch step.Name {
	case "init":
		m.initialized = true
	case "arm":
		if !m.initialized {
			if m.mode == "apply_error" {
				return fmt.Errorf("precondition: not initialized")
			}
			m.viol = &sim.InvariantViolation{Name: "state_broken", Detail: "precondition: not initialized"}
			return nil
		}
		m.armed = true
	case "trigger":
		if !m.initialized {
			if m.mode == "apply_error" {
				return fmt.Errorf("precondition: not initialized")
			}
			m.viol = &sim.InvariantViolation{Name: "state_broken", Detail: "precondition: not initialized"}
			return nil
		}
		if m.armed {
			if m.mode == "apply_error" {
				return fmt.Errorf("real corruption bug")
			}
			m.viol = &sim.InvariantViolation{Name: "state_broken", Detail: "real corruption bug"}
		}
	}
	return nil
}

func (m *multiErrorModel) CheckInvariants() []sim.InvariantViolation {
	if m.viol != nil {
		return []sim.InvariantViolation{*m.viol}
	}
	return nil
}

func TestSimShrinkRequiresMatchingViolationNameAndDetail(t *testing.T) {
	for _, mode := range []string{"apply_error", "invariant"} {
		t.Run(mode, func(t *testing.T) {
			model := &multiErrorModel{mode: mode}
			report := sim.Run(model, sim.Config{
				Seeds:           1,
				BaseSeed:        42,
				StepsPerSeed:    10,
				MaxShrinkRounds: 32,
			})
			if len(report.Failures) != 1 {
				t.Fatalf("expected 1 failure, got %d", len(report.Failures))
			}
			f := report.Failures[0]
			wantName := "apply_error"
			if mode == "invariant" {
				wantName = "state_broken"
			}
			if f.Violation.Name != wantName || f.Violation.Detail != "real corruption bug" {
				t.Fatalf("shrunk violation swapped! got %+v, want {Name:%q Detail:%q}",
					f.Violation, wantName, "real corruption bug")
			}
			// Noise steps must be removed while keeping init -> arm -> trigger.
			if len(f.MinimalSteps) != 3 {
				t.Fatalf("expected 3 minimal steps (init, arm, trigger), got %d: %+v", len(f.MinimalSteps), f.MinimalSteps)
			}
			if f.MinimalSteps[0].Name != "init" || f.MinimalSteps[1].Name != "arm" || f.MinimalSteps[2].Name != "trigger" {
				t.Fatalf("unexpected minimal steps: %+v", f.MinimalSteps)
			}
			replayed, _, ok := sim.ReplaySteps(model, f.Seed, f.MinimalSteps)
			if !ok || replayed != f.Violation {
				t.Fatalf("ReplaySteps mismatch: ok=%v got=%+v want=%+v", ok, replayed, f.Violation)
			}
		})
	}
}

type panickingModel struct {
	panicInCheck bool
	seed         uint64
	armed        bool
	shouldPanic  bool
}

func (m *panickingModel) Reset(seed uint64) {
	m.seed = seed
	m.armed = false
	m.shouldPanic = false
}

func (m *panickingModel) GenerateStep(_ *rand.Rand, idx int) sim.Step {
	// Seed 1 triggers a panic; seed 2 completes cleanly so we prove Run keeps going.
	if m.seed == 2 {
		return sim.Step{Index: idx, Kind: sim.StepAction, Name: "noop"}
	}
	switch idx {
	case 0:
		return sim.Step{Index: idx, Kind: sim.StepAction, Name: "noise1"}
	case 1:
		return sim.Step{Index: idx, Kind: sim.StepAction, Name: "arm"}
	case 2:
		return sim.Step{Index: idx, Kind: sim.StepAction, Name: "noise2"}
	case 3:
		return sim.Step{Index: idx, Kind: sim.StepAction, Name: "boom"}
	default:
		return sim.Step{Index: idx, Kind: sim.StepAction, Name: "noop"}
	}
}

func (m *panickingModel) Apply(step sim.Step) error {
	switch step.Name {
	case "arm":
		m.armed = true
	case "boom":
		if m.armed {
			if m.panicInCheck {
				m.shouldPanic = true
			} else {
				panic("apply exploded")
			}
		}
	}
	return nil
}

func (m *panickingModel) CheckInvariants() []sim.InvariantViolation {
	if m.shouldPanic {
		panic("invariant exploded")
	}
	return nil
}

func TestSimRecoversPanicsDuringRunShrinkAndReplay(t *testing.T) {
	cases := []struct {
		name         string
		panicInCheck bool
		wantDetail   string
	}{
		{name: "Apply panic", panicInCheck: false, wantDetail: "Apply panicked: apply exploded"},
		{name: "CheckInvariants panic", panicInCheck: true, wantDetail: "CheckInvariants panicked: invariant exploded"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := &panickingModel{panicInCheck: tc.panicInCheck}
			report := sim.Run(model, sim.Config{
				Seeds:              2,
				BaseSeed:           1,
				StepsPerSeed:       6,
				MaxShrinkRounds:    32,
				StopOnFirstFailure: false,
			})
			if report.SeedsRun != 2 {
				t.Fatalf("SeedsRun = %d, want 2 (panic must not abort campaign)", report.SeedsRun)
			}
			if len(report.Failures) != 1 {
				t.Fatalf("expected 1 failure (seed 1), got %d", len(report.Failures))
			}
			f := report.Failures[0]
			if f.Seed != 1 {
				t.Fatalf("Seed = %d, want 1", f.Seed)
			}
			if f.Violation.Name != "panic" || f.Violation.Detail != tc.wantDetail {
				t.Fatalf("Violation = %+v, want {Name:panic Detail:%q}", f.Violation, tc.wantDetail)
			}
			if len(f.MinimalSteps) != 2 || f.MinimalSteps[0].Name != "arm" || f.MinimalSteps[1].Name != "boom" {
				t.Fatalf("expected shrunk panic trace [arm, boom], got %+v", f.MinimalSteps)
			}
			replayed, hitIdx, ok := sim.ReplaySteps(model, f.Seed, f.MinimalSteps)
			if !ok || hitIdx != 1 || replayed != f.Violation {
				t.Fatalf("ReplaySteps = (%+v, %d, %v), want (%+v, 1, true)", replayed, hitIdx, ok, f.Violation)
			}
		})
	}
}
