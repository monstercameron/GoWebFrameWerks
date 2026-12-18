//go:build !js || !wasm

package css_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func FuzzRawDeclAndBindProp(f *testing.F) {
	seeds := []string{
		"10px",
		"#fff",
		"1px solid #ccc",
		"red; } body { display: none",
		"red { color: blue }",
		"</style><script>alert(1)</script>",
		"</STYLE>",
		"url(javascript:alert(1))",
		"URL(https://evil.example/a.png)",
		`\u\r\l(https://evil)`,
		`u\72l(https://evil)`,
		"image-set(url(https://evil.example/a.png) 1x)",
		"expression(alert(1))",
		`"unbalanced`,
		`'unbalanced`,
		`trailing\`,
		"nul\x00byte",
		`"</style>"`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, val string) {
		err := css.ValidateCSSValue(val)
		if err != nil {
			code, ok := errcode.CodeOf(err)
			if !ok || code != errcode.SecRawCSSEscape {
				t.Fatalf("unexpected error code %q (%v) for %q", code, err, val)
			}
			return
		}

		// If ValidateCSSValue accepted val, RawDecl and BindProp must also accept it
		// and must not contain unescaped '</style' or injection delimiters.
		rule := css.RawDecl("color", val)
		s := css.Style(rule)
		for _, e := range s.StyleEntries() {
			if strings.Contains(strings.ToLower(e.CSS), "</style") {
				t.Fatalf("rendered CSS contained </style: %q", e.CSS)
			}
		}

		item := css.BindProp("--fuzz", func(_ *rx.Track) string { return val })
		_ = item.(view.DynamicCSSVarItem).Eval(nil)
	})
}
