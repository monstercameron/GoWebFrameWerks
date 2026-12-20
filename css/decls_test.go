package css_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// declsPanic returns the FW-* code Decls panics with, or "" when it does not panic.
func declsPanic(t *testing.T, list string) (code errcode.Code) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("Decls(%q) panicked with non-error %v", list, r)
		}
		c, ok := errcode.CodeOf(err)
		if !ok {
			t.Fatalf("Decls(%q) panic %v has no FW-* code", list, err)
		}
		code = c
	}()
	css.Decls(list)
	return ""
}

func TestDeclsMatchesRawDecl(t *testing.T) {
	got := css.Style(css.Decls("display: grid; gap: var(--s3); --x: 4px;"), css.Hover(css.Decls("opacity: .8")))
	want := css.Style(
		css.RawDecl("display", "grid"), css.RawDecl("gap", "var(--s3)"), css.RawDecl("--x", "4px"),
		css.Hover(css.RawDecl("opacity", ".8")))
	if got.ClassName() != want.ClassName() {
		t.Fatalf("class got %s, want %s", got.ClassName(), want.ClassName())
	}
	if g, w := got.StyleEntries(), want.StyleEntries(); len(g) != len(w) || g[0].CSS != w[0].CSS {
		t.Fatalf("entries got %v, want %v", g, w)
	}
}

func TestDeclsAccepts(t *testing.T) {
	for _, tc := range []struct{ name, in string }{
		{"single", "color: red"},
		{"trailing semicolon", "color: red;"},
		{"empty segments", ";; color: red ;; margin: 0 ;"},
		{"tabs and newlines", "color:\tred;\n\tmargin :0"},
		{"custom property", "--Brand_1: #fff"},
		{"vendor", "-webkit-font-smoothing: antialiased"},
		{"function value", "background: linear-gradient(to bottom, red, blue) center / 100% 8px no-repeat"},
		{"quoted value", `content: "a:b"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if code := declsPanic(t, tc.in); code != "" {
				t.Fatalf("Decls(%q) panicked with %s, want success", tc.in, code)
			}
		})
	}
}

func TestDeclsRejects(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		want     errcode.Code
	}{
		{"empty", "", errcode.CSSBadDecl},
		{"only separators", " ; ;", errcode.CSSBadDecl},
		{"no colon", "color red", errcode.CSSBadDecl},
		{"no value", "color:", errcode.CSSBadDecl},
		{"no property", ": red", errcode.CSSBadDecl},
		{"unknown property", "colour: red", errcode.CSSBadDecl},
		{"uppercase property", "COLOR: red", errcode.CSSBadDecl},
		{"bad custom property", "--: red", errcode.CSSBadDecl},
		{"custom property with space", "--a b: red", errcode.CSSBadDecl},
		{"property injection", "color: red}body{display:none", errcode.SecRawCSSEscape},
		{"property with brace", "x}{y: 1", errcode.CSSBadDecl},
		{"close style in value", "color: red</style><script>alert(1)</script>", errcode.SecRawCSSEscape},
		{"close style upper", "color: </STYLE>", errcode.SecRawCSSEscape},
		{"brace in value", "color: red } body { display: none", errcode.SecRawCSSEscape},
		{"semicolon brace", "color: red;} body{display:none", errcode.CSSBadDecl},
		{"url javascript", "background: url(javascript:alert(1))", errcode.SecRawCSSEscape},
		{"url remote", "background: URL(https://evil.example/a.png)", errcode.SecRawCSSEscape},
		{"image-set", "background: image-set(url(a.png) 1x)", errcode.SecRawCSSEscape},
		{"expression", "width: expression(alert(1))", errcode.SecRawCSSEscape},
		{"backslash escape", `background: u\72l(x)`, errcode.SecRawCSSEscape},
		{"comment", "color: red /* x */", errcode.SecRawCSSEscape},
		{"unbalanced paren", "width: calc(1px + 2px", errcode.SecRawCSSEscape},
		{"unbalanced quote", `content: "x`, errcode.SecRawCSSEscape},
		{"nul byte", "color: re\x00d", errcode.SecRawCSSEscape},
		{"semicolon in string splits", `content: ";"`, errcode.SecRawCSSEscape},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := declsPanic(t, tc.in); got != tc.want {
				t.Fatalf("Decls(%q) panic code got %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestDeclsLastWins(t *testing.T) {
	got := css.Style(css.Decls("color: red; color: blue")).ClassName()
	want := css.Style(css.Decls("color: blue")).ClassName()
	if got != want {
		t.Fatalf("class got %s, want %s", got, want)
	}
}

func TestDeclsPanicMessageIsBounded(t *testing.T) {
	defer func() {
		msg := recover().(error).Error()
		if strings.ContainsAny(msg, "\n\x00") || len(msg) > 200 {
			t.Fatalf("panic message not sanitised: %q", msg)
		}
	}()
	css.Decls(strings.Repeat("x\n", 500) + ": 1")
}

func TestDeclsAllocs(t *testing.T) {
	n := testing.AllocsPerRun(100, func() { _ = css.Decls("display: grid; gap: var(--s3); color: red") })
	if n > 2 {
		t.Fatalf("Decls allocs got %v, want at most 2 (the decl slice and the returned rule)", n)
	}
}

func TestKnownPropsTableIsSortedViaBehavior(t *testing.T) {
	// Every property in a sample spread across the alphabet must be found;
	// a mis-sorted table would make binary search miss some of them.
	props := []string{"accent-color", "align-items", "background", "border-radius", "color", "display", "flex", "gap", "grid-template-columns", "height", "inset", "justify-content", "margin", "opacity", "padding", "position", "text-align", "transition", "user-select", "width", "z-index", "-webkit-line-clamp", "-moz-osx-font-smoothing"}
	if !sort.StringsAreSorted(props[:len(props)-3]) {
		t.Fatal("test sample not sorted")
	}
	for _, p := range props {
		if code := declsPanic(t, p+": inherit"); code != "" {
			t.Errorf("property %q rejected with %s", p, code)
		}
	}
}
