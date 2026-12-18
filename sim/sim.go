//go:build !js || !wasm

package sim

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/replay"
)

// StepKind classifies a single deterministic simulation event.
type StepKind string

const (
	// StepAction represents a user UI interaction (typing, clicking, creating items, etc.).
	StepAction StepKind = "action"
	// StepTick represents advancing the deterministic simulation clock by Step.AdvanceMs.
	StepTick StepKind = "tick"
	// StepReload represents reloading a browser tab from persisted storage.
	StepReload StepKind = "reload"
	// StepFault represents injecting an environment fault (storage failure, offline drop, etc.).
	StepFault StepKind = "fault"
	// StepSync represents flushing cross-tab synchronization (e.g. BroadcastChannel).
	StepSync StepKind = "sync"
)

// Step is a single deterministic event applied to a simulated UI Model.
type Step struct {
	Index     int
	Tab       int
	Kind      StepKind
	Name      string
	Arg       string
	AdvanceMs int64
}

// FaultProfile parameterizes fault-injection probabilities and clock tick
// bounds used by simulation models.
type FaultProfile struct {
	StorageBlockProb float64
	WriteFailProb    float64
	NetworkDropProb  float64
	ReloadProb       float64
	MaxTickMs        int64
}

// DefaultFaultProfile returns a balanced FaultProfile suitable for exercising
// autosave debouncing, storage errors, offline transitions, and reloads.
func DefaultFaultProfile() FaultProfile {
	return FaultProfile{
		StorageBlockProb: 0.02,
		WriteFailProb:    0.02,
		NetworkDropProb:  0.03,
		ReloadProb:       0.03,
		MaxTickMs:        600,
	}
}

// ShouldBlockStorage reports whether rng draws a storage-block fault.
func (fp FaultProfile) ShouldBlockStorage(rng *rand.Rand) bool {
	return drawProb(rng, fp.StorageBlockProb)
}

// ShouldFailWrite reports whether rng draws a storage write failure fault.
func (fp FaultProfile) ShouldFailWrite(rng *rand.Rand) bool {
	return drawProb(rng, fp.WriteFailProb)
}

// ShouldDropNetwork reports whether rng draws a network-drop fault.
func (fp FaultProfile) ShouldDropNetwork(rng *rand.Rand) bool {
	return drawProb(rng, fp.NetworkDropProb)
}

// ShouldReload reports whether rng draws a tab-reload event.
func (fp FaultProfile) ShouldReload(rng *rand.Rand) bool {
	return drawProb(rng, fp.ReloadProb)
}

// TickMs draws a deterministic positive millisecond increment in [1, MaxTickMs].
// If MaxTickMs <= 0 or rng is nil, it returns 0.
func (fp FaultProfile) TickMs(rng *rand.Rand) int64 {
	if rng == nil || fp.MaxTickMs <= 0 {
		return 0
	}
	return 1 + rng.Int64N(fp.MaxTickMs)
}

func drawProb(rng *rand.Rand, prob float64) bool {
	if rng == nil || prob <= 0 {
		return false
	}
	if prob >= 1 {
		return true
	}
	return rng.Float64() < prob
}

// InvariantViolation describes a broken safety or convergence invariant
// observed after applying a simulation Step.
type InvariantViolation struct {
	Name   string
	Detail string
}

// Model defines a deterministic UI system under simulation.
//
// Implementations must derive all randomness solely from the *rand.Rand passed
// to GenerateStep and the seed passed to Reset, and must avoid nondeterministic
// iteration (such as unsorted map walks) when generating steps or checking
// invariants.
type Model interface {
	// Reset clears all simulated UI, tab, timer, storage, and oracle state for
	// a fresh simulation run or shrink replay under seed.
	Reset(seed uint64)
	// GenerateStep deterministically produces the next Step for step index idx.
	GenerateStep(rng *rand.Rand, idx int) Step
	// Apply executes step against the simulated system. A non-nil error is
	// recorded as an "apply_error" invariant violation.
	Apply(step Step) error
	// CheckInvariants verifies all system invariants and returns any violations.
	CheckInvariants() []InvariantViolation
}

// Config configures a deterministic simulation campaign.
type Config struct {
	Seeds              int
	BaseSeed           uint64
	StepsPerSeed       int
	MaxShrinkRounds    int
	StopOnFirstFailure bool
}

const (
	defaultSeeds           = 1
	defaultStepsPerSeed    = 50
	defaultMaxShrinkRounds = 64
	pcgStreamMix           = 0x9e3779b97f4a7c15
)

func normalizeConfig(cfg Config) Config {
	if cfg.Seeds <= 0 {
		cfg.Seeds = defaultSeeds
	}
	if cfg.StepsPerSeed <= 0 {
		cfg.StepsPerSeed = defaultStepsPerSeed
	}
	if cfg.MaxShrinkRounds <= 0 {
		cfg.MaxShrinkRounds = defaultMaxShrinkRounds
	}
	return cfg
}

// Failure captures a single failing simulation seed along with its original
// trace and delta-debugged minimal reproduction trace.
type Failure struct {
	Seed          uint64
	Violation     InvariantViolation
	OriginalSteps []Step
	MinimalSteps  []Step
	ShrinkRounds  int
}

// Report summarizes a completed simulation campaign across one or more seeds.
type Report struct {
	SeedsRun   int
	TotalSteps int
	Failures   []Failure
}

// Passed reports whether every simulated seed completed with zero failures.
func (r Report) Passed() bool {
	return len(r.Failures) == 0
}

// Harness binds a Model and Config for repeatable deterministic simulation
// runs, single-seed tracing, and trace replay.
type Harness struct {
	model Model
	cfg   Config
}

// NewHarness creates a deterministic simulation Harness for model and cfg.
func NewHarness(model Model, cfg Config) *Harness {
	return &Harness{
		model: model,
		cfg:   normalizeConfig(cfg),
	}
}

// Run executes the configured simulation campaign and returns the Report.
func (h *Harness) Run() Report {
	if h == nil || h.model == nil {
		return Report{}
	}
	return Run(h.model, h.cfg)
}

// TraceSeed deterministically executes a single seed for cfg.StepsPerSeed steps
// without shrinking, returning the exact executed step sequence and the first
// observed violation (if any).
func (h *Harness) TraceSeed(seed uint64) ([]Step, *InvariantViolation) {
	if h == nil || h.model == nil {
		return nil, nil
	}
	steps, violation, failed := runSingleSeed(h.model, seed, h.cfg.StepsPerSeed)
	if !failed {
		return steps, nil
	}
	v := violation
	return steps, &v
}

// NewRNG returns the deterministic PCG random generator used for seed.
func NewRNG(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, seed^pcgStreamMix))
}

// Run executes cfg.Seeds deterministic simulations against model, checking all
// invariants after every step. Whenever a violation occurs, Run automatically
// shrinks the failing trace via delta debugging (ddmin + single-step removal)
// to find a minimal reproduction trace.
func Run(model Model, cfg Config) Report {
	if model == nil {
		return Report{}
	}
	cfg = normalizeConfig(cfg)

	report := Report{}
	for i := 0; i < cfg.Seeds; i++ {
		seed := cfg.BaseSeed + uint64(i)
		trace, violation, failed := runSingleSeed(model, seed, cfg.StepsPerSeed)
		report.SeedsRun++
		report.TotalSteps += len(trace)

		if failed {
			orig := slices.Clone(trace)
			minimal, shrunkViolation, rounds := Shrink(model, seed, orig, violation, cfg.MaxShrinkRounds)
			report.Failures = append(report.Failures, Failure{
				Seed:          seed,
				Violation:     shrunkViolation,
				OriginalSteps: orig,
				MinimalSteps:  minimal,
				ShrinkRounds:  rounds,
			})
			if cfg.StopOnFirstFailure {
				break
			}
		}
	}
	return report
}

func safeApply(model Model, step Step) (err error, panicViolation *InvariantViolation) {
	defer func() {
		if r := recover(); r != nil {
			panicViolation = &InvariantViolation{
				Name:   "panic",
				Detail: fmt.Sprintf("Apply panicked: %v", r),
			}
		}
	}()
	return model.Apply(step), nil
}

func safeCheckInvariants(model Model) (violations []InvariantViolation, panicViolation *InvariantViolation) {
	defer func() {
		if r := recover(); r != nil {
			panicViolation = &InvariantViolation{
				Name:   "panic",
				Detail: fmt.Sprintf("CheckInvariants panicked: %v", r),
			}
		}
	}()
	return model.CheckInvariants(), nil
}

func matchesViolation(v, target InvariantViolation) bool {
	return v.Name == target.Name && v.Detail == target.Detail
}

func runSingleSeed(model Model, seed uint64, stepsPerSeed int) ([]Step, InvariantViolation, bool) {
	model.Reset(seed)
	rng := NewRNG(seed)
	trace := make([]Step, 0, stepsPerSeed)

	for idx := 0; idx < stepsPerSeed; idx++ {
		step := model.GenerateStep(rng, idx)
		step.Index = idx
		trace = append(trace, step)

		err, panicV := safeApply(model, step)
		if panicV != nil {
			return trace, *panicV, true
		}
		if err != nil {
			return trace, InvariantViolation{
				Name:   "apply_error",
				Detail: err.Error(),
			}, true
		}
		violations, panicV := safeCheckInvariants(model)
		if panicV != nil {
			return trace, *panicV, true
		}
		if len(violations) > 0 {
			return trace, violations[0], true
		}
	}
	return trace, InvariantViolation{}, false
}

// ReplaySteps resets model under seed and applies steps sequentially, returning
// the first violation, its 0-based index in steps, and true if any violation
// occurred.
func ReplaySteps(model Model, seed uint64, steps []Step) (InvariantViolation, int, bool) {
	if model == nil {
		return InvariantViolation{}, -1, false
	}
	model.Reset(seed)
	for i, step := range steps {
		err, panicV := safeApply(model, step)
		if panicV != nil {
			return *panicV, i, true
		}
		if err != nil {
			return InvariantViolation{
				Name:   "apply_error",
				Detail: err.Error(),
			}, i, true
		}
		violations, panicV := safeCheckInvariants(model)
		if panicV != nil {
			return *panicV, i, true
		}
		if len(violations) > 0 {
			return violations[0], i, true
		}
	}
	return InvariantViolation{}, -1, false
}

// replayForViolation replays steps and succeeds (returns true) if and only if
// the exact target violation (both Name and Detail) is reproduced. If reproduced
// early at index k, k is returned so trailing steps can be truncated immediately.
func replayForViolation(model Model, seed uint64, steps []Step, target InvariantViolation) (InvariantViolation, int, bool) {
	model.Reset(seed)
	for i, step := range steps {
		err, panicV := safeApply(model, step)
		if panicV != nil {
			if matchesViolation(*panicV, target) {
				return *panicV, i, true
			}
			// Different panic before reaching target violation.
			return InvariantViolation{}, -1, false
		}
		if err != nil {
			v := InvariantViolation{
				Name:   "apply_error",
				Detail: err.Error(),
			}
			if matchesViolation(v, target) {
				return v, i, true
			}
			// Different failure mode before reaching target invariant.
			return InvariantViolation{}, -1, false
		}
		violations, panicV := safeCheckInvariants(model)
		if panicV != nil {
			if matchesViolation(*panicV, target) {
				return *panicV, i, true
			}
			return InvariantViolation{}, -1, false
		}
		for _, v := range violations {
			if matchesViolation(v, target) {
				return v, i, true
			}
		}
	}
	return InvariantViolation{}, -1, false
}

// Shrink applies Zeller's delta-debugging algorithm (ddmin binary/n-way split
// and complement removal) followed by single-step removal passes to find a
// minimal subsequence of steps that still reproduces target (Name and Detail)
// under seed.
func Shrink(model Model, seed uint64, steps []Step, target InvariantViolation, maxRounds int) ([]Step, InvariantViolation, int) {
	if model == nil || len(steps) == 0 {
		return slices.Clone(steps), target, 0
	}
	if maxRounds <= 0 {
		maxRounds = defaultMaxShrinkRounds
	}

	current := slices.Clone(steps)
	bestViolation := target
	rounds := 0

	// Truncate any unnecessary suffix if target already triggers earlier.
	if v, hitIdx, ok := replayForViolation(model, seed, current, target); ok && hitIdx < len(current)-1 {
		current = slices.Clone(current[:hitIdx+1])
		bestViolation = v
	}

	if len(current) <= 1 {
		return current, bestViolation, rounds
	}

	// Phase 1: ddmin n-way partitioning (subsets then complements).
	n := 2
	oneMinimalVerified := false
	for len(current) >= 2 && rounds < maxRounds {
		if n > len(current) {
			n = len(current)
		}

		reduced := false
		// Compute n contiguous chunks covering [0, len(current)).
		chunkStart := 0
		baseSize := len(current) / n
		rem := len(current) % n
		starts := make([]int, n)
		ends := make([]int, n)
		for i := 0; i < n; i++ {
			sz := baseSize
			if i < rem {
				sz++
			}
			starts[i] = chunkStart
			ends[i] = chunkStart + sz
			chunkStart += sz
		}

		// 1a. Try reducing directly to a single chunk.
		for i := 0; i < n; i++ {
			sub := current[starts[i]:ends[i]]
			if len(sub) == 0 || len(sub) >= len(current) {
				continue
			}
			if v, hitIdx, ok := replayForViolation(model, seed, sub, target); ok {
				current = slices.Clone(sub[:hitIdx+1])
				bestViolation = v
				n = 2
				rounds++
				reduced = true
				oneMinimalVerified = false
				break
			}
		}

		// 1b. Try removing a chunk (complement). Skip when n == 2 because
		// complements of 2 chunks are identical to the 2 chunks already tested.
		if !reduced && n > 2 {
			buf := make([]Step, 0, len(current))
			for i := 0; i < n; i++ {
				buf = buf[:0]
				buf = append(buf, current[:starts[i]]...)
				buf = append(buf, current[ends[i]:]...)
				if len(buf) == 0 {
					continue
				}
				if v, hitIdx, ok := replayForViolation(model, seed, buf, target); ok {
					current = slices.Clone(buf[:hitIdx+1])
					bestViolation = v
					if n-1 > 2 {
						n = n - 1
					} else {
						n = 2
					}
					rounds++
					reduced = true
					oneMinimalVerified = false
					break
				}
			}
		}

		if !reduced {
			if n >= len(current) {
				oneMinimalVerified = true
				break
			}
			n = min(n*2, len(current))
			rounds++
		}
	}

	// Phase 2: single-step removal fixpoint pass to guarantee 1-minimality.
	if !oneMinimalVerified && len(current) > 1 && rounds < maxRounds {
		buf := make([]Step, 0, len(current))
		for len(current) > 1 && rounds < maxRounds {
			removed := false
			for i := 0; i < len(current); i++ {
				buf = buf[:0]
				buf = append(buf, current[:i]...)
				buf = append(buf, current[i+1:]...)
				if v, hitIdx, ok := replayForViolation(model, seed, buf, target); ok {
					current = slices.Clone(buf[:hitIdx+1])
					bestViolation = v
					rounds++
					removed = true
					break
				}
			}
			if !removed {
				break
			}
		}
	}

	return current, bestViolation, rounds
}

// ExportReplay converts a failing simulation's MinimalSteps (falling back to
// OriginalSteps if MinimalSteps is empty) into a canonical, deterministic
// .fwreplay.json session encoded via replay.EncodeJSON.
func ExportReplay(f Failure, url string) []byte {
	initialURL := url
	if initialURL == "" {
		initialURL = "/"
	}

	srcSteps := f.MinimalSteps
	if len(srcSteps) == 0 {
		srcSteps = f.OriginalSteps
	}

	replaySteps := make([]replay.Step, 0, len(srcSteps))
	var offsetMs int64
	for i, st := range srcSteps {
		if st.AdvanceMs > 0 {
			offsetMs += st.AdvanceMs
		}
		meta := map[string]string{
			"simIndex": strconv.Itoa(st.Index),
			"simKind":  string(st.Kind),
			"tab":      strconv.Itoa(st.Tab),
		}
		if st.Name != "" {
			meta["simName"] = st.Name
		}

		rs := replay.Step{
			Seq:      i + 1,
			OffsetMs: offsetMs,
			Meta:     meta,
		}

		switch st.Kind {
		case StepAction:
			if st.Arg != "" {
				rs.Kind = replay.EventInput
				rs.Selector = st.Name
				rs.Value = st.Arg
			} else {
				rs.Kind = replay.EventClick
				rs.Selector = st.Name
			}
		case StepTick:
			rs.Kind = replay.EventTimerAdvance
			rs.Value = strconv.FormatInt(st.AdvanceMs, 10)
		case StepReload:
			rs.Kind = replay.EventNavigate
			if st.Arg != "" {
				rs.Target = st.Arg
			} else {
				rs.Target = initialURL
			}
		case StepFault:
			switch st.Name {
			case "offline", "network_drop":
				rs.Kind = replay.EventOnline
				rs.Value = "false"
			case "online":
				rs.Kind = replay.EventOnline
				rs.Value = "true"
			default:
				rs.Kind = replay.EventSignalSet
				rs.Target = "sim.fault." + st.Name
				rs.Value = st.Arg
			}
		case StepSync:
			rs.Kind = replay.EventSignalSet
			if st.Name != "" {
				rs.Target = "sim.sync." + st.Name
			} else {
				rs.Target = "sim.sync"
			}
			rs.Value = st.Arg
		default:
			rs.Kind = replay.EventSignalSet
			rs.Target = st.Name
			rs.Value = st.Arg
		}

		replaySteps = append(replaySteps, rs)
	}

	expectedErr := f.Violation.Name
	if f.Violation.Detail != "" {
		if expectedErr != "" {
			expectedErr += ": " + f.Violation.Detail
		} else {
			expectedErr = f.Violation.Detail
		}
	}

	sess := replay.Session{
		FormatVersion: replay.Version,
		AppVersion:    "sim",
		InitialURL:    initialURL,
		Seed:          int64(f.Seed),
		Steps:         replaySteps,
		ExpectedError: expectedErr,
	}

	encoded, err := replay.EncodeJSON(sess)
	if err != nil {
		return nil
	}
	return encoded
}

// FormatFailure renders a human-readable summary of f including its seed,
// invariant name and detail, original-to-minimal step count reduction, and the
// exact minimal reproduction step sequence.
func FormatFailure(f Failure) string {
	var b strings.Builder
	fmt.Fprintf(&b, "SIM FAILURE (seed=%d)\n", f.Seed)
	fmt.Fprintf(&b, "  invariant: %s\n", f.Violation.Name)
	if f.Violation.Detail != "" {
		fmt.Fprintf(&b, "  detail:    %s\n", f.Violation.Detail)
	}
	fmt.Fprintf(&b, "  shrunk:    %d steps -> %d steps (%d shrink rounds)\n",
		len(f.OriginalSteps), len(f.MinimalSteps), f.ShrinkRounds)
	b.WriteString("  minimal trace:\n")
	for i, st := range f.MinimalSteps {
		fmt.Fprintf(&b, "    %d. [orig #%d tab=%d] %s", i+1, st.Index, st.Tab, st.Kind)
		if st.Name != "" {
			fmt.Fprintf(&b, " %s", st.Name)
		}
		if st.Arg != "" {
			fmt.Fprintf(&b, " arg=%q", st.Arg)
		}
		if st.AdvanceMs != 0 {
			fmt.Fprintf(&b, " advance=+%dms", st.AdvanceMs)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
