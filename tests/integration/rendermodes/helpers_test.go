//go:build !js || !wasm

package rendermodes

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/app"
)

type htmlTag struct {
	name      string
	attrs     map[string]string
	rawAttrs  string
	body      string
	selfClose bool
}

func (tag htmlTag) attr(key string) (string, bool) {
	v, ok := tag.attrs[strings.ToLower(key)]
	return v, ok
}

// extractTags scans rawHTML and returns all opening tags matching tagName
// (case-insensitive), skipping HTML comments and preserving RAWTEXT bodies
// for script and style elements.
func extractTags(rawHTML, tagName string) []htmlTag {
	want := strings.ToLower(tagName)
	var out []htmlTag
	n := len(rawHTML)
	for i := 0; i < n; {
		lt := strings.IndexByte(rawHTML[i:], '<')
		if lt < 0 {
			break
		}
		pos := i + lt
		if strings.HasPrefix(rawHTML[pos:], "<!--") {
			end := strings.Index(rawHTML[pos+4:], "-->")
			if end < 0 {
				break
			}
			i = pos + 4 + end + 3
			continue
		}
		if pos+1 >= n {
			break
		}
		next := rawHTML[pos+1]
		if next == '/' || next == '!' || next == '?' {
			gt := findTagEnd(rawHTML, pos+2)
			if gt < 0 {
				break
			}
			i = gt + 1
			continue
		}
		gt := findTagEnd(rawHTML, pos+1)
		if gt < 0 {
			break
		}
		content := rawHTML[pos+1 : gt]
		name, rawAttrs, attrs, selfClose := parseOpenTag(content)
		i = gt + 1

		var body string
		if !selfClose && (name == "script" || name == "style" || name == "title" || name == "template") {
			closeIdx := findClosingTag(rawHTML, i, name)
			if closeIdx >= 0 {
				body = rawHTML[i:closeIdx]
				closeEnd := findTagEnd(rawHTML, closeIdx+2)
				if closeEnd >= 0 {
					i = closeEnd + 1
				} else {
					i = n
				}
			}
		}

		if name == want {
			out = append(out, htmlTag{
				name:      name,
				attrs:     attrs,
				rawAttrs:  rawAttrs,
				body:      body,
				selfClose: selfClose,
			})
		}
	}
	return out
}

// extractAllTags returns every opening HTML tag (skipping comments and RAWTEXT
// contents inside script/style).
func extractAllTags(rawHTML string) []htmlTag {
	var out []htmlTag
	n := len(rawHTML)
	for i := 0; i < n; {
		lt := strings.IndexByte(rawHTML[i:], '<')
		if lt < 0 {
			break
		}
		pos := i + lt
		if strings.HasPrefix(rawHTML[pos:], "<!--") {
			end := strings.Index(rawHTML[pos+4:], "-->")
			if end < 0 {
				break
			}
			i = pos + 4 + end + 3
			continue
		}
		if pos+1 >= n {
			break
		}
		next := rawHTML[pos+1]
		if next == '/' || next == '!' || next == '?' {
			gt := findTagEnd(rawHTML, pos+2)
			if gt < 0 {
				break
			}
			i = gt + 1
			continue
		}
		gt := findTagEnd(rawHTML, pos+1)
		if gt < 0 {
			break
		}
		name, rawAttrs, attrs, selfClose := parseOpenTag(rawHTML[pos+1 : gt])
		out = append(out, htmlTag{
			name:      name,
			attrs:     attrs,
			rawAttrs:  rawAttrs,
			selfClose: selfClose,
		})
		i = gt + 1
		if !selfClose && (name == "script" || name == "style") {
			closeIdx := findClosingTag(rawHTML, i, name)
			if closeIdx >= 0 {
				closeEnd := findTagEnd(rawHTML, closeIdx+2)
				if closeEnd >= 0 {
					i = closeEnd + 1
				} else {
					i = n
				}
			}
		}
	}
	return out
}

func findTagEnd(s string, start int) int {
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return i
		}
	}
	return -1
}

func findClosingTag(s string, start int, lowerTag string) int {
	needle := "</" + lowerTag
	lower := strings.ToLower(s[start:])
	pos := 0
	for {
		idx := strings.Index(lower[pos:], needle)
		if idx < 0 {
			return -1
		}
		end := pos + idx + len(needle)
		if end < len(lower) && (lower[end] == '>' || isASCIIWhitespace(lower[end])) {
			return start + pos + idx
		}
		pos += idx + len(needle)
	}
}

func parseOpenTag(content string) (name, rawAttrs string, attrs map[string]string, selfClose bool) {
	n := len(content)
	i := 0
	for i < n && !isASCIIWhitespace(content[i]) && content[i] != '/' {
		i++
	}
	name = strings.ToLower(content[:i])
	rawAttrs = strings.TrimSpace(content[i:])
	attrs = make(map[string]string)

	for i < n {
		for i < n && (isASCIIWhitespace(content[i]) || content[i] == '/') {
			if content[i] == '/' && i == n-1 {
				selfClose = true
			}
			i++
		}
		if i >= n {
			break
		}
		start := i
		for i < n && !isASCIIWhitespace(content[i]) && content[i] != '=' && content[i] != '/' {
			i++
		}
		key := strings.ToLower(content[start:i])
		for i < n && isASCIIWhitespace(content[i]) {
			i++
		}
		val := ""
		if i < n && content[i] == '=' {
			i++
			for i < n && isASCIIWhitespace(content[i]) {
				i++
			}
			if i < n && (content[i] == '"' || content[i] == '\'') {
				q := content[i]
				i++
				vs := i
				for i < n && content[i] != q {
					i++
				}
				val = content[vs:i]
				if i < n {
					i++
				}
			} else {
				vs := i
				for i < n && !isASCIIWhitespace(content[i]) && content[i] != '/' {
					i++
				}
				val = content[vs:i]
			}
		}
		if key != "" {
			attrs[key] = val
		}
	}
	return name, rawAttrs, attrs, selfClose
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func parseCSPDirectives(csp string) map[string][]string {
	out := make(map[string][]string)
	for _, part := range strings.Split(csp, ";") {
		fields := strings.Fields(part)
		if len(fields) == 0 {
			continue
		}
		name := strings.ToLower(fields[0])
		out[name] = fields[1:]
	}
	return out
}

func containsToken(tokens []string, want string) bool {
	for _, tok := range tokens {
		if tok == want {
			return true
		}
	}
	return false
}

func isDataBlockScript(tag htmlTag) bool {
	typ, ok := tag.attr("type")
	if !ok {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(typ), "application/json")
}

// assertStrictCSPScriptsAndStyles verifies CSP directives and confirms every
// executable inline <script> and every <style> element carries the expected
// CSP nonce, while external scripts remain same-origin and no inline on*
// event handler attributes appear in the HTML.
func assertStrictCSPScriptsAndStyles(t *testing.T, csp, htmlDoc, wantNonce string) {
	t.Helper()
	dirs := parseCSPDirectives(csp)

	for _, req := range []struct {
		dir   string
		token string
	}{
		{"default-src", "'self'"},
		{"script-src", "'self'"},
		{"script-src", "'wasm-unsafe-eval'"},
		{"style-src", "'self'"},
		{"worker-src", "'self'"},
		{"object-src", "'none'"},
		{"base-uri", "'none'"},
		{"frame-ancestors", "'none'"},
	} {
		if !containsToken(dirs[req.dir], req.token) {
			t.Errorf("CSP %q missing %s %s", csp, req.dir, req.token)
		}
	}

	if wantNonce != "" {
		wantTok := "'nonce-" + wantNonce + "'"
		if !containsToken(dirs["script-src"], wantTok) {
			t.Errorf("CSP script-src = %v, want token %q", dirs["script-src"], wantTok)
		}
		if !containsToken(dirs["style-src"], wantTok) {
			t.Errorf("CSP style-src = %v, want token %q", dirs["style-src"], wantTok)
		}
	} else {
		for _, tok := range dirs["script-src"] {
			if strings.HasPrefix(tok, "'nonce-") {
				t.Errorf("CSP script-src = %v, want no nonce token", dirs["script-src"])
			}
		}
		for _, tok := range dirs["style-src"] {
			if strings.HasPrefix(tok, "'nonce-") {
				t.Errorf("CSP style-src = %v, want no nonce token", dirs["style-src"])
			}
		}
	}

	scripts := extractTags(htmlDoc, "script")
	for idx, sc := range scripts {
		if isDataBlockScript(sc) {
			continue
		}
		src, hasSrc := sc.attr("src")
		if hasSrc {
			if !strings.HasPrefix(src, "/_fw/assets/") {
				t.Errorf("script[%d] src = %q, want same-origin /_fw/assets/ prefix", idx, src)
			}
			continue
		}
		gotNonce, hasNonce := sc.attr("nonce")
		if wantNonce == "" {
			if hasNonce {
				t.Errorf("script[%d] has unexpected nonce %q when nonce is empty", idx, gotNonce)
			}
			continue
		}
		if !hasNonce || gotNonce != wantNonce {
			t.Errorf("inline script[%d] nonce = %q (present=%v), want %q", idx, gotNonce, hasNonce, wantNonce)
		}
	}

	styles := extractTags(htmlDoc, "style")
	for idx, st := range styles {
		gotNonce, hasNonce := st.attr("nonce")
		if wantNonce == "" {
			if hasNonce {
				t.Errorf("style[%d] has unexpected nonce %q when nonce is empty", idx, gotNonce)
			}
			continue
		}
		if !hasNonce || gotNonce != wantNonce {
			t.Errorf("style[%d] nonce = %q (present=%v), want %q", idx, gotNonce, hasNonce, wantNonce)
		}
	}

	for _, tag := range extractAllTags(htmlDoc) {
		for attrName := range tag.attrs {
			if strings.HasPrefix(attrName, "on") && len(attrName) > 2 {
				t.Errorf("tag <%s> contains blocked inline event handler attribute %q", tag.name, attrName)
			}
		}
	}
}

func sha256SRI(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}

type manifestFixture struct {
	fsys      fstest.MapFS
	buildHash string
	wasm      string
	wasmExec  string
	loader    string
	sri       map[string]string
}

func newManifestAssets(t *testing.T, ssrMode string, preWasmSwap *bool) manifestFixture {
	t.Helper()
	wasmName := "app.deadbeef.wasm"
	wasmExecName := "wasm_exec.cafebabe.js"
	loaderName := "loader.01234567.js"

	wasmBytes := []byte("\x00asm\x01\x00\x00\x00")
	wasmExecBytes := []byte("// fake wasm_exec")
	loaderBytes := []byte("// fake loader")

	sri := map[string]string{
		wasmName:     sha256SRI(wasmBytes),
		wasmExecName: sha256SRI(wasmExecBytes),
		loaderName:   sha256SRI(loaderBytes),
	}

	type mfFeatures struct {
		SSRMode           string `json:"ssrMode,omitempty"`
		PreWasmStreamSwap *bool  `json:"preWasmStreamSwap,omitempty"`
	}
	type mfAssets struct {
		Wasm     string `json:"wasm"`
		WasmExec string `json:"wasmExec"`
		Loader   string `json:"loader"`
	}
	manifest := struct {
		BuildHash string            `json:"buildHash"`
		Features  mfFeatures        `json:"features"`
		Assets    mfAssets          `json:"assets"`
		SRI       map[string]string `json:"sri"`
	}{
		BuildHash: "build-deadbeef",
		Features: mfFeatures{
			SSRMode:           ssrMode,
			PreWasmStreamSwap: preWasmSwap,
		},
		Assets: mfAssets{
			Wasm:     wasmName,
			WasmExec: wasmExecName,
			Loader:   loaderName,
		},
		SRI: sri,
	}

	rawManifest, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}

	fsys := fstest.MapFS{
		"fw-manifest.json": &fstest.MapFile{Data: rawManifest},
		wasmName:           &fstest.MapFile{Data: wasmBytes},
		wasmExecName:       &fstest.MapFile{Data: wasmExecBytes},
		loaderName:         &fstest.MapFile{Data: loaderBytes},
	}

	return manifestFixture{
		fsys:      fsys,
		buildHash: manifest.BuildHash,
		wasm:      wasmName,
		wasmExec:  wasmExecName,
		loader:    loaderName,
		sri:       sri,
	}
}

func fixedNonce(nonce string) app.HandlerOption {
	return app.WithCSPNonce(func(*http.Request) string { return nonce })
}

func doGet(h http.Handler, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
