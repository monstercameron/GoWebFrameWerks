//go:build !js || !wasm

package replay

import (
	"errors"
	"fmt"
	"strings"
)

// Meta keys that carry per-step expectations. They live in Step.Meta so the
// .fwreplay.json wire format does not change: a step without them replays as
// before.
const (
	// MetaDOMHash holds the expected HashDOM of the DOM after the step.
	MetaDOMHash = "domHash"
	// MetaDOMHTML optionally holds the expected serialized DOM after the step.
	// It is what lets a divergence report a structural diff.
	MetaDOMHTML = "domHTML"
)

// maxStepHTMLBytes caps the expected HTML stored per step.
const maxStepHTMLBytes = 256 << 10

// SignalChange is a signal write observed during a step.
type SignalChange struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Divergence describes the first step whose DOM differs from its expectation.
type Divergence struct {
	Seq      int       `json:"seq"`
	Kind     EventKind `json:"kind"`
	Selector string    `json:"selector,omitempty"`
	Expected string    `json:"expected"`
	Got      string    `json:"got"`
	Diff     DOMDiff   `json:"diff"`
	// Signals lists the signal writes the step performed (testkit only).
	Signals []SignalChange `json:"signals,omitempty"`
	// Why names the first differing node and the signal writes of the step.
	Why string `json:"why"`
}

// Report is the JSON-friendly outcome of a replay, shared by the testkit runner
// and the fw_replay_run and fw replay run commands.
type Report struct {
	OK           bool         `json:"ok"`
	Steps        []ReportStep `json:"steps"`
	FinalDOMHash string       `json:"finalDOMHash"`
	Divergence   *Divergence  `json:"divergence,omitempty"`
	Error        string       `json:"error,omitempty"`
}

// ReportStep is a StepTrace with the wall time of its step. The trace itself is
// deterministic; the duration is reported beside it.
type ReportStep struct {
	StepTrace
	DurationMs int64 `json:"durationMs"`
}

// reportSteps pairs each trace step with its duration.
func reportSteps(res ReplayResult) []ReportStep {
	out := make([]ReportStep, 0, len(res.Trace))
	for i, tr := range res.Trace {
		rs := ReportStep{StepTrace: tr}
		if i < len(res.StepDurations) {
			rs.DurationMs = res.StepDurations[i].Milliseconds()
		}
		out = append(out, rs)
	}
	return out
}

// ReportOf converts a ReplayResult into a Report.
func ReportOf(res ReplayResult) Report {
	rep := Report{
		OK:           res.Error == nil && res.Divergence == nil,
		Steps:        reportSteps(res),
		FinalDOMHash: res.FinalDOMHash,
		Divergence:   res.Divergence,
	}
	if rep.Steps == nil {
		rep.Steps = []ReportStep{}
	}
	if res.Error != nil {
		rep.Error = res.Error.Error()
	}
	return rep
}

// ValidateExpectations checks the per-step expectations of s before any step
// runs. A replay file may come from someone else, so every value is checked for
// shape and size; nothing in it is evaluated.
func ValidateExpectations(s Session) error {
	for i, st := range s.Steps {
		if len(st.Meta) > 64 {
			return fmt.Errorf("replay step %d: too many meta entries", i+1)
		}
		if h, ok := st.Meta[MetaDOMHash]; ok && !validHash(h) {
			return fmt.Errorf("replay step %d: %s must be fnv1a64:<16 hex digits>", i+1, MetaDOMHash)
		}
		if html, ok := st.Meta[MetaDOMHTML]; ok && len(html) > maxStepHTMLBytes {
			return fmt.Errorf("replay step %d: %s exceeds %d bytes", i+1, MetaDOMHTML, maxStepHTMLBytes)
		}
	}
	return nil
}

func validHash(h string) bool {
	const prefix = "fnv1a64:"
	if len(h) != len(prefix)+16 || !strings.HasPrefix(h, prefix) {
		return false
	}
	for i := len(prefix); i < len(h); i++ {
		c := h[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Stamp returns s with the per-step expectations taken from res, a run of s
// that is known to be good. With withHTML, each step also keeps its serialized
// DOM so a later divergence can be diffed. res must come from replaying s.
func Stamp(s Session, res ReplayResult, withHTML bool) (Session, error) {
	if len(res.Trace) != len(s.Steps) {
		return Session{}, errors.New("replay: stamp needs a run of the same session")
	}
	out := s
	out.Steps = make([]Step, len(s.Steps))
	for i, st := range s.Steps {
		cp := st
		cp.Meta = make(map[string]string, len(st.Meta)+2)
		for k, v := range st.Meta {
			cp.Meta[k] = v
		}
		cp.Meta[MetaDOMHash] = res.Trace[i].DOMHash
		if withHTML {
			if len(res.Trace[i].html) > maxStepHTMLBytes {
				return Session{}, fmt.Errorf("replay step %d: DOM exceeds %d bytes", i+1, maxStepHTMLBytes)
			}
			cp.Meta[MetaDOMHTML] = res.Trace[i].html
		}
		out.Steps[i] = cp
	}
	return out, nil
}

// divergenceFor explains a step whose DOM hash differs from its expectation.
func divergenceFor(st Step, seq int, tr StepTrace, expectedHTML string) *Divergence {
	d := &Divergence{
		Seq:      seq,
		Kind:     st.Kind,
		Selector: firstNonEmpty(st.Selector, st.Target),
		Expected: st.Meta[MetaDOMHash],
		Got:      tr.DOMHash,
		Signals:  stepSignals(st),
	}
	if expectedHTML != "" {
		d.Diff = DiffHTML(expectedHTML, tr.html, MaxDiffChanges)
	} else {
		d.Diff = DOMDiff{Error: "the baseline has no " + MetaDOMHTML + "; stamp the session with html to get a diff"}
	}
	d.Why = divergenceWhy(d)
	return d
}

// stepSignals returns the signal writes a step performed. Only a testkit replay
// can name them: the replay itself wrote them.
func stepSignals(st Step) []SignalChange {
	if st.Kind != EventSignalSet {
		return nil
	}
	return []SignalChange{{Name: st.Target, Value: st.Value}}
}

func divergenceWhy(d *Divergence) string {
	var b strings.Builder
	fmt.Fprintf(&b, "step %d (%s", d.Seq, d.Kind)
	if d.Selector != "" {
		fmt.Fprintf(&b, " %s", d.Selector)
	}
	b.WriteString(") produced DOM hash ")
	b.WriteString(d.Got)
	b.WriteString(", expected ")
	b.WriteString(d.Expected)
	if d.Diff.Error != "" {
		b.WriteString("; ")
		b.WriteString(d.Diff.Error)
		return b.String()
	}
	fmt.Fprintf(&b, "; %d added, %d removed, %d changed", d.Diff.Added, d.Diff.Removed, d.Diff.Changed)
	if len(d.Diff.Changes) > 0 {
		first := d.Diff.Changes[0]
		fmt.Fprintf(&b, "; first difference %s at %s", first.Op, first.Path)
	}
	return b.String()
}
