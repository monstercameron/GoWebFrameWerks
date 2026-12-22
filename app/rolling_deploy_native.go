//go:build !js || !wasm

package app

import (
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	headerFWBuild     = "X-FW-Build"
	headerFWReloadMax = "X-FW-Reload-Max"
	headerRetryAfter  = "Retry-After"
)

// RollingDeployOption configures zero-downtime rolling-deploy asset retention
// and build-version tolerance. It satisfies both HandlerOption (for App.Handler)
// and ServerOption (for NewServer, ListenAndServe, and ListenAndServeContext).
type RollingDeployOption interface {
	HandlerOption
	ServerOption
}

type rollingOptFn func(*rollingDeployConfig)

func (f rollingOptFn) handlerOption() {}
func (f rollingOptFn) serverOption()  {}

type rollingDeployConfig struct {
	prevAssets      []fs.FS
	buildVersion    string
	toleratedBuilds []string
}

func (c rollingDeployConfig) enabled() bool {
	return len(c.prevAssets) > 0 || c.buildVersion != "" || len(c.toleratedBuilds) > 0
}

// WithPreviousAssets retains previous-build hashed static assets (.wasm, .js,
// .mjs, .css, .br, .gz, .zst) as a fallback when a request hits a replica for a
// hashed asset emitted by an adjacent replica during a rolling deploy.
func WithPreviousAssets(fsys fs.FS) RollingDeployOption {
	return rollingOptFn(func(c *rollingDeployConfig) {
		if fsys != nil {
			c.prevAssets = append(c.prevAssets, normalizeAssetRoot(fsys))
		}
	})
}

// WithBuildVersion sets the active build identifier emitted in the X-FW-Build
// response header and enforced against incoming X-FW-Build headers on RPC/API calls.
func WithBuildVersion(version string) RollingDeployOption {
	return rollingOptFn(func(c *rollingDeployConfig) {
		c.buildVersion = strings.TrimSpace(version)
	})
}

// WithToleratedBuildVersions registers previous build versions that remain
// accepted on incoming X-FW-Build headers during a rolling deploy without
// triggering 426 Upgrade Required.
func WithToleratedBuildVersions(versions ...string) RollingDeployOption {
	return rollingOptFn(func(c *rollingDeployConfig) {
		for _, v := range versions {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				c.toleratedBuilds = append(c.toleratedBuilds, trimmed)
			}
		}
	})
}

func normalizeAssetRoot(fsys fs.FS) fs.FS {
	if fsys == nil {
		return nil
	}
	if _, err := fs.Stat(fsys, "fw-manifest.json"); err != nil {
		if info, err2 := fs.Stat(fsys, "dist"); err2 == nil && info.IsDir() {
			if sub, err3 := fs.Sub(fsys, "dist"); err3 == nil {
				return sub
			}
		}
	}
	return fsys
}

func isRetainedStaticAsset(cleaned string) bool {
	switch strings.ToLower(path.Ext(cleaned)) {
	case ".wasm", ".js", ".mjs", ".css", ".br", ".gz", ".zst":
		return true
	default:
		return false
	}
}

func isBuildVersionTolerated(clientBuild, currentBuild string, tolerated []string) bool {
	if clientBuild == currentBuild {
		return true
	}
	for _, v := range tolerated {
		if clientBuild == v {
			return true
		}
	}
	return false
}

func isRPCOrAPIPath(p string) bool {
	return strings.HasPrefix(p, "/_fw/rpc/") || strings.HasPrefix(p, "/api/")
}

func checkRollingBuildVersion(w http.ResponseWriter, r *http.Request, currentBuild string, tolerated []string) bool {
	if r == nil || r.URL == nil || !isRPCOrAPIPath(r.URL.Path) {
		return true
	}
	if currentBuild == "" {
		return true
	}
	clientBuild := strings.TrimSpace(r.Header.Get(headerFWBuild))
	if clientBuild == "" {
		return true
	}
	if isBuildVersionTolerated(clientBuild, currentBuild, tolerated) {
		return true
	}

	w.Header().Set(headerFWBuild, currentBuild)
	w.Header().Set(headerFWReloadMax, "1")
	w.Header().Set(headerRetryAfter, "1")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUpgradeRequired)
	_, _ = w.Write([]byte(`{"code":` + strconv.Quote(string(errcode.HydrateVersionSkew)) + `,"message":"client build version is out of date; reload required","build":` + strconv.Quote(currentBuild) + `}`))
	return false
}

func wrapRollingDeployHandler(next http.Handler, cfg rollingDeployConfig) http.Handler {
	if next == nil || !cfg.enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.buildVersion != "" {
			w.Header().Set(headerFWBuild, cfg.buildVersion)
		}
		if !checkRollingBuildVersion(w, r, cfg.buildVersion, cfg.toleratedBuilds) {
			return
		}
		if len(cfg.prevAssets) > 0 &&
			(r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			strings.HasPrefix(r.URL.Path, "/_fw/assets/") {
			relPath := strings.TrimPrefix(r.URL.Path, "/_fw/assets/")
			if cleaned, ok := cleanAssetRelPath(relPath); ok && isRetainedStaticAsset(cleaned) {
				fw := &assetFallbackWriter{
					ResponseWriter: w,
					header:         make(http.Header),
				}
				next.ServeHTTP(fw, r)
				if fw.status == http.StatusNotFound {
					if serveAssetFromAnyFS(w, r, cfg.prevAssets, cleaned) {
						return
					}
				}
				fw.flush()
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type assetFallbackWriter struct {
	http.ResponseWriter
	header      http.Header
	status      int
	wroteHeader bool
	buf         []byte
}

func (w *assetFallbackWriter) Header() http.Header {
	if w.wroteHeader && w.status != http.StatusNotFound {
		return w.ResponseWriter.Header()
	}
	return w.header
}

func (w *assetFallbackWriter) WriteHeader(code int) {
	if isInformational(code) {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = code
	if code != http.StatusNotFound {
		copyHeaders(w.ResponseWriter.Header(), w.header)
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *assetFallbackWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.status == http.StatusNotFound {
		w.buf = append(w.buf, p...)
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

func (w *assetFallbackWriter) flush() {
	if !w.wroteHeader {
		return
	}
	if w.status == http.StatusNotFound {
		copyHeaders(w.ResponseWriter.Header(), w.header)
		w.ResponseWriter.WriteHeader(http.StatusNotFound)
		if len(w.buf) > 0 {
			_, _ = w.ResponseWriter.Write(w.buf)
		}
	}
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		dst.Del(k)
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}
