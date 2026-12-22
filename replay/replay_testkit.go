//go:build !js || !wasm

package replay

import (
	"fmt"
	"go/format"
	"go/token"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// StepTrace captures the deterministic outcome of replaying a single Step.
type StepTrace struct {
	Seq      int       `json:"seq"`
	Kind     EventKind `json:"kind"`
	Selector string    `json:"selector,omitempty"`
	Target   string    `json:"target,omitempty"`
	Value    string    `json:"value,omitempty"`
	DOMHash  string    `json:"domHash"`
	// Expected is the step's recorded DOM hash, empty when the session has none.
	Expected string `json:"expectedDOMHash,omitempty"`
	// Diverged reports that the DOM hash differs from Expected.
	Diverged bool `json:"diverged,omitempty"`
	// Error is the step's error: a missing target, an unsupported kind or a
	// panic raised by a handler, which is the testkit analogue of a console error.
	Error string `json:"error,omitempty"`
	html  string
}

// ReplayResult holds the full trace, final DOM HTML, FNV-1a DOM hash, and any
// error observed while deterministically replaying a Session.
type ReplayResult struct {
	Env          *testkit.Env
	DOM          *testkit.TestDOM
	FinalHTML    string
	FinalDOMHash string
	Trace        []StepTrace
	// StepDurations is the wall time of each step, handler and flush included,
	// parallel to Trace. Timing varies between runs, so it is kept out of Trace.
	StepDurations []time.Duration
	Error         error
	// Divergence is the first step whose DOM differs from its recorded hash.
	Divergence *Divergence
}

// PlayerOption configures a Player created with NewPlayer.
type PlayerOption func(*Player)

// WithSignalHandler registers an optional callback invoked for EventSignalSet steps.
func WithSignalHandler(fn func(target, value string)) PlayerOption {
	return func(p *Player) { p.onSignal = fn }
}

// WithRPCHandler registers an optional callback invoked for EventRPCResponse steps.
func WithRPCHandler(fn func(target, payload string)) PlayerOption {
	return func(p *Player) { p.onRPC = fn }
}

// Player deterministically executes recorded replay Sessions against an *app.App
// inside an isolated headless testkit.Env.
type Player struct {
	app      *app.App
	onSignal func(target, value string)
	onRPC    func(target, payload string)
}

// NewPlayer creates a deterministic replay Player bound to a.
func NewPlayer(a *app.App, opts ...PlayerOption) *Player {
	p := &Player{app: a}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Run creates a Player for a and deterministically replays every step in s.
func Run(t testing.TB, a *app.App, s Session) ReplayResult {
	t.Helper()
	return NewPlayer(a).Run(t, s)
}

// Run deterministically replays s inside a fresh testkit.Env, capturing a
// step-by-step trace and final FNV-1a DOM snapshot hash.
func (p *Player) Run(t testing.TB, s Session) ReplayResult {
	t.Helper()

	if err := ValidateExpectations(s); err != nil {
		return ReplayResult{Error: err}
	}

	initialURL := s.InitialURL
	if initialURL == "" {
		initialURL = "/"
	}
	initialLocale := s.InitialLocale
	if initialLocale == "" {
		initialLocale = "en"
	}

	env := testkit.New(t,
		testkit.WithApp(p.app),
		testkit.InitialURL(initialURL),
		testkit.WithLocale(initialLocale),
	)
	dom := env.HydrateSSR(initialURL)
	env.Flush()

	res := ReplayResult{
		Env:   env,
		DOM:   dom,
		Trace: make([]StepTrace, 0, len(s.Steps)),
	}

	for idx, step := range s.Steps {
		seq := step.Seq
		if seq == 0 {
			seq = idx + 1
		}
		started := time.Now()
		var stepErr error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					stepErr = fmt.Errorf("replay step %d (%s) panic: %v", seq, step.Kind, rec)
				}
			}()
			switch step.Kind {
			case EventClick:
				el := querySelector(dom, step.Selector, step.Target)
				if !el.Exists() {
					stepErr = fmt.Errorf("replay step %d: click target %q not found", seq, firstNonEmpty(step.Selector, step.Target))
					return
				}
				el.Click()
				env.Flush()

			case EventInput:
				el := querySelector(dom, step.Selector, step.Target)
				if !el.Exists() {
					stepErr = fmt.Errorf("replay step %d: input target %q not found", seq, firstNonEmpty(step.Selector, step.Target))
					return
				}
				el.Input(step.Value)
				env.Flush()

			case EventSubmit:
				sel := firstNonEmpty(step.Selector, step.Target)
				var el *testkit.TestEl
				if sel == "" {
					if forms := dom.QueryAll("form"); len(forms) > 0 {
						el = forms[0]
					}
				} else {
					el = querySelector(dom, sel, "")
				}
				if el == nil || !el.Exists() {
					stepErr = fmt.Errorf("replay step %d: submit target %q not found", seq, sel)
					return
				}
				el.Submit()
				env.Flush()

			case EventNavigate:
				target := firstNonEmpty(step.Target, step.Value)
				if target == "" {
					target = "/"
				}
				dom = env.HydrateSSR(target)
				env.Flush()

			case EventTimerAdvance:
				ms := parseDurationMs(step.Value, step.OffsetMs)
				if ms > 0 {
					env.Clock().Advance(time.Duration(ms) * time.Millisecond)
				}
				env.Flush()

			case EventOnline:
				env.SetOnline(parseBoolValue(step.Value, true))

			case EventReducedMotion:
				env.SetReducedMotion(parseBoolValue(step.Value, false))

			case EventSignalSet:
				if p.onSignal != nil {
					p.onSignal(step.Target, step.Value)
				}
				env.Flush()

			case EventRPCResponse:
				if p.onRPC != nil {
					p.onRPC(step.Target, step.Value)
				}
				env.Flush()

			default:
				stepErr = fmt.Errorf("replay step %d: unsupported event kind %q", seq, step.Kind)
			}
		}()

		html := dom.HTML()
		tr := StepTrace{
			Seq:      seq,
			Kind:     step.Kind,
			Selector: step.Selector,
			Target:   step.Target,
			Value:    step.Value,
			DOMHash:  HashDOM(html),
			Expected: step.Meta[MetaDOMHash],
			html:     html,
		}
		if stepErr != nil {
			tr.Error = stepErr.Error()
			if res.Error == nil {
				res.Error = stepErr
			}
		}
		if tr.Expected != "" && tr.Expected != tr.DOMHash {
			tr.Diverged = true
			if res.Divergence == nil {
				res.Divergence = divergenceFor(step, seq, tr, step.Meta[MetaDOMHTML])
			}
		}
		res.Trace = append(res.Trace, tr)
		res.StepDurations = append(res.StepDurations, time.Since(started))
	}

	env.Flush()
	res.DOM = dom
	res.FinalHTML = dom.HTML()
	res.FinalDOMHash = HashDOM(res.FinalHTML)

	registerFailureArtifacts(t, s, res)

	if s.ExpectedDOMHash != "" && res.Error == nil && res.FinalDOMHash != s.ExpectedDOMHash {
		res.Error = fmt.Errorf("replay: final DOM hash %s does not match expected %s", res.FinalDOMHash, s.ExpectedDOMHash)
	}
	if s.ExpectedError != "" {
		if res.Error == nil {
			res.Error = fmt.Errorf("replay: expected error containing %q, got nil", s.ExpectedError)
		} else if !strings.Contains(res.Error.Error(), s.ExpectedError) {
			res.Error = fmt.Errorf("replay: error %q does not contain expected %q", res.Error.Error(), s.ExpectedError)
		}
	}
	return res
}

func querySelector(dom *testkit.TestDOM, selector, target string) *testkit.TestEl {
	sel := firstNonEmpty(selector, target)
	switch {
	case strings.HasPrefix(sel, "role:"):
		parts := strings.SplitN(strings.TrimPrefix(sel, "role:"), ":", 2)
		role := parts[0]
		if role == "" {
			role = "button"
		}
		if len(parts) == 2 && parts[1] != "" {
			return dom.ByRole(role, parts[1])
		}
		return dom.ByRole(role)
	case strings.HasPrefix(sel, "label:"):
		return dom.ByLabel(strings.TrimPrefix(sel, "label:"))
	case strings.HasPrefix(sel, "text:"):
		return dom.ByText(strings.TrimPrefix(sel, "text:"))
	case strings.HasPrefix(sel, "testid:"):
		return dom.ByTestID(strings.TrimPrefix(sel, "testid:"))
	case strings.HasPrefix(sel, "data-testid="):
		return dom.ByTestID(strings.Trim(strings.TrimPrefix(sel, "data-testid="), `"'`))
	case strings.HasPrefix(sel, "#"), strings.HasPrefix(sel, "."), strings.HasPrefix(sel, "["):
		if matches := dom.QueryAll(sel); len(matches) > 0 {
			return matches[0]
		}
		return dom.ByTestID(sel)
	default:
		if el := dom.ByTestID(sel); el.Exists() {
			return el
		}
		if matches := dom.QueryAll(sel); len(matches) > 0 {
			return matches[0]
		}
		return dom.ByText(sel)
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func parseDurationMs(val string, fallback int64) int64 {
	if val != "" {
		if ms, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64); err == nil {
			return ms
		}
		if d, err := time.ParseDuration(strings.TrimSpace(val)); err == nil {
			return d.Milliseconds()
		}
	}
	return fallback
}

func parseBoolValue(val string, fallback bool) bool {
	if val == "" {
		return fallback
	}
	b, err := strconv.ParseBool(strings.TrimSpace(val))
	if err != nil {
		return fallback
	}
	return b
}

// GenerateRegressionTest emits a gofmt-formatted, runnable Go testkit
// regression test reproducing every step in s.
func GenerateRegressionTest(pkgName, testName string, s Session) string {
	pkg := sanitizePkgName(pkgName)
	fnName := sanitizeTestFuncName(testName)

	initialURL := s.InitialURL
	if initialURL == "" {
		initialURL = "/"
	}

	needsTime := false
	for _, st := range s.Steps {
		if st.Kind == EventTimerAdvance && parseDurationMs(st.Value, st.OffsetMs) > 0 {
			needsTime = true
			break
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString("import (\n")
	b.WriteString("\t\"testing\"\n")
	if needsTime {
		b.WriteString("\t\"time\"\n")
	}
	b.WriteString("\n\t\"github.com/monstercameron/GoWebFrameWerks/testkit\"\n")
	b.WriteString(")\n\n")

	fmt.Fprintf(&b, "// %s reproduces a recorded replay session (format v%d).\n", fnName, maxVersion(s.FormatVersion))
	fmt.Fprintf(&b, "func %s(t *testing.T) {\n", fnName)
	if s.InitialLocale != "" {
		fmt.Fprintf(&b, "\tenv := testkit.New(t, testkit.InitialURL(%q), testkit.WithLocale(%q))\n", initialURL, s.InitialLocale)
	} else {
		fmt.Fprintf(&b, "\tenv := testkit.New(t, testkit.InitialURL(%q))\n", initialURL)
	}
	fmt.Fprintf(&b, "\tdom := env.HydrateSSR(%q)\n\n", initialURL)

	for _, st := range s.Steps {
		switch st.Kind {
		case EventClick:
			fmt.Fprintf(&b, "\t%s.Click()\n", formatSelectorExpr(st.Selector, st.Target))
			b.WriteString("\tenv.Flush()\n")
		case EventInput:
			fmt.Fprintf(&b, "\t%s.Input(%q)\n", formatSelectorExpr(st.Selector, st.Target), st.Value)
			b.WriteString("\tenv.Flush()\n")
		case EventSubmit:
			sel := firstNonEmpty(st.Selector, st.Target)
			if sel == "" {
				b.WriteString("\tdom.ByRole(\"form\").Submit()\n")
			} else {
				fmt.Fprintf(&b, "\t%s.Submit()\n", formatSelectorExpr(st.Selector, st.Target))
			}
			b.WriteString("\tenv.Flush()\n")
		case EventNavigate:
			target := firstNonEmpty(st.Target, st.Value)
			if target == "" {
				target = "/"
			}
			fmt.Fprintf(&b, "\tdom = env.HydrateSSR(%q)\n", target)
			b.WriteString("\tenv.Flush()\n")
		case EventTimerAdvance:
			ms := parseDurationMs(st.Value, st.OffsetMs)
			if ms > 0 {
				fmt.Fprintf(&b, "\tenv.Clock().Advance(%d * time.Millisecond)\n", ms)
			}
			b.WriteString("\tenv.Flush()\n")
		case EventOnline:
			fmt.Fprintf(&b, "\tenv.SetOnline(%t)\n", parseBoolValue(st.Value, true))
		case EventReducedMotion:
			fmt.Fprintf(&b, "\tenv.SetReducedMotion(%t)\n", parseBoolValue(st.Value, false))
		case EventSignalSet:
			fmt.Fprintf(&b, "\t// Signal update: %s = %s\n", sanitizeComment(st.Target), sanitizeComment(st.Value))
			b.WriteString("\tenv.Flush()\n")
		case EventRPCResponse:
			fmt.Fprintf(&b, "\t// RPC response: %s -> %s\n", sanitizeComment(st.Target), sanitizeComment(st.Value))
			b.WriteString("\tenv.Flush()\n")
		}
	}

	if s.ExpectedDOMHash != "" {
		fmt.Fprintf(&b, "\n\t// Expected final DOM hash: %s\n", sanitizeComment(s.ExpectedDOMHash))
	}
	if s.ExpectedError != "" {
		fmt.Fprintf(&b, "\t// Expected error: %s\n", sanitizeComment(s.ExpectedError))
	}

	b.WriteString("\n\t_ = dom.HTML()\n")
	b.WriteString("\tenv.Flush()\n")
	b.WriteString("\tenv.AssertNoLeaks()\n")
	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return b.String()
	}
	return string(formatted)
}

func maxVersion(v int) int {
	if v <= 0 {
		return Version
	}
	return v
}

func formatSelectorExpr(selector, target string) string {
	sel := firstNonEmpty(selector, target)
	switch {
	case strings.HasPrefix(sel, "role:"):
		parts := strings.SplitN(strings.TrimPrefix(sel, "role:"), ":", 2)
		role := parts[0]
		if role == "" {
			role = "button"
		}
		if len(parts) == 2 && parts[1] != "" {
			return fmt.Sprintf("dom.ByRole(%q, %q)", role, parts[1])
		}
		return fmt.Sprintf("dom.ByRole(%q)", role)
	case strings.HasPrefix(sel, "label:"):
		return fmt.Sprintf("dom.ByLabel(%q)", strings.TrimPrefix(sel, "label:"))
	case strings.HasPrefix(sel, "text:"):
		return fmt.Sprintf("dom.ByText(%q)", strings.TrimPrefix(sel, "text:"))
	case strings.HasPrefix(sel, "testid:"):
		return fmt.Sprintf("dom.ByTestID(%q)", strings.TrimPrefix(sel, "testid:"))
	case strings.HasPrefix(sel, "data-testid="):
		return fmt.Sprintf("dom.ByTestID(%q)", strings.Trim(strings.TrimPrefix(sel, "data-testid="), `"'`))
	case strings.HasPrefix(sel, "#"), strings.HasPrefix(sel, "."), strings.HasPrefix(sel, "["):
		return fmt.Sprintf("dom.QueryAll(%q)[0]", sel)
	default:
		if sel == "" {
			sel = "unknown"
		}
		return fmt.Sprintf("dom.ByTestID(%q)", sel)
	}
}

func sanitizeComment(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

func sanitizePkgName(pkg string) string {
	var b strings.Builder
	for _, r := range pkg {
		if unicode.IsLetter(r) || r == '_' || (b.Len() > 0 && unicode.IsDigit(r)) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	res := b.String()
	if res == "" || res == "_" || token.Lookup(res).IsKeyword() {
		return "app_test"
	}
	return res
}

func sanitizeTestFuncName(name string) string {
	var parts []string
	var cur strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	if len(parts) == 0 {
		return "TestReplayRegression"
	}
	var out strings.Builder
	for _, p := range parts {
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		out.WriteString(string(runes))
	}
	res := out.String()
	if !strings.HasPrefix(res, "Test") {
		res = "Test" + res
	}
	if res == "Test" {
		return "TestReplayRegression"
	}
	return res
}
