package mcpserver

import (
	"fmt"
	"strings"
)

// testGen accumulates the body, executable assertions and unsupported steps
// of one generated testkit file. Both fw_replay_to_test and fw_export_test
// build their output through it so the app binding, the incomplete-scaffold
// header and the assertion forms cannot drift apart.
type testGen struct {
	factory     string
	body        strings.Builder
	unsupported []string
	asserts     int
	needsTime   bool
	needsHash   bool
	needsStr    bool

	needsQueryMock bool
	needsTaskMock  bool
	mocks          []string

	// extraImports are import paths the app factory expression needs.
	extraImports []string
}

// appFactoryArg reads the shared appFactory tool input: a Go expression that
// returns the fixture *app.App passed to testkit.WithApp.
func appFactoryArg(args map[string]any) string {
	v, _ := args["appFactory"].(string)
	return strings.TrimSpace(v)
}

func newTestGen(appFactory []string) *testGen {
	g := &testGen{}
	if len(appFactory) > 0 {
		g.factory = sanitizeReplayComment(strings.TrimSpace(appFactory[0]))
	}
	return g
}

// newEnv writes the testkit.New line and the first HydrateSSR call.
func (g *testGen) newEnv(initialURL string, opts ...string) {
	if g.factory == "" {
		g.body.WriteString("\tt.Skip(\"incomplete scaffold: see the file header\")\n")
	}
	fmt.Fprintf(&g.body, "\tenv := testkit.New(t, testkit.InitialURL(%q)", initialURL)
	for _, o := range opts {
		g.body.WriteString(", " + o)
	}
	if g.factory != "" {
		fmt.Fprintf(&g.body, ", testkit.WithApp(%s)", g.factory)
	}
	g.body.WriteString(")\n")
	for _, m := range g.mocks {
		g.body.WriteString("\t" + m + "\n")
	}
	fmt.Fprintf(&g.body, "\tdom := env.HydrateSSR(%q)\n\n", initialURL)
}

func (g *testGen) line(format string, a ...any) {
	g.body.WriteString("\t" + fmt.Sprintf(format, a...) + "\n")
}

func (g *testGen) flush() { g.body.WriteString("\tenv.Flush()\n") }

func (g *testGen) unsupport(format string, a ...any) {
	g.unsupported = append(g.unsupported, sanitizeReplayComment(fmt.Sprintf(format, a...)))
}

// observeSignal emits an assertion on what a signal-bound element shows. A
// signal is only ever read as a DOM observation: testkit cannot and must not
// force the internal value. target is "testid:<id>" naming the bound element.
func (g *testGen) observeSignal(target string, value any) bool {
	id, ok := strings.CutPrefix(target, "testid:")
	if !ok || id == "" {
		return false
	}
	fmt.Fprintf(&g.body, "\tif got, want := dom.ByTestID(%q).Text(), %q; got != want {\n", id, fmt.Sprint(value))
	fmt.Fprintf(&g.body, "\t\tt.Errorf(\"signal observation %%s: got %%q, want %%q\", %q, got, want)\n\t}\n", id)
	g.asserts++
	return true
}

// expectDOMHash asserts the FNV-1a 64 hash of the final HTML. Accepted forms
// are "fnv1a64:<hex>" and bare hex.
func (g *testGen) expectDOMHash(want string) {
	want = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(want), "fnv1a64:"))
	g.needsHash = true
	g.body.WriteString("\n\thasher := fnv.New64a()\n\thasher.Write([]byte(dom.HTML()))\n")
	fmt.Fprintf(&g.body, "\tif got, want := fmt.Sprintf(\"%%016x\", hasher.Sum64()), %q; got != want {\n", want)
	g.body.WriteString("\t\tt.Errorf(\"final DOM hash: got %s, want %s\", got, want)\n\t}\n")
	g.asserts++
}

// expectError asserts the expected error text is visible in the final DOM.
func (g *testGen) expectError(want string) {
	if w := strings.TrimSpace(want); w == "" || strings.EqualFold(w, "none") {
		return
	}
	g.needsStr = true
	fmt.Fprintf(&g.body, "\tif want := %q; !strings.Contains(dom.Text(), want) {\n", want)
	g.body.WriteString("\t\tt.Errorf(\"expected error %q not shown in DOM text %q\", want, dom.Text())\n\t}\n")
	g.asserts++
}

// header returns the file-level comment: incomplete-scaffold reasons and the
// steps that were not replayed.
func (g *testGen) header() string {
	var b strings.Builder
	var reasons []string
	if g.factory == "" {
		reasons = append(reasons, "no appFactory binding was given, so the test is skipped")
	}
	if g.asserts == 0 {
		reasons = append(reasons, "no expected outcome (DOM hash, expected error or signal observation) was recorded")
	}
	if len(reasons) > 0 {
		b.WriteString("// INCOMPLETE SCAFFOLD: " + strings.Join(reasons, "; ") + ".\n")
	}
	if len(g.unsupported) > 0 {
		b.WriteString("// Unsupported steps (not replayed):\n")
		for _, u := range g.unsupported {
			b.WriteString("//   - " + u + "\n")
		}
	}
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	return b.String()
}

func (g *testGen) imports() string {
	var b strings.Builder
	b.WriteString("import (\n")
	if g.needsQueryMock || g.needsTaskMock {
		b.WriteString("\t\"context\"\n\t\"encoding/json\"\n")
	}
	if g.needsHash {
		b.WriteString("\t\"fmt\"\n\t\"hash/fnv\"\n")
	}
	if g.needsStr || g.needsQueryMock || g.needsTaskMock {
		b.WriteString("\t\"strings\"\n")
	}
	b.WriteString("\t\"testing\"\n")
	if g.needsTime {
		b.WriteString("\t\"time\"\n")
	}
	b.WriteString("\n")
	if g.needsTaskMock {
		b.WriteString("\t\"github.com/monstercameron/GoWebFrameWerks/parallel\"\n")
	}
	if g.needsQueryMock {
		b.WriteString("\t\"github.com/monstercameron/GoWebFrameWerks/rpc\"\n")
	}
	b.WriteString("\t\"github.com/monstercameron/GoWebFrameWerks/testkit\"\n")
	for _, p := range g.extraImports {
		fmt.Fprintf(&b, "\t%q\n", p)
	}
	b.WriteString(")\n\n")
	return b.String()
}

// file assembles header, package clause, imports, doc comment and body.
func (g *testGen) file(pkg, doc, fnName string) string {
	var b strings.Builder
	b.WriteString(g.header())
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString(g.imports())
	b.WriteString(g.mockHelpers())
	b.WriteString(doc)
	fmt.Fprintf(&b, "func %s(t *testing.T) {\n", fnName)
	b.WriteString(g.body.String())
	b.WriteString("}\n")
	return b.String()
}
