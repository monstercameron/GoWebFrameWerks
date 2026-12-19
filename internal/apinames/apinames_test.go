//go:build !js || !wasm

package apinames

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// packages lists the directories, relative to the module root, whose exported
// surface must follow docs/api-naming.md.
var packages = []string{
	"rx", "h", "css", "css/tw", "router", "app", "rpc", "parallel", "sanitize",
	"head", "a11y", "validate", "anim", "i18n", "flags", "virtual", "testkit",
	"auth", "column", "content", "db", "devtools", "fwerr", "fwlog", "replay", "rpc/grpcws", "sim",
	"web/cache", "web/crypto", "web/device", "web/graphics", "web/interop", "web/intl", "web/locks", "web/media",
	"web/observers", "web/push", "web/pwa", "web/realtime", "web/scheduler", "web/storage", "web/storage/idb",
	"web/storage/idb/idbjson", "web/storage/idb/sync", "web/vitals", "web/workers",
}

// exceptions lists symbols that break a rule, with the rule each is exempt
// from. Most cannot be renamed or re-shaped without a breaking change and are
// to be fixed in the next major version; the rest state why the rule does not
// fit. The list may only shrink: a new symbol follows the rules, and an old
// one is fixed by giving it a conforming twin and marking it Deprecated
// (deprecated symbols are not checked).
var exceptions = map[string]string{}

// reactive holds, per package, the receiver types that have at least one
// method taking the track. Rule R7 applies to those only: a plain key-value
// type keeps the standard library spelling Get(key).
var reactive = map[string]map[string]bool{}

type violation struct{ rule, sym, detail string }

func TestExportedNamesFollowScheme(t *testing.T) {
	root := filepath.Join("..", "..")
	var got []violation
	seenException := map[string]bool{}
	for _, pkg := range packages {
		for _, v := range checkPackage(t, root, pkg) {
			if exceptions[v.sym] == v.rule {
				seenException[v.sym] = true
				continue
			}
			got = append(got, v)
		}
	}
	sort.Slice(got, func(i, j int) bool { return got[i].sym+got[i].rule < got[j].sym+got[j].rule })
	for _, v := range got {
		t.Errorf("%s breaks rule %s of docs/api-naming.md: %s", v.sym, v.rule, v.detail)
	}
	for sym, rule := range exceptions {
		if !seenException[sym] {
			t.Errorf("exception %s (%s) no longer breaks its rule: remove it from the list", sym, rule)
		}
	}
}

func checkPackage(t *testing.T, root, pkg string) []violation {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(pkg))
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	fset := token.NewFileSet()
	seen := map[string]bool{}
	var out []violation
	var decls []*ast.FuncDecl
	reactive[pkg] = map[string]bool{}
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if experimental(raw) {
			continue
		}
		f, err := parser.ParseFile(fset, name, raw, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, d := range f.Decls {
			if gd, ok := d.(*ast.GenDecl); ok {
				decls = append(decls, interfaceMethods(pkg, gd, seen)...)
				continue
			}
			fn, ok := d.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() {
				continue
			}
			if fn.Doc != nil && strings.Contains(fn.Doc.Text(), "Deprecated:") {
				continue
			}
			recv := ""
			if fn.Recv != nil && len(fn.Recv.List) > 0 {
				recv = baseType(src(fset, fn.Recv.List[0].Type))
				if !ast.IsExported(recv) {
					continue
				}
			}
			sym := pkg + "." + fn.Name.Name
			if recv != "" {
				sym = pkg + ".(" + recv + ")." + fn.Name.Name
			}
			if seen[sym] {
				continue // the same symbol in a second build-tagged file
			}
			seen[sym] = true
			decls = append(decls, fn)
			if recv != "" {
				for _, p := range fn.Type.Params.List {
					if ts := src(fset, p.Type); ts == "*rx.Track" || ts == "*Track" {
						reactive[pkg][recv] = true
					}
				}
			}
		}
	}
	for _, fn := range decls {
		recv := ""
		if fn.Recv != nil && len(fn.Recv.List) > 0 {
			recv = baseType(src(fset, fn.Recv.List[0].Type))
		}
		sym := pkg + "." + fn.Name.Name
		if recv != "" {
			sym = pkg + ".(" + recv + ")." + fn.Name.Name
		}
		for _, v := range checkFunc(fset, pkg, recv, fn) {
			out = append(out, violation{v.rule, sym, v.detail})
		}
	}
	return out
}

// interfaceMethods returns the exported methods of the exported interfaces
// declared in gd, each as a FuncDecl whose receiver is the interface, so the
// same rules cover what an implementation has to spell.
func interfaceMethods(pkg string, gd *ast.GenDecl, seen map[string]bool) []*ast.FuncDecl {
	var out []*ast.FuncDecl
	for _, spec := range gd.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok || !ts.Name.IsExported() {
			continue
		}
		it, ok := ts.Type.(*ast.InterfaceType)
		if !ok || it.Methods == nil {
			continue
		}
		for _, m := range it.Methods.List {
			ft, ok := m.Type.(*ast.FuncType)
			if !ok || len(m.Names) == 0 || !m.Names[0].IsExported() {
				continue
			}
			sym := pkg + ".(" + ts.Name.Name + ")." + m.Names[0].Name
			if seen[sym] {
				continue
			}
			seen[sym] = true
			out = append(out, &ast.FuncDecl{
				Recv: &ast.FieldList{List: []*ast.Field{{Type: ts.Name}}},
				Name: m.Names[0],
				Type: ft,
			})
		}
	}
	return out
}

func checkFunc(fset *token.FileSet, pkg, recv string, fn *ast.FuncDecl) []violation {
	var out []violation
	add := func(rule, detail string) { out = append(out, violation{rule: rule, detail: detail}) }
	name := fn.Name.Name
	var params []string
	var pnames []string
	for _, f := range fn.Type.Params.List {
		ts := src(fset, f.Type)
		n := len(f.Names)
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			params = append(params, ts)
			if i < len(f.Names) {
				pnames = append(pnames, f.Names[i].Name)
			} else {
				pnames = append(pnames, "")
			}
		}
	}
	var results []string
	if fn.Type.Results != nil {
		for _, f := range fn.Type.Results.List {
			n := len(f.Names)
			if n == 0 {
				n = 1
			}
			for i := 0; i < n; i++ {
				results = append(results, src(fset, f.Type))
			}
		}
	}
	isTrack := func(s string) bool { return s == "*rx.Track" || s == "*Track" }
	trackAt := -1
	for i, p := range params {
		if p == "context.Context" && i != 0 {
			add("R1", "context.Context must be the first parameter")
		}
		if isTrack(p) {
			trackAt = i
			if i != 0 && !(i == 1 && params[0] == "context.Context") {
				add("R2", "the *rx.Track must be the first parameter (second after a context)")
			}
		}
		if strings.HasPrefix(p, "rx.Read[") || strings.HasPrefix(p, "Read[") {
			add("R5", "reactive sources are accepted as rx.Getter, not rx.Read")
		}
	}
	handle := func(s string) bool {
		s = strings.TrimPrefix(strings.TrimPrefix(s, "*"), "rx.")
		for _, p := range []string{"Getter[", "Read[", "Signal[", "Memo["} {
			if strings.HasPrefix(s, p) {
				return true
			}
		}
		return false
	}
	predicate := hasWordPrefix(name, "Is") || hasWordPrefix(name, "Has") || hasWordPrefix(name, "Can")
	if predicate && len(results) == 1 && handle(results[0]) {
		add("R3", "Is/Has/Can names return bool; a name that returns a reactive handle has no such prefix")
	}
	if recv != "" && trackAt == 0 && len(results) == 1 && results[0] == "bool" && !predicate {
		add("R4", "a tracked read that returns bool is named Is…, Has… or Can…")
	}
	if hasWordPrefix(name, "Get") {
		add("R6", "no Get prefix: the tracked read of a value is Get(t), a named read is Name(t)")
	}
	if recv != "" && name == "Get" && trackAt != 0 && reactive[pkg][recv] {
		add("R7", "Get on a reactive type is the tracked read and takes the *rx.Track first")
	}
	// A function that takes the track is a reactive source, not a callback.
	source := func(p string) bool {
		return strings.HasPrefix(p, "func(t *Track") || strings.HasPrefix(p, "func(t *rx.Track") ||
			strings.HasPrefix(p, "func(*Track") || strings.HasPrefix(p, "func(*rx.Track")
	}
	for i, p := range params[:max(len(params)-1, 0)] {
		if !strings.HasPrefix(p, "func(") || source(p) {
			continue
		}
		for _, q := range params[i+1:] {
			if !strings.HasPrefix(q, "func(") && !strings.HasPrefix(q, "...") {
				add("R8", "callbacks come after plain values and before variadic options")
				break
			}
		}
		break
	}
	if n := len(params); n > 0 && strings.HasPrefix(params[n-1], "...") && strings.HasSuffix(params[n-1], "Option") && pnames[n-1] != "opts" {
		add("R9", "a variadic option parameter is named opts")
	}
	if pkg == "h" && recv == "" && strings.HasPrefix(name, "Bind") && len(results) == 1 && results[0] == "Node" {
		add("R11", "Bind… names return an Item bound to an attribute or property; a function that returns a Node is named for what it renders")
	}
	if recv != "" && len(results) == 1 && results[0] == "h.Item" && name != "Item" &&
		(strings.HasSuffix(name, "Item") || strings.HasSuffix(name, "Attrs")) {
		add("R10", "a widget part is named for the part alone (Trigger, Panel, Item), without an Item or Attrs suffix")
	}
	hasCtx := len(params) > 0 && params[0] == "context.Context"
	if recv != "" && len(results) == 1 && handle(results[0]) && !hasCtx {
		r := strings.TrimPrefix(strings.TrimPrefix(results[0], "*"), "rx.")
		switch {
		case strings.HasPrefix(r, "Signal["):
			if !strings.HasSuffix(name, "Signal") && recv != "Signal" {
				add("R13", "a method that returns the writable *rx.Signal is named …Signal and pairs with the tracked read of the same name")
			}
		case !strings.HasPrefix(name, "Bind"):
			add("R12", "a method does not return a read-only handle: take the *rx.Track and return the value (Bind… names the reactive twin of a static lookup)")
		}
	}
	if recv == "" && len(results) == 1 && name != "New" && !hasWordPrefix(name, "New") {
		r := strings.TrimPrefix(strings.TrimPrefix(results[0], "*"), "rx.")
		if strings.HasPrefix(r, "Read[") || strings.HasPrefix(r, "Signal[") || strings.HasPrefix(r, "Memo[") {
			add("R15", "a function that is not a New… constructor returns a derived value as rx.Getter, so callers pass it without .Get")
		}
	}
	if pkg == "h" && recv == "" && len(params) > 1 && params[0] == "func()" {
		add("R14", "an event helper that takes func() takes nothing else; the On… form takes the event and options")
	}
	return out
}

// experimental reports whether a file is built only under the fwexp tag. That
// tier sits outside the stable surface and uses syntax that older toolchains
// in the support window cannot parse.
func experimental(src []byte) bool {
	for _, line := range strings.SplitN(string(src), "\n", 12) {
		if strings.HasPrefix(line, "//go:build") && strings.Contains(line, "fwexp") {
			return true
		}
	}
	return false
}

// hasWordPrefix reports whether name starts with prefix followed by an
// upper-case letter, so Is matches IsOpen but not Island.
func hasWordPrefix(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) || len(name) == len(prefix) {
		return false
	}
	c := name[len(prefix)]
	return c >= 'A' && c <= 'Z'
}

func baseType(s string) string {
	s = strings.TrimLeft(s, "*")
	if i := strings.IndexByte(s, '['); i >= 0 {
		s = s[:i]
	}
	return s
}

func src(fset *token.FileSet, e ast.Expr) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, e); err != nil {
		return ""
	}
	return b.String()
}
