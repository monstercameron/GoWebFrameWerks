package drivecases

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Result is the part of an fw_drive result a case checks.
type Result struct {
	Passed  bool `json:"passed"`
	Trusted bool `json:"trusted"`
	Steps   []struct {
		Type   string `json:"type"`
		Passed bool   `json:"passed"`
		Error  string `json:"error"`
		Focus  *struct {
			After string `json:"after"`
		} `json:"focus"`
	} `json:"steps"`
}

// Observed is what the fixture page shows after a drive: window.__format() and
// window.__state().
type Observed struct {
	Events []string          `json:"events"`
	State  map[string]string `json:"state"`
}

// CheckResult returns what is wrong with the drive result, one line each.
func (c Case) CheckResult(r Result) []string {
	var bad []string
	steps := c.Steps
	if steps == 0 {
		steps = len(c.Actions)
	}
	if len(r.Steps) != steps {
		return []string{fmt.Sprintf("got %d steps, want %d: %+v", len(r.Steps), steps, r)}
	}
	if !r.Trusted {
		bad = append(bad, "got trusted=false, want true")
	}
	if c.Error != "" {
		if got := r.Steps[len(r.Steps)-1].Error; r.Passed || !strings.Contains(got, c.Error) {
			bad = append(bad, fmt.Sprintf("got passed=%v error %q, want a failure with %q", r.Passed, got, c.Error))
		}
	} else if !r.Passed {
		bad = append(bad, fmt.Sprintf("got passed=false, want true: %+v", r.Steps))
	}
	for i, want := range c.Focus {
		if got := r.Steps[i].Focus; got == nil || !strings.HasPrefix(got.After, want) {
			bad = append(bad, fmt.Sprintf("step %d: got focus %+v, want it on %s", i, got, want))
		}
	}
	return bad
}

// CheckPage returns what is wrong with what the page shows, one line each.
func (c Case) CheckPage(o Observed) []string {
	var bad []string
	for _, e := range o.Events {
		if strings.HasSuffix(e, "!") {
			bad = append(bad, "got an untrusted event "+e)
		}
	}
	if c.CheckEvents && !(len(o.Events) == 0 && len(c.Events) == 0) && !reflect.DeepEqual(o.Events, c.Events) {
		bad = append(bad, fmt.Sprintf("events:\n got %q\nwant %q", o.Events, c.Events))
	}
	for _, want := range c.Has {
		if !slices.Contains(o.Events, want) {
			bad = append(bad, fmt.Sprintf("got events %q, want %s among them", o.Events, want))
		}
	}
	for _, not := range c.Lacks {
		if slices.Contains(o.Events, not) {
			bad = append(bad, fmt.Sprintf("got events %q, want no %s", o.Events, not))
		}
	}
	for k, want := range c.State {
		if got, ok := o.State[k]; !ok || got != want {
			bad = append(bad, fmt.Sprintf("got %s %q, want %q", k, got, want))
		}
	}
	for k, not := range c.NotState {
		if got, ok := o.State[k]; !ok || got == not {
			bad = append(bad, fmt.Sprintf("got %s %q, want it changed from %q", k, got, not))
		}
	}
	return bad
}
