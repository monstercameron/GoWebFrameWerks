//go:build !js || !wasm

package app_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

var bugfixSec3Hostile = []struct {
	name string
	val  string
}{
	{"style close", "a</style><script>x</script>"},
	{"style close upper spaced", "a</STYLE >b"},
	{"script close", "a</script>b"},
	{"html comment", "a<!--b"},
	{"cdata close", "a]]>b"},
	{"trailing backslash", "a\\"},
	{"semicolon", "a;color:red"},
	{"close brace", "a}b"},
	{"open brace", "a{b"},
	{"url javascript", "url(javascript:alert(1))"},
	{"newline", "a\nb"},
	{"nul", "a\x00b"},
	{"lt only", "a<b"},
	{"slash after lt", "a</b"},
}

func bugfixSec3Render(t *testing.T, val string) (res app.RenderResult, rendered bool, rejected error) {
	t.Helper()
	sig := rx.New(val)
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(css.BindProp("--fw-x", sig.Get), h.T("ok"))
	})
	a := app.New(mux, app.WithBuildHash("sec3-cssvar"))
	defer func() {
		if r := recover(); r != nil {
			err, ok := r.(error)
			if !ok {
				t.Fatalf("panic value %T %v, want coded error", r, r)
			}
			rejected = err
		}
	}()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	out, err := a.RenderToString(context.Background(), req)
	if err != nil {
		return app.RenderResult{}, false, err
	}
	return out, true, nil
}

func bugfixSec3StyleText(html string) string {
	var b strings.Builder
	lower := strings.ToLower(html)
	for i := 0; ; {
		s := strings.Index(lower[i:], "<style")
		if s < 0 {
			break
		}
		s += i
		open := strings.IndexByte(lower[s:], '>')
		if open < 0 {
			break
		}
		start := s + open + 1
		end := strings.Index(lower[start:], "</")
		if end < 0 {
			b.WriteString(html[start:])
			break
		}
		b.WriteString(html[start : start+end])
		i = start + end
		// A '</' that is not the style terminator would be a breakout.
		if !strings.HasPrefix(lower[i:], "</style") {
			b.WriteString(html[i:])
			break
		}
		i += len("</style")
	}
	return b.String()
}

func TestBugfixSec3SSRHostileBindPropValues(t *testing.T) {
	for _, tc := range bugfixSec3Hostile {
		t.Run(tc.name, func(t *testing.T) {
			res, rendered, rejected := bugfixSec3Render(t, tc.val)
			validateErr := css.ValidateCSSValue(tc.val)
			if validateErr != nil {
				if rendered {
					t.Fatalf("validator rejects %q but SSR rendered it", tc.val)
				}
				if code, ok := errcode.CodeOf(rejected); !ok || code != errcode.SecRawCSSEscape {
					t.Fatalf("rejection %v got code %q (ok=%v), want %s", rejected, code, ok, errcode.SecRawCSSEscape)
				}
				return
			}
			if !rendered {
				t.Fatalf("validator accepts %q but SSR failed: %v", tc.val, rejected)
			}
			styleText := bugfixSec3StyleText(res.HTML) + res.CSS
			lower := strings.ToLower(styleText)
			if strings.Contains(lower, "</style") || strings.Contains(lower, "</script") {
				t.Errorf("style text contains unescaped closing tag: %q", styleText)
			}
			if strings.Contains(res.CSS, `<\\/`) {
				t.Errorf("CSS %q escaped more than once", res.CSS)
			}
			if got, want := strings.Count(res.CSS, `<\/`), strings.Count(tc.val, "</"); got != want {
				t.Errorf("escaped </ count got %d, want %d (CSS %q)", got, want, res.CSS)
			}
			if strings.Contains(string(res.BootJSON), "</") {
				t.Errorf("boot JSON contains raw '</': %q", res.BootJSON)
			}
		})
	}
}

func TestBugfixSec3HydrateRoundTripBindProp(t *testing.T) {
	for _, val := range []string{"a</b", "a</script>b", "a<!--b", "10px"} {
		t.Run(val, func(t *testing.T) {
			if err := css.ValidateCSSValue(val); err != nil {
				t.Fatalf("validator rejects %q: %v", val, err)
			}
			sig := rx.New(val)
			mux := router.New()
			mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
				return h.Div(h.Attr("data-testid", "v"), css.BindProp("--fw-x", sig.Get), h.T("ok"))
			})
			a := app.New(mux, app.WithBuildHash("sec3-hydrate"))
			env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/"))
			dom := env.HydrateSSR("/")
			_ = dom
			env.AssertNoLeaks()
		})
	}
}

func TestBugfixSec3HydrateRoundTripBindPropRejectsCDATAEnd(t *testing.T) {
	if err := css.ValidateCSSValue("a]]>b"); err == nil {
		t.Fatal("ValidateCSSValue accepted a]]>b, want an error")
	}
}
