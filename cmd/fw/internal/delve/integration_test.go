package delve_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

const fixtureCart = `package cart

// Item is one line of a cart.
type Item struct {
	Name  string
	Price int
	Qty   int
}

// Cart collects items.
type Cart struct {
	Items []Item
	Total int
}

// Add puts qty of an item in the cart.
func (c *Cart) Add(name string, price, qty int) {
	line := price * qty
	c.Total += line
	c.Items = append(c.Items, Item{Name: name, Price: price, Qty: qty})
}
`

const fixtureCartTest = `package cart

import "testing"

func TestAdd(t *testing.T) {
	c := &Cart{}
	c.Add("tea", 3, 2)
	c.Add("jam", 5, 1)
	if c.Total != 11 {
		t.Fatalf("total = %d, want 11", c.Total)
	}
}
`

// writeFixtureModule creates a tiny module with one package and one test.
func writeFixtureModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":            "module example.com/fixture\n\ngo 1.25\n",
		"cart/cart.go":      fixtureCart,
		"cart/cart_test.go": fixtureCartTest,
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func lineOf(t *testing.T, src, needle string) int {
	t.Helper()
	for i, l := range strings.Split(src, "\n") {
		if strings.Contains(l, needle) {
			return i + 1
		}
	}
	t.Fatalf("%q not found in source", needle)
	return 0
}

// TestRealDlv debugs a real test under a real dlv: it breaks in a function,
// reads a local, steps and evaluates, then proves dlv and the test process are
// gone after Stop. It skips when dlv is not installed (or unsupported, as on
// windows/arm64); Linux CI installs dlv.
func TestRealDlv(t *testing.T) {
	if _, err := delve.FindDlv(); err != nil {
		t.Skipf("dlv is not available: %v", err)
	}
	project := writeFixtureModule(t)
	m := delve.NewManager(delve.ManagerOptions{ProjectDir: project})
	t.Cleanup(func() { m.Close(context.Background()) })
	ctx := context.Background()

	atLine := lineOf(t, fixtureCart, "c.Total += line")
	s, err := m.Start(ctx, delve.StartRequest{
		Target:      delve.Target{Test: &delve.TestTarget{Pkg: "./cart", Run: "^TestAdd$"}},
		Breakpoints: []delve.BreakpointSpec{{File: "cart/cart.go", Line: atLine}},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	dlvPID, prog := s.DlvPID(), s.DebuggeePID()
	if prog == 0 || !delve.ProcessAlive(dlvPID) || !delve.ProcessAlive(prog) {
		t.Fatalf("dlv %d and the test process %d should be running", dlvPID, prog)
	}

	stop, err := s.Command(ctx, "continue", 0)
	if err != nil {
		t.Fatalf("continue: %v", err)
	}
	if stop.Reason != "breakpoint" || stop.Location == nil || stop.Location.Line != atLine || !strings.HasSuffix(stop.Location.File, "cart.go") {
		t.Fatalf("continue stopped with %+v, want the breakpoint at cart.go:%d", stop, atLine)
	}

	snap, err := s.Snapshot(ctx, delve.SnapshotRequest{})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Stack) < 2 || !strings.HasSuffix(snap.Stack[0].Place.Function, "Cart).Add") {
		t.Fatalf("stack = %+v, want Add on top of TestAdd", snap.Stack)
	}
	values := map[string]string{}
	for _, v := range append(snap.Stack[0].Locals, snap.Stack[0].Args...) {
		values[v.Name] = v.Value
	}
	if values["line"] != "6" || values["name"] != "tea" || values["price"] != "3" || values["qty"] != "2" {
		t.Fatalf("locals and args = %v, want line=6 name=tea price=3 qty=2", values)
	}
	if len(snap.Goroutines) == 0 {
		t.Error("no goroutines reported")
	}

	step, err := s.Command(ctx, "next", 0)
	if err != nil || step.Reason != "step" || step.Location == nil || step.Location.Line != atLine+1 {
		t.Fatalf("next = %+v, %v; want a step to line %d", step, err, atLine+1)
	}
	total, err := s.Eval(ctx, "c.Total", 0, delve.LoadConfig{})
	if err != nil || total.Value != "6" {
		t.Fatalf("Eval(c.Total) = %+v, %v; want 6 after the step", total, err)
	}
	if _, err := s.Eval(ctx, "len(c.Items)", 0, delve.LoadConfig{}); err != nil {
		t.Errorf("Eval(len(c.Items)) = %v, want it allowed", err)
	}
	if _, err := s.Eval(ctx, "c.Add(\"x\", 1, 1)", 0, delve.LoadConfig{}); codeOf(err) != delve.CodeEvalRefused {
		t.Errorf("Eval of a call = %v, want %s", err, delve.CodeEvalRefused)
	}
	if v, err := s.Eval(ctx, "c.Items", 0, delve.LoadConfig{}); err != nil {
		t.Errorf("Eval(c.Items) = %v", err)
	} else if v.Len != 0 {
		t.Errorf("c.Items has len %d before the append, want 0", v.Len)
	}

	res, err := s.Stop(ctx)
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	waitGone(t, "dlv", dlvPID)
	waitGone(t, "test process", prog)
	if res.DlvPID != dlvPID {
		t.Errorf("Stop reported dlv pid %d, want %d", res.DlvPID, dlvPID)
	}
}

// TestRealDlvRunsTestToTheEnd checks that a passing test exits cleanly under
// dlv and that its output is kept.
func TestRealDlvRunsTestToTheEnd(t *testing.T) {
	if _, err := delve.FindDlv(); err != nil {
		t.Skipf("dlv is not available: %v", err)
	}
	m := delve.NewManager(delve.ManagerOptions{ProjectDir: writeFixtureModule(t)})
	t.Cleanup(func() { m.Close(context.Background()) })
	ctx := context.Background()
	s, err := m.Start(ctx, delve.StartRequest{Target: delve.Target{Test: &delve.TestTarget{Pkg: "./cart", Run: "^TestAdd$"}}})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	stop, err := s.Command(ctx, "continue", 0)
	if err != nil || !stop.Exited || exitOf(stop.ExitStatus) != 0 {
		t.Fatalf("continue = %+v, %v; want a clean exit", stop, err)
	}
	if !strings.Contains(stop.Output, "PASS") {
		t.Errorf("output tail = %q, want the test's PASS line", stop.Output)
	}
}

// TestRealDlvReportsWhyItCannotLaunch checks that a target dlv cannot run fails
// with dlv's reason, which dlv prints after its listening line.
func TestRealDlvReportsWhyItCannotLaunch(t *testing.T) {
	if _, err := delve.FindDlv(); err != nil {
		t.Skipf("dlv is not available: %v", err)
	}
	// The module root has no Go files with tests, so there is no test binary.
	project := writeFixtureModule(t)
	if err := os.WriteFile(filepath.Join(project, "root.go"), []byte("package root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := delve.NewManager(delve.ManagerOptions{ProjectDir: project})
	t.Cleanup(func() { m.Close(context.Background()) })
	_, err := m.Start(context.Background(), delve.StartRequest{Target: delve.Target{Test: &delve.TestTarget{Pkg: ".", Run: "^TestAdd$"}}})
	if codeOf(err) != delve.CodeStart || !strings.Contains(err.Error(), "could not launch process") {
		t.Fatalf("Start = %v, want %s quoting dlv's reason", err, delve.CodeStart)
	}
}
