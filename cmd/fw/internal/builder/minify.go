package builder

import (
	"fmt"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// minifyScript returns a whitespace-, syntax- and identifier-minified copy of
// the classic (non-module) script src, using esbuild's Go API. Leading
// line comments are kept as one block comment, so the BSD notice that
// ships with Go's wasm_exec.js survives minification.
//
// The output is ASCII-only, so it is correct under any Content-Type charset.
// Top-level names in a classic script are not renamed by the transform API,
// which keeps globals such as Go and the Wasm bridge intact.
func minifyScript(name string, src []byte) ([]byte, error) {
	header, body := splitLeadingLineComments(string(src))
	res := api.Transform(body, api.TransformOptions{
		Loader:            api.LoaderJS,
		Sourcefile:        name,
		Target:            api.ES2020,
		Charset:           api.CharsetASCII,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		LegalComments:     api.LegalCommentsNone,
	})
	if len(res.Errors) > 0 {
		return nil, fmt.Errorf("minify %s: %s", name, res.Errors[0].Text)
	}
	var out strings.Builder
	if header != "" {
		out.WriteString("/*! ")
		out.WriteString(strings.ReplaceAll(header, "*/", "* /"))
		out.WriteString(" */\n")
	}
	out.Write(res.Code)
	return []byte(out.String()), nil
}

// splitLeadingLineComments separates the run of // comment lines at the top of
// src from the rest of the script. The comment text is joined with spaces.
func splitLeadingLineComments(src string) (string, string) {
	var comments []string
	rest := src
	for {
		trimmed := strings.TrimLeft(rest, " \t\r\n")
		if !strings.HasPrefix(trimmed, "//") {
			break
		}
		line, after, _ := strings.Cut(trimmed, "\n")
		comments = append(comments, strings.TrimSpace(strings.TrimPrefix(line, "//")))
		rest = after
	}
	return strings.Join(comments, " "), rest
}
