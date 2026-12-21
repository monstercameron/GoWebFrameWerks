package delve

import (
	"crypto/rand"
	"encoding/hex"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

// TestTarget debugs one Go test.
type TestTarget struct {
	// Pkg is the package to debug: a directory such as ./internal/cart or an
	// import path. It must be a single package, not a ... pattern.
	Pkg string `json:"pkg"`
	// Run is the -run regular expression selecting the test (go test semantics:
	// unanchored, so TestCart also matches TestCartTotal; anchor with ^TestCart$).
	Run string `json:"run,omitempty"`
}

// ReplayTarget debugs a .fwreplay.json recording by turning it into a testkit
// regression test and running that test under dlv.
type ReplayTarget struct {
	// File is the absolute path of the .fwreplay.json file.
	File string `json:"file"`
	// AppFactory is a Go expression returning the *app.App the replay runs
	// against, for example "myapp.New()" or "newApp()". The generated test is
	// skipped without it, so a replay target requires it.
	AppFactory string `json:"appFactory"`
	// Imports are extra import paths the AppFactory expression needs.
	Imports []string `json:"imports,omitempty"`
	// Pkg is an existing package directory (relative to the project) to put the
	// generated test file in, which lets AppFactory use unexported names such as
	// a package main constructor. Empty means a fresh package under .fw/debug.
	Pkg string `json:"pkg,omitempty"`
	// ID names the generated package and test (hex, up to 16 digits). Empty
	// means a random one; a launch.json target sets it so a rerun rewrites the
	// same package instead of adding another.
	ID string `json:"id,omitempty"`
}

// Target selects what to debug; exactly one field is set.
type Target struct {
	Test   *TestTarget   `json:"test,omitempty"`
	Replay *ReplayTarget `json:"replay,omitempty"`
}

// ReplayOptions are the inputs of the replay test generator.
type ReplayOptions struct {
	PackageName string
	TestName    string
	AppFactory  string
	Imports     []string
}

// ReplayRenderer renders the Go source of a testkit regression test from the
// bytes of a .fwreplay.json file. The MCP package supplies the generator that
// fw_replay_to_test uses, so a debugged replay and an exported test agree.
type ReplayRenderer func(raw []byte, opts ReplayOptions) (string, error)

// Plan is a Target made concrete: the dlv arguments and the files to remove
// afterwards.
type Plan struct {
	// Description is a one-line label for listings.
	Description string
	// Subcommand is the dlv subcommand and package, for example ["test", "./pkg"].
	Subcommand []string
	// ProgramArgs are the test binary flags.
	ProgramArgs []string
	// Pkg is the package directory relative to the project, slash-separated.
	Pkg string
	// Run is the exact -run expression of the test.
	Run string
	// Generated is the absolute path of the generated test file, if any.
	Generated string
	// Cleanup removes generated files; it is safe to call more than once.
	Cleanup []func()
}

// Prepare validates the target and, for a replay, writes the generated test
// into projectDir. With keep set the generated files outlive the plan (for a
// launch.json that points at them); otherwise Cleanup removes them.
func (t Target) Prepare(projectDir string, render ReplayRenderer, keep bool) (*Plan, error) {
	switch {
	case t.Test != nil && t.Replay != nil:
		return nil, errorf(CodeTarget, nil, "give exactly one target: test or replay, not both")
	case t.Test != nil:
		return t.Test.prepare()
	case t.Replay != nil:
		return t.Replay.prepare(projectDir, render, keep)
	}
	return nil, errorf(CodeTarget, nil, "a debug target is required: {test:{pkg,run}} or {replay:{file,appFactory}}")
}

func badArg(s string) bool {
	return strings.HasPrefix(s, "-") || strings.ContainsAny(s, "\x00\r\n")
}

func (t *TestTarget) prepare() (*Plan, error) {
	pkg := strings.TrimSpace(t.Pkg)
	switch {
	case pkg == "":
		return nil, errorf(CodeTarget, nil, "test target needs pkg, for example ./internal/cart")
	case badArg(pkg):
		return nil, errorf(CodeTarget, nil, "invalid test package %q", pkg)
	case strings.Contains(pkg, "..."):
		return nil, errorf(CodeTarget, nil, "test package %q is a pattern; debug one package at a time", pkg)
	case badArg(t.Run):
		return nil, errorf(CodeTarget, nil, "invalid -run value %q", t.Run)
	}
	p := &Plan{
		Description: "test " + pkg,
		Subcommand:  []string{"test", pkg},
		Pkg:         strings.TrimPrefix(filepath.ToSlash(pkg), "./"),
		Run:         t.Run,
	}
	if t.Run != "" {
		p.Description += " -run " + t.Run
		p.ProgramArgs = []string{"-test.run=" + t.Run}
	}
	return p, nil
}

// replayTestName is the test function the generator emits for id.
func replayTestName(id string) string { return "TestFWDebugReplay" + strings.ToUpper(id) }

func newID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (r *ReplayTarget) prepare(projectDir string, render ReplayRenderer, keep bool) (*Plan, error) {
	if render == nil {
		return nil, errorf(CodeTarget, nil, "no replay renderer is configured")
	}
	if strings.TrimSpace(r.File) == "" {
		return nil, errorf(CodeTarget, nil, "replay target needs file, a path to a .fwreplay.json")
	}
	if strings.TrimSpace(r.AppFactory) == "" {
		return nil, errorf(CodeTarget, nil, "replay target needs appFactory, a Go expression returning the *app.App the replay runs against (for example myapp.New() or newApp()); without it the generated test only skips")
	}
	if strings.ContainsAny(r.AppFactory, "\r\n") {
		return nil, errorf(CodeTarget, nil, "appFactory must be a single-line Go expression")
	}
	for _, imp := range r.Imports {
		if imp == "" || strings.ContainsAny(imp, "\"`\\\r\n\x00 ") {
			return nil, errorf(CodeTarget, nil, "invalid import path %q", imp)
		}
	}
	raw, err := os.ReadFile(r.File)
	if err != nil {
		return nil, errorf(CodeTarget, err, "read replay file: %v", err)
	}

	id := r.ID
	if id == "" {
		id = newID()
	} else if len(id) > 16 || strings.Trim(id, "0123456789abcdefABCDEF") != "" {
		return nil, errorf(CodeTarget, nil, "invalid replay id %q: want up to 16 hex digits", id)
	}
	testName := replayTestName(id)
	var dir, rel, pkgName, file string
	if r.Pkg == "" {
		rel = ".fw/debug/replay-" + id
		dir = filepath.Join(projectDir, filepath.FromSlash(rel))
		pkgName = "replay"
		file = "replay_test.go"
	} else {
		clean := filepath.ToSlash(filepath.Clean(r.Pkg))
		if filepath.IsAbs(r.Pkg) || clean == ".." || strings.HasPrefix(clean, "../") || badArg(clean) {
			return nil, errorf(CodeTarget, nil, "replay pkg %q must be a directory inside the project", r.Pkg)
		}
		rel = clean
		dir = filepath.Join(projectDir, filepath.FromSlash(rel))
		pkgName = packageClause(dir)
		file = "fwdebug_replay_" + id + "_test.go"
	}
	src, err := render(raw, ReplayOptions{PackageName: pkgName, TestName: testName, AppFactory: r.AppFactory, Imports: r.Imports})
	if err != nil {
		return nil, errorf(CodeTarget, err, "generate the replay test: %v", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, errorf(CodeTarget, err, "create %s: %v", dir, err)
	}
	path := filepath.Join(dir, file)
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		return nil, errorf(CodeTarget, err, "write %s: %v", path, err)
	}
	p := &Plan{
		Description: "replay " + filepath.Base(r.File),
		Subcommand:  []string{"test", "./" + rel},
		ProgramArgs: []string{"-test.run=^" + testName + "$"},
		Pkg:         rel,
		Run:         "^" + testName + "$",
		Generated:   path,
	}
	if !keep {
		fresh := r.Pkg == ""
		p.Cleanup = []func(){func() {
			_ = os.Remove(path)
			if fresh {
				_ = os.Remove(dir)
				// Empty parents (.fw/debug, .fw) go too; Remove fails on a non-empty one.
				_ = os.Remove(filepath.Dir(dir))
				_ = os.Remove(filepath.Dir(filepath.Dir(dir)))
			}
		}}
	}
	return p, nil
}

// packageClause returns the package name used by the Go files of dir, or
// "main" when it has none. Non-test files win, so the generated test joins the
// package under test and can use its unexported names.
func packageClause(dir string) string {
	for _, tests := range []bool{false, true} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			break
		}
		for _, e := range entries {
			n := e.Name()
			if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") != tests {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, n), nil, parser.PackageClauseOnly)
			if err == nil && f.Name != nil {
				return f.Name.Name
			}
		}
	}
	return "main"
}
