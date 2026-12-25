//go:build !js || !wasm

package app

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	prerenderManifestName = "fw-prerender.json"
	prerenderSchema       = 1
)

// prerenderManifest is the fw-prerender.json that "fw export --target static
// --ssr" writes. A server or CDN replays each page's status and headers.
type prerenderManifest struct {
	Schema int                         `json:"schema"`
	Build  string                      `json:"build"`
	Assets []string                    `json:"assets"`
	Pages  map[string]prerenderedEntry `json:"pages"`
	// Files maps every exported file to the hex SHA-256 of its content.
	Files map[string]string `json:"files"`
}

type prerenderedEntry struct {
	File    string            `json:"file,omitempty"`
	Status  int               `json:"status"`
	Locale  string            `json:"locale,omitempty"`
	Headers map[string]string `json:"headers"`
}

// WithPrerendered serves the pages of an export written by
// "fw export --target static --ssr", usually embedded with
// //go:embed all:<dir>. fsys holds fw-prerender.json at its root or in its only
// top-level directory.
//
// A GET or HEAD for an exported path, with or without a trailing slash, gets the
// exported status and headers, an ETag with 304 support and the .br or .gz
// sibling the request accepts. Every other request is rendered live: a path that
// was not exported, a URL with a query string, and on an i18n app a request
// whose negotiated locale is not the exported one.
//
// An export made for another client build is ignored with a warning, so stale
// HTML never loads a new client. A change to server-side content alone does not
// change the build hash: export again after every build.
func WithPrerendered(fsys fs.FS) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.prerendered = fsys
	})
}

// names returns the client files an export and a server must agree on.
func (a assetRefs) names() []string {
	out := []string{}
	for _, n := range []string{a.wasm, a.wasmExec, a.loader} {
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}

type prerenderedSite struct {
	app      *App
	cfg      *handlerConfig
	fsys     fs.FS
	manifest prerenderManifest
}

// newPrerenderedSite loads the export, or returns nil with a warning when it is
// missing, unreadable or made for another build.
func newPrerenderedSite(a *App, cfg *handlerConfig, assets assetRefs, build string) *prerenderedSite {
	if cfg.prerendered == nil {
		return nil
	}
	log := cfg.logger
	if log == nil {
		log = slog.Default()
	}
	ignore := func(reason string, err error) *prerenderedSite {
		log.Warn("WithPrerendered export ignored, rendering live", "err", errcode.New(errcode.AppInvalidConfig, reason, err))
		return nil
	}
	fsys := cfg.prerendered
	if _, err := fs.Stat(fsys, prerenderManifestName); err != nil {
		if entries, readErr := fs.ReadDir(fsys, "."); readErr == nil && len(entries) == 1 && entries[0].IsDir() {
			if sub, subErr := fs.Sub(fsys, entries[0].Name()); subErr == nil {
				fsys = sub
			}
		}
	}
	raw, err := fs.ReadFile(fsys, prerenderManifestName)
	if err != nil {
		return ignore("no "+prerenderManifestName, err)
	}
	s := &prerenderedSite{app: a, cfg: cfg, fsys: fsys}
	if err := json.Unmarshal(raw, &s.manifest); err != nil {
		return ignore("unreadable "+prerenderManifestName, err)
	}
	if s.manifest.Schema != prerenderSchema {
		return ignore("unknown export schema "+strconv.Itoa(s.manifest.Schema), nil)
	}
	if s.manifest.Build != build || !slices.Equal(s.manifest.Assets, assets.names()) {
		return ignore("stale export for build "+strconv.Quote(s.manifest.Build)+", server has "+strconv.Quote(build), nil)
	}
	return s
}

// serve answers r from the export and reports whether it did.
func (s *prerenderedSite) serve(w http.ResponseWriter, r *http.Request) bool {
	if s == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.RawQuery != "" {
		return false
	}
	p := r.URL.Path
	entry, ok := s.manifest.Pages[p]
	if !ok && len(p) > 1 && strings.HasSuffix(p, "/") {
		entry, ok = s.manifest.Pages[strings.TrimSuffix(p, "/")]
	}
	if !ok {
		return false
	}
	if s.app.hasI18n {
		if locale, _ := s.app.negotiateLocale(r); locale != entry.Locale {
			return false
		}
	}

	var body []byte
	var enc, hash string
	if entry.File != "" {
		hash = s.manifest.Files[entry.File]
		var file string
		enc, file = negotiateEncoding(strings.Join(r.Header.Values("Accept-Encoding"), ", "), s.fsys, entry.File)
		if len(hash) < 32 || file == "" {
			return false
		}
		var err error
		if body, err = fs.ReadFile(s.fsys, file); err != nil {
			return false
		}
		hash = hash[:32]
	}

	h := w.Header()
	for name, value := range entry.Headers {
		h.Set(name, value)
	}
	if s.cfg.security.hsts.maxAge >= 0 && requestIsHTTPS(r) && hstsHostEligible(r) {
		h.Set("Strict-Transport-Security", s.cfg.security.hsts.render())
	}
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-cache")
	}
	if entry.File == "" {
		w.WriteHeader(entry.Status)
		return true
	}
	appendVaryHeader(h, "Accept-Encoding")
	etag := `"` + hash + `"`
	if enc != "" {
		etag = withCodingTag(etag, enc)
	}
	h.Set("ETag", etag)
	if entry.Status == http.StatusOK && publicETagMatches(r.Header.Values("If-None-Match"), hash) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	if enc != "" {
		h.Set("Content-Encoding", enc)
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(entry.Status)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
	return true
}
