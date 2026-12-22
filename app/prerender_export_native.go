//go:build !js || !wasm

package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/reqdep"
)

// The build-time prerender protocol between "fw export --target static --ssr"
// and the application's own server. The command starts the server with
// prerenderTokenEnv set, and Handler then answers requests that carry the token.
// Without the variable none of this is reachable.
const (
	prerenderTokenEnv     = "FW_PRERENDER"
	prerenderHeader       = "X-FW-Prerender"
	prerenderKindHeader   = "X-FW-Prerender-Kind"
	prerenderSkipHeader   = "X-FW-Prerender-Skip"
	prerenderNoteHeader   = "X-FW-Prerender-Note"
	prerenderLocaleHeader = "X-FW-Prerender-Locale"
	prerenderInfoPath     = "/_fw/prerender"
)

// The two path tails a 404 page is rendered under. A page that differs between
// them, or shows either, depends on the requested path.
const (
	notFoundProbeA = "fwnotfound-qz7x/aaaa/bbbb"
	notFoundProbeB = "fwnotfound-mk3v/cccccc/dddddd/ee"
)

type prerenderPage struct {
	Path   string `json:"path"`
	Locale string `json:"locale,omitempty"`
	// File is the output file of a 404 page.
	File string `json:"file,omitempty"`
	// Listed marks a path from WithStaticPaths, which must not answer 404.
	Listed bool `json:"listed,omitempty"`
}

type prerenderSkip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type prerenderInfo struct {
	Schema   int             `json:"schema"`
	Build    string          `json:"build"`
	Assets   []string        `json:"assets"`
	Pages    []prerenderPage `json:"pages"`
	NotFound []prerenderPage `json:"notFound"`
	Skipped  []prerenderSkip `json:"skipped"`
}

type prerenderExporter struct {
	app    *App
	cfg    *handlerConfig
	csp    compiledCSP
	assets assetRefs
	build  string
	token  string
}

// newPrerenderExporter returns nil unless the process was started by an export.
func newPrerenderExporter(a *App, cfg *handlerConfig, csp compiledCSP, assets assetRefs, build string) *prerenderExporter {
	token := os.Getenv(prerenderTokenEnv)
	if len(token) < 16 {
		return nil
	}
	return &prerenderExporter{app: a, cfg: cfg, csp: csp, assets: assets, build: build, token: token}
}

func (e *prerenderExporter) serve(w http.ResponseWriter, r *http.Request) bool {
	if e == nil || subtle.ConstantTimeCompare([]byte(r.Header.Get(prerenderHeader)), []byte(e.token)) != 1 {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path == prerenderInfoPath {
		e.serveInfo(w, r)
		return true
	}
	if r.Header.Get(prerenderKindHeader) == "notfound" {
		e.serveNotFound(w, r)
		return true
	}
	e.servePage(w, r)
	return true
}

// locales returns the app's locales with the default one first.
func (a *App) locales() []string {
	if !a.hasI18n {
		return []string{""}
	}
	def := a.i18nCfg.DefaultLocale
	if def == "" {
		def = "en"
	}
	out := []string{def}
	for _, l := range a.i18nCfg.Supported {
		if !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// staticRoutePaths turns route patterns into concrete paths. A leading {lang}
// or {locale} wildcard is filled with the supported locales. Any other wildcard
// is reported as skipped.
func staticRoutePaths(patterns, locales []string) (paths []string, skipped []prerenderSkip) {
	for _, p := range patterns {
		p = strings.TrimSuffix(p, "{$}")
		if len(p) > 1 {
			p = strings.TrimSuffix(p, "/")
		}
		if !strings.Contains(p, "{") {
			paths = append(paths, p)
			continue
		}
		first, rest, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
		if (first == "{lang}" || first == "{locale}") && locales[0] != "" && !strings.Contains(rest, "{") {
			for _, l := range locales {
				paths = append(paths, strings.TrimSuffix("/"+l+"/"+rest, "/"))
			}
			continue
		}
		skipped = append(skipped, prerenderSkip{Path: p, Reason: "dynamic route: list its paths with app.WithStaticPaths"})
	}
	return paths, skipped
}

func (e *prerenderExporter) info(ctx context.Context) (prerenderInfo, error) {
	a := e.app
	locales := a.locales()
	out := prerenderInfo{Schema: prerenderSchema, Build: e.build, Assets: e.assets.names()}
	paths, skipped := staticRoutePaths(a.mux.Patterns(), locales)
	listed := map[string]bool{}
	for _, fn := range a.staticPaths {
		more, err := fn(a.applySetup(ctx))
		if err != nil {
			return out, err
		}
		for _, p := range more {
			listed[p] = true
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	for _, p := range paths {
		out.Pages = append(out.Pages, prerenderPage{Path: p, Listed: listed[p]})
	}
	for _, s := range skipped {
		// A dynamic pattern with listed paths is covered by them.
		if !listedCovers(listed, s.Path) {
			out.Skipped = append(out.Skipped, s)
		}
	}
	for i, l := range locales {
		page := prerenderPage{Path: "/" + notFoundProbeA, Locale: l, File: "404.html"}
		if i > 0 {
			page.Path, page.File = "/"+l+page.Path, l+"/404.html"
		}
		out.NotFound = append(out.NotFound, page)
	}
	return out, nil
}

// listedCovers reports whether a listed path has the shape of pattern.
func listedCovers(listed map[string]bool, pattern string) bool {
	want := strings.Split(pattern, "/")
	for p := range listed {
		got := strings.Split(p, "/")
		multi := strings.HasSuffix(want[len(want)-1], "...}")
		if len(got) != len(want) && !(multi && len(got) > len(want)) {
			continue
		}
		ok := true
		for i, seg := range want {
			if !strings.HasPrefix(seg, "{") && seg != got[i] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func (e *prerenderExporter) serveInfo(w http.ResponseWriter, r *http.Request) {
	info, err := e.info(r.Context())
	if err != nil {
		http.Error(w, "app.WithStaticPaths: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(info)
}

type staticRender struct {
	status         int
	location       string
	html           string
	scripts        []string
	styles         []string
	skip           string
	locale         string
	nonceDependent []string
}

// render renders r as a static page: no request data, no request ID, and no
// per-request nonce in the output.
func (e *prerenderExporter) render(r *http.Request, buildNonce string) (staticRender, error) {
	var out staticRender
	req := r.Clone(r.Context())
	for _, name := range []string{"Cookie", "Authorization", "Accept-Language", prerenderHeader, prerenderKindHeader, prerenderLocaleHeader, HeaderFWRequestID} {
		req.Header.Del(name)
	}
	out.locale, _ = e.app.negotiateLocale(req)
	rec := &reqdep.Recorder{}
	ctx := reqdep.WithRecorder(req.Context(), rec)
	// Telemetry or a middleware may have set a request ID already. WithRequestID
	// ignores "", so mask it directly.
	ctx = context.WithValue(ctx, requestIDContextKey{}, "")
	req = req.WithContext(ctx)

	// The temporary nonce marks the inline elements the framework (and the
	// app's document) meant to run. Only those are hashed, so markup injected
	// into the render stays blocked, as it is with a live nonce.
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return out, err
	}
	nonce := "fwstatic" + hex.EncodeToString(raw[:])
	res, err := e.app.renderToStringWithOpts(ctx, req, nonce, e.assets)
	if err != nil {
		return out, err
	}
	out.status = res.Status
	switch {
	case rec.Read():
		out.skip = "the page read request data (a cookie or header), so each visitor needs a live render"
	case len(res.Headers.Values("Set-Cookie")) > 0:
		out.skip = "the page sets a cookie"
	case res.shell:
		out.skip = "SSR admission returned the data-free shell"
	case uncacheable(res.Headers.Get("Cache-Control")):
		out.skip = "the page is marked " + res.Headers.Get("Cache-Control")
	}
	if res.Status >= 300 && res.Status <= 399 {
		out.location = res.Headers.Get("Location")
		return out, nil
	}
	out.html, out.scripts, out.styles, out.nonceDependent = finalizeStaticHTML(res.HTML, nonce, buildNonce)
	return out, nil
}

func uncacheable(cacheControl string) bool {
	v := strings.ToLower(cacheControl)
	return strings.Contains(v, "private") || strings.Contains(v, "no-store")
}

// buildStyleNonce is the one nonce of an export's style elements. The client
// reuses it for style text it writes later. It is public, so it is only ever a
// style-src source, never a script-src one.
func (e *prerenderExporter) buildStyleNonce() string {
	sum := sha256.Sum256([]byte("fw-static-style\x00" + e.build + "\x00" + strings.Join(e.assets.names(), "\x00")))
	return base64.RawStdEncoding.EncodeToString(sum[:16])
}

func (e *prerenderExporter) servePage(w http.ResponseWriter, r *http.Request) {
	nonce := e.buildStyleNonce()
	res, err := e.render(r, nonce)
	if err != nil {
		http.Error(w, "prerender: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if res.skip != "" {
		w.Header().Set(prerenderSkipHeader, res.skip)
		w.WriteHeader(http.StatusOK)
		return
	}
	for _, note := range res.nonceDependent {
		w.Header().Add(prerenderNoteHeader, note)
	}
	e.write(w, r, res, nonce, res.status)
}

// serveNotFound renders the locale's 404 page. The requested path is a probe;
// the page must come out the same under a second one and show neither. A page
// that fails that test is exported as the client shell instead, which the
// browser renders for its real location.
func (e *prerenderExporter) serveNotFound(w http.ResponseWriter, r *http.Request) {
	nonce := e.buildStyleNonce()
	probe := func(tail string) (staticRender, error) {
		req := r.Clone(r.Context())
		req.URL = &url.URL{Path: strings.TrimSuffix(r.URL.Path, notFoundProbeA) + tail}
		res, err := e.render(req, nonce)
		if err != nil {
			return res, err
		}
		quoted, _ := json.Marshal(req.URL.Path)
		res.html = strings.Replace(res.html, `"path":`+string(quoted), `"path":""`, 1)
		return res, nil
	}
	a, err := probe(notFoundProbeA)
	if err == nil && a.skip == "" && a.status != http.StatusNotFound {
		a.skip = "no 404 page: an unknown path answers " + http.StatusText(a.status)
	}
	var b staticRender
	if err == nil && a.skip == "" {
		b, err = probe(notFoundProbeB)
	}
	if err != nil {
		http.Error(w, "prerender: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if a.skip != "" {
		w.Header().Set(prerenderSkipHeader, a.skip)
		w.WriteHeader(http.StatusOK)
		return
	}
	lower := strings.ToLower(a.html)
	if a.html != b.html || strings.Contains(lower, "fwnotfound") {
		shell := e.app.renderCSRShell(r.Context(), shellRequest(r), "fwstatic-shell", e.assets)
		a.html, a.scripts, a.styles, _ = finalizeStaticHTML(shell, "fwstatic-shell", nonce)
		w.Header().Set(prerenderNoteHeader, "the 404 page depends on the requested path, so it is exported as a client-rendered shell")
	}
	e.write(w, r, a, nonce, http.StatusNotFound)
}

// shellRequest returns r without the visitor-dependent headers.
func shellRequest(r *http.Request) *http.Request {
	req := r.Clone(r.Context())
	req.Header.Del("Cookie")
	req.Header.Del("Accept-Language")
	return req
}

func (e *prerenderExporter) write(w http.ResponseWriter, r *http.Request, res staticRender, nonce string, status int) {
	policy := e.csp.forPath(r.URL.Path).merge(CSPSources{
		Script: res.scripts,
		Style:  append([]string{"'nonce-" + nonce + "'"}, res.styles...),
	})
	applyContentPolicyHeaders(w.Header(), policy, "")
	locale := ""
	if e.cfg.security.contentLanguage && e.app.hasI18n {
		locale = res.locale
	}
	e.cfg.security.applyPageHeaders(w.Header(), r, locale, e.cfg.coiEnabled, e.cfg.coepMode)
	w.Header().Set(prerenderLocaleHeader, res.locale)
	if res.location != "" {
		w.Header().Set("Location", res.location)
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(res.html))
}
