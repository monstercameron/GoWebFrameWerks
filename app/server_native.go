//go:build !js || !wasm

package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"path"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

// HandlerOption configures the http.Handler returned by App.Handler.
type HandlerOption interface {
	handlerOption()
}

type handlerOptFn func(*handlerConfig)

func (f handlerOptFn) handlerOption() {}

// ServerOption configures NewServer, ListenAndServe, and ListenAndServeContext.
type ServerOption interface {
	serverOption()
}

type serverOptFn func(*serverConfig)

func (f serverOptFn) serverOption() {}

type handlerConfig struct {
	assets         fs.FS
	ssrMode        SSRMode
	hasSSRMode     bool
	nonceFn        func(*http.Request) string
	coiEnabled     bool
	coepMode       COEPMode
	trustedOrigins []string
	streamTimeout  time.Duration
	preWasmSwap    bool
	hasPreWasmSwap bool
	pwaCfg         *pwa.ServerConfig
	logger         *slog.Logger
	livePath       string
	readyPath      string
	observer       Observer
	middlewares    []func(http.Handler) http.Handler
	rolling        rollingDeployConfig
	maintenance    maintenanceConfig
}

type manifestFile struct {
	BuildHash string `json:"buildHash"`
	Features  struct {
		SSRMode           string `json:"ssrMode"`
		PreWasmStreamSwap *bool  `json:"preWasmStreamSwap"`
	} `json:"features"`
	Assets struct {
		Wasm     string `json:"wasm"`
		WasmExec string `json:"wasmExec"`
		Loader   string `json:"loader"`
	} `json:"assets"`
	SRI map[string]string `json:"sri"`
}

// WithAssets configures the static asset filesystem served at /_fw/assets/*.
// If fsys contains a single "dist/" root without a root fw-manifest.json,
// "dist/" is stripped automatically. If fw-manifest.json is present, hashed
// asset paths, SRI hashes, and buildHash are wired automatically.
func WithAssets(fsys fs.FS) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.assets = fsys
	})
}

// WithSSRMode overrides the SSR rendering mode (SSRStream, SSRBuffered, or SSRCSR).
func WithSSRMode(mode SSRMode) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.ssrMode = mode
		c.hasSSRMode = true
	})
}

// WithCSPNonce overrides the per-request 128-bit CSP nonce generator.
func WithCSPNonce(fn func(*http.Request) string) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.nonceFn = fn
	})
}

// WithCrossOriginIsolation enables Cross-Origin-Opener-Policy: same-origin and
// Cross-Origin-Embedder-Policy (credentialless by default, or require-corp).
func WithCrossOriginIsolation(mode ...COEPMode) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.coiEnabled = true
		if len(mode) > 0 {
			c.coepMode = mode[0]
		}
	})
}

// WithTrustedOrigins adds trusted cross-origin origins for RPC CSRF checks.
func WithTrustedOrigins(origins ...string) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.trustedOrigins = append(c.trustedOrigins, origins...)
	})
}

// WithStreamTimeout overrides the maximum duration for streaming Suspense chunks (default 15s).
func WithStreamTimeout(d time.Duration) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		if d > 0 {
			c.streamTimeout = d
		}
	})
}

// WithPreWasmStreamSwap explicitly enables the tiny CSP-nonced inline swapper
// script for instant pre-Wasm visual replacement of streaming Suspense
// boundaries. This is enabled by default whenever a non-empty CSP nonce is
// configured on the request, and is always omitted when no CSP nonce is set.
func WithPreWasmStreamSwap() HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.preWasmSwap = true
		c.hasPreWasmSwap = true
	})
}

// WithoutPreWasmStreamSwap disables the pre-Wasm inline streaming swapper
// script even when CSP nonces are configured.
func WithoutPreWasmStreamSwap() HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.preWasmSwap = false
		c.hasPreWasmSwap = true
	})
}

// WithPWA enables serving /manifest.webmanifest and /sw.js with Cache-Control: no-cache.
func WithPWA(cfg pwa.ServerConfig) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		cp := cfg
		c.pwaCfg = &cp
	})
}

// WithLogger attaches a structured *slog.Logger to the HTTP handler.
func WithLogger(l *slog.Logger) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.logger = l
	})
}

// WithHealthChecks registers liveness and readiness HTTP endpoints.
func WithHealthChecks(livePath, readyPath string) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.livePath = livePath
		c.readyPath = readyPath
	})
}

// WithObserver attaches an SSR lifecycle Observer to the HTTP handler.
func WithObserver(obs Observer) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.observer = obs
	})
}

func defaultCSPNonce(_ *http.Request) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "fallbacknonce"
	}
	return base64.RawStdEncoding.EncodeToString(b[:])
}

func normalizeAssetsFS(fsys fs.FS) (fs.FS, assetRefs, *manifestFile) {
	refs := assetRefs{}
	if fsys == nil {
		return nil, refs, nil
	}
	fsys = normalizeAssetRoot(fsys)
	raw, err := fs.ReadFile(fsys, "fw-manifest.json")
	if err != nil {
		return fsys, refs, nil
	}
	var mf manifestFile
	if err := json.Unmarshal(raw, &mf); err != nil {
		return fsys, refs, nil
	}
	refs.buildHash = mf.BuildHash
	refs.wasm = mf.Assets.Wasm
	refs.wasmExec = mf.Assets.WasmExec
	refs.loader = mf.Assets.Loader
	refs.sri = mf.SRI
	return fsys, refs, &mf
}

// Handler builds the production-hardened http.Handler serving SSR/CSR HTML,
// precompressed /_fw/assets/*, /_fw/rpc/*, health checks, and optional PWA routes.
func (a *App) Handler(opts ...HandlerOption) http.Handler {
	cfg := handlerConfig{
		ssrMode:       SSRStream,
		nonceFn:       defaultCSPNonce,
		streamTimeout: defaultStreamTimeout,
		preWasmSwap:   true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt.handlerOption()
		}
		if fn, ok := opt.(handlerOptFn); ok && fn != nil {
			fn(&cfg)
		} else if rfn, ok := opt.(rollingOptFn); ok && rfn != nil {
			rfn(&cfg.rolling)
		}
	}
	if cfg.nonceFn == nil {
		cfg.nonceFn = defaultCSPNonce
	}

	assetsFS, assets, mf := normalizeAssetsFS(cfg.assets)
	if assets.buildHash == "" {
		assets.buildHash = a.buildHash
	}
	if mf != nil {
		if !cfg.hasSSRMode {
			switch strings.ToLower(mf.Features.SSRMode) {
			case "buffered":
				cfg.ssrMode = SSRBuffered
			case "csr":
				cfg.ssrMode = SSRCSR
			case "stream":
				cfg.ssrMode = SSRStream
			}
		}
		if !cfg.hasPreWasmSwap && mf.Features.PreWasmStreamSwap != nil {
			cfg.preWasmSwap = *mf.Features.PreWasmStreamSwap
		}
	}

	effectiveBuild := cfg.rolling.buildVersion
	if effectiveBuild == "" {
		effectiveBuild = assets.buildHash
	}

	var rpcHandler http.Handler
	if a.hasRPCProvider() {
		reg := a.RPCRegistry()
		reg.ValidateCompleteness()
		rpcOpts := []rpc.HTTPHandlerOption{
			rpc.WithBuildID(effectiveBuild),
		}
		if len(cfg.trustedOrigins) > 0 {
			rpcOpts = append(rpcOpts, rpc.WithTrustedOrigins(cfg.trustedOrigins...))
		}
		if cfg.logger != nil {
			rpcOpts = append(rpcOpts, rpc.WithErrorLogger(func(reqID string, err error) {
				cfg.logger.Error("rpc internal error", "request_id", reqID, "err", err)
			}))
		}
		rpcHandler = reg.HTTPHandler(rpcOpts...)
	}

	var manifestBytes, swBytes []byte
	if cfg.pwaCfg != nil {
		pwaCfg := *cfg.pwaCfg
		if pwaCfg.BuildHash == "" {
			pwaCfg.BuildHash = assets.buildHash
		}
		manifestBytes = pwa.ManifestJSON(pwaCfg)
		swBytes = pwa.ServiceWorkerJS(pwaCfg)
	}

	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path

		if cfg.rolling.buildVersion != "" {
			w.Header().Set(headerFWBuild, cfg.rolling.buildVersion)
		}
		if !checkRollingBuildVersion(w, r, effectiveBuild, cfg.rolling.toleratedBuilds) {
			return
		}

		if cfg.livePath != "" && p == cfg.livePath {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		if cfg.readyPath != "" && p == cfg.readyPath {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ready"}`))
			return
		}

		if cfg.pwaCfg != nil {
			if p == "/manifest.webmanifest" {
				w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(manifestBytes)
				return
			}
			if p == "/sw.js" {
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(swBytes)
				return
			}
		}

		if handleMaintenanceMode(w, r, cfg.maintenance, cfg.livePath, cfg.readyPath, cfg.nonceFn, cfg.coiEnabled, cfg.coepMode) {
			return
		}

		if strings.HasPrefix(p, "/_fw/rpc/") {
			if rpcHandler == nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			rpcHandler.ServeHTTP(w, r)
			return
		}

		if strings.HasPrefix(p, "/_fw/assets/") {
			applyAssetIsolationHeaders(w.Header(), cfg.coiEnabled, cfg.coepMode)
			serveAssetWithFallback(w, r, assetsFS, cfg.rolling.prevAssets, strings.TrimPrefix(p, "/_fw/assets/"))
			return
		}

		cw := &cacheControlWriter{ResponseWriter: w}
		w = cw
		reqID := resolveRequestID(r)
		ctx := WithRequestID(r.Context(), reqID)
		r = r.WithContext(ctx)
		w.Header().Set(HeaderFWRequestID, reqID)

		nonce := cfg.nonceFn(r)
		applySecurityHeaders(w.Header(), nonce, cfg.coiEnabled, cfg.coepMode)
		w.Header().Set("Cache-Control", "no-cache")

		start := time.Now()
		streaming := cfg.ssrMode == SSRStream
		if cfg.observer != nil {
			ctx = cfg.observer.OnRenderStart(ctx, p, streaming)
		}

		if cfg.ssrMode == SSRCSR {
			rc := http.NewResponseController(w)
			_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
			defer func() {
				_ = rc.Flush()
				_ = rc.SetWriteDeadline(time.Time{})
			}()
			htmlOut := a.renderCSRShell(ctx, r, nonce, assets)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, writeErr := w.Write([]byte(htmlOut))
			if cfg.observer != nil {
				cfg.observer.OnRenderEnd(ctx, http.StatusOK, time.Since(start), writeErr)
			}
			return
		}

		if cfg.ssrMode == SSRBuffered {
			rc := http.NewResponseController(w)
			_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
			defer func() {
				_ = rc.Flush()
				_ = rc.SetWriteDeadline(time.Time{})
			}()
			res, err := a.renderToStringWithOpts(ctx, r, nonce, assets)
			if err != nil {
				if cfg.observer != nil {
					cfg.observer.OnRenderEnd(ctx, http.StatusInternalServerError, time.Since(start), err)
				}
				if cfg.logger != nil {
					cfg.logger.Error("ssr render error", "request_id", reqID, "path", p, "err", err)
				}
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			for k, vals := range res.Headers {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			if res.Status >= 300 && res.Status <= 399 {
				w.WriteHeader(res.Status)
				if cfg.observer != nil {
					cfg.observer.OnRenderEnd(ctx, res.Status, time.Since(start), nil)
				}
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(res.Status)
			_, writeErr := w.Write([]byte(res.HTML))
			if cfg.observer != nil {
				cfg.observer.OnRenderEnd(ctx, res.Status, time.Since(start), writeErr)
			}
			return
		}

		rc := http.NewResponseController(w)
		defer func() {
			_ = rc.Flush()
			_ = rc.SetWriteDeadline(time.Time{})
		}()
		status, err := a.renderToStreamWithOpts(ctx, w, r, nonce, assets, cfg.streamTimeout, cfg.preWasmSwap && nonce != "")
		if err != nil && !cw.wroteHeader {
			if status < http.StatusBadRequest {
				status = http.StatusInternalServerError
			}
			http.Error(w, http.StatusText(status), status)
		}
		if cfg.observer != nil {
			cfg.observer.OnRenderEnd(ctx, status, time.Since(start), err)
		}
		if err != nil && cfg.logger != nil {
			cfg.logger.Error("ssr stream error", "request_id", reqID, "path", p, "err", err)
		}
	})
	if tr := a.ensureTelemetryRuntime(effectiveBuild, cfg.logger); tr != nil {
		handler = tr.wrap(handler)
	}
	for i := len(cfg.middlewares) - 1; i >= 0; i-- {
		if cfg.middlewares[i] != nil {
			handler = cfg.middlewares[i](handler)
		}
	}
	return handler
}

func (a *App) renderCSRShell(ctx context.Context, r *http.Request, nonce string, assets assetRefs) string {
	locale, dir := a.negotiateLocale(r)
	reqCtx := i18n.WithLocale(ctx, locale)
	if a.i18nCfg.Bundle != nil {
		reqCtx = i18n.WithBundle(reqCtx, a.i18nCfg.Bundle)
	}
	if a.flagsProv != nil {
		reqCtx = flags.WithProvider(reqCtx, a.flagsProv)
	}
	bootBytes := a.buildBootJSON(reqCtx, nil, http.StatusOK, nil, locale, assets.buildHash)
	slots := a.buildDocumentSlots(locale, dir, nonce, nil, "", "", bootBytes, assets, "", RequestIDFromContext(reqCtx))
	docNode := a.resolveDocumentFunc()(reqCtx, slots)
	r2 := newSSRRenderer(a, nil, nil, nil, false)
	return "<!DOCTYPE html>" + func() string {
		var b strings.Builder
		r2.renderNode(reqCtx, &b, docNode)
		return b.String()
	}()
}

func applySecurityHeaders(h http.Header, nonce string, coi bool, coep COEPMode) {
	var scriptSrc, styleSrc string
	if nonce != "" {
		scriptSrc = "script-src 'self' 'nonce-" + nonce + "' 'wasm-unsafe-eval'; "
		styleSrc = "style-src 'self' 'nonce-" + nonce + "'; "
	} else {
		scriptSrc = "script-src 'self' 'wasm-unsafe-eval'; "
		styleSrc = "style-src 'self'; "
	}
	csp := "default-src 'self'; " +
		scriptSrc +
		styleSrc +
		"worker-src 'self'; " +
		"object-src 'none'; " +
		"base-uri 'none'; " +
		"frame-ancestors 'none'"
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	if coi {
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if coep == COEPRequireCorp {
			h.Set("Cross-Origin-Embedder-Policy", "require-corp")
		} else {
			h.Set("Cross-Origin-Embedder-Policy", "credentialless")
		}
	}
}

func cleanAssetRelPath(relPath string) (string, bool) {
	if relPath == "" || strings.Contains(relPath, "..") || strings.ContainsRune(relPath, '\\') {
		return "", false
	}
	cleaned := path.Clean("/" + relPath)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" || strings.HasPrefix(cleaned, "..") {
		return "", false
	}
	return cleaned, true
}

func serveAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, relPath string) {
	serveAssetWithFallback(w, r, fsys, nil, relPath)
}

func serveAssetWithFallback(w http.ResponseWriter, r *http.Request, primary fs.FS, prev []fs.FS, relPath string) {
	cleaned, ok := cleanAssetRelPath(relPath)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if serveAssetFromFS(w, r, primary, cleaned) {
		return
	}
	if isRetainedStaticAsset(cleaned) && serveAssetFromAnyFS(w, r, prev, cleaned) {
		return
	}
	http.NotFound(w, r)
}

func serveAssetFromAnyFS(w http.ResponseWriter, r *http.Request, fsysList []fs.FS, cleaned string) bool {
	for _, fsys := range fsysList {
		if serveAssetFromFS(w, r, fsys, cleaned) {
			return true
		}
	}
	return false
}

const maxAssetETagCacheEntries = 4096

type assetETagKey struct {
	fsID     any
	filePath string
	size     int64
	modTime  int64
}

type assetETagCache struct {
	mu      sync.RWMutex
	entries map[assetETagKey]string
	ring    []assetETagKey
	ringPos int
}

var globalAssetETagCache = &assetETagCache{
	entries: make(map[assetETagKey]string),
}

func (c *assetETagCache) get(key assetETagKey) (string, bool) {
	c.mu.RLock()
	v, ok := c.entries[key]
	c.mu.RUnlock()
	return v, ok
}

func (c *assetETagCache) set(key assetETagKey, hashHex string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; exists {
		c.entries[key] = hashHex
		return
	}
	if len(c.ring) < maxAssetETagCacheEntries {
		c.ring = append(c.ring, key)
	} else {
		evict := c.ring[c.ringPos]
		delete(c.entries, evict)
		c.ring[c.ringPos] = key
		c.ringPos = (c.ringPos + 1) % maxAssetETagCacheEntries
	}
	c.entries[key] = hashHex
}

func fsIdentityKey(fsys fs.FS) (any, bool) {
	if fsys == nil {
		return nil, false
	}
	t := reflect.TypeOf(fsys)
	if t.Comparable() {
		return fsys, true
	}
	v := reflect.ValueOf(fsys)
	switch v.Kind() {
	case reflect.Map, reflect.Chan, reflect.Func:
		return struct {
			t reflect.Type
			p uintptr
		}{t: t, p: v.Pointer()}, true
	default:
		return nil, false
	}
}

func formatAssetETag(hashHex, enc string) string {
	if enc != "" {
		return `"` + hashHex + `-` + enc + `"`
	}
	return `"` + hashHex + `"`
}

func setAssetCommonHeaders(h http.Header, etag, ct, enc string) {
	h.Set("Vary", "Accept-Encoding")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", etag)
	h.Set("Content-Type", ct)
	if enc != "" {
		h.Set("Content-Encoding", enc)
	}
}

func serveAssetFromFS(w http.ResponseWriter, r *http.Request, fsys fs.FS, cleaned string) bool {
	if fsys == nil {
		return false
	}

	// Verify base file exists (or at least one precompressed variant).
	// Combine all Accept-Encoding header lines per RFC 9110 §5.3 so a later
	// header line (e.g. gzip;q=0) is never ignored.
	enc, filePath := negotiateEncoding(strings.Join(r.Header.Values("Accept-Encoding"), ", "), fsys, cleaned)
	if filePath == "" {
		return false
	}

	f, err := fsys.Open(filePath)
	if err != nil {
		return false
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}

	fsID, cacheable := fsIdentityKey(fsys)
	var cacheKey assetETagKey
	var hashHex string
	var cached bool
	if cacheable {
		cacheKey = assetETagKey{
			fsID:     fsID,
			filePath: filePath,
			size:     info.Size(),
			modTime:  info.ModTime().UnixNano(),
		}
		hashHex, cached = globalAssetETagCache.get(cacheKey)
	}

	ct := assetContentTypeByExt(cleaned)

	if rs, ok := f.(io.ReadSeeker); ok {
		if !cached {
			h := sha256.New()
			if _, err := io.Copy(h, f); err != nil {
				http.Error(w, "failed to read asset", http.StatusInternalServerError)
				return true
			}
			hashHex = hex.EncodeToString(h.Sum(nil)[:8])
			if cacheable {
				globalAssetETagCache.set(cacheKey, hashHex)
			}
			if _, err := rs.Seek(0, io.SeekStart); err != nil {
				http.Error(w, "failed to read asset", http.StatusInternalServerError)
				return true
			}
		}

		if ct == "" {
			var sniff [512]byte
			n, err := io.ReadFull(f, sniff[:])
			if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				http.Error(w, "failed to read asset", http.StatusInternalServerError)
				return true
			}
			ct = http.DetectContentType(sniff[:n])
			if _, err := rs.Seek(0, io.SeekStart); err != nil {
				http.Error(w, "failed to read asset", http.StatusInternalServerError)
				return true
			}
		}

		setAssetCommonHeaders(w.Header(), formatAssetETag(hashHex, enc), ct, enc)
		http.ServeContent(w, r, cleaned, info.ModTime(), rs)
		return true
	}

	if cached && ct != "" {
		etag := formatAssetETag(hashHex, enc)
		setAssetCommonHeaders(w.Header(), etag, ct, enc)
		if writeIfNoneMatchStatus(w, r, etag) {
			return true
		}
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return true
		}
	}

	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "failed to read asset", http.StatusInternalServerError)
		return true
	}
	if !cached {
		sum := sha256.Sum256(data)
		hashHex = hex.EncodeToString(sum[:8])
		if cacheable {
			globalAssetETagCache.set(cacheKey, hashHex)
		}
	}
	if ct == "" {
		ct = http.DetectContentType(data)
	}

	etag := formatAssetETag(hashHex, enc)
	setAssetCommonHeaders(w.Header(), etag, ct, enc)

	if writeIfNoneMatchStatus(w, r, etag) {
		return true
	}

	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
	return true
}

func assetContentTypeByExt(name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".wasm":
		return "application/wasm"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".webmanifest":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	}
	return mime.TypeByExtension(ext)
}

func assetContentType(name string, data []byte) string {
	if ct := assetContentTypeByExt(name); ct != "" {
		return ct
	}
	return http.DetectContentType(data)
}

type encodingSpec struct {
	coding string
	ext    string
}

var preferredEncodings = []encodingSpec{
	{coding: "zstd", ext: ".zst"},
	{coding: "br", ext: ".br"},
	{coding: "gzip", ext: ".gz"},
}

// writeIfNoneMatchStatus evaluates RFC 9110 §13.1.2 If-None-Match across all
// header lines using weak comparison and '*' wildcard semantics (avoiding
// substring false positives and missed wildcards from strings.Contains).
func writeIfNoneMatchStatus(w http.ResponseWriter, r *http.Request, etag string) bool {
	if !ifNoneMatchMatches(r.Header.Values("If-None-Match"), etag) {
		return false
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		w.WriteHeader(http.StatusNotModified)
	} else {
		w.WriteHeader(http.StatusPreconditionFailed)
	}
	return true
}

func ifNoneMatchMatches(headers []string, etag string) bool {
	if len(headers) == 0 {
		return false
	}
	targetOpaque, targetOK := extractETagOpaque(etag)
	for _, raw := range headers {
		s := trimHTTPOWS(raw)
		if s == "" {
			continue
		}
		if s == "*" {
			return true
		}
		if !targetOK {
			continue
		}
		for len(s) > 0 {
			s = trimHTTPOWS(s)
			if s == "" {
				break
			}
			if s[0] == ',' {
				s = s[1:]
				continue
			}
			candOpaque, rest, ok := scanETagOpaque(s)
			if !ok {
				break
			}
			rest = trimHTTPOWS(rest)
			if rest != "" {
				if rest[0] != ',' {
					break
				}
				rest = rest[1:]
			}
			// RFC 9110 §13.1.2 mandates weak comparison: opaque-tags match
			// byte-for-byte regardless of optional W/ weak prefix.
			if candOpaque == targetOpaque {
				return true
			}
			s = rest
		}
	}
	return false
}

func trimHTTPOWS(s string) string {
	return strings.Trim(s, " \t")
}

func extractETagOpaque(etag string) (string, bool) {
	opaque, rest, ok := scanETagOpaque(trimHTTPOWS(etag))
	if !ok || trimHTTPOWS(rest) != "" {
		return "", false
	}
	return opaque, true
}

// scanETagOpaque scans one RFC 9110 §8.8.3 entity-tag ([ "W/" ] DQUOTE *etagc DQUOTE)
// from the start of s and returns its quoted opaque-tag and the remaining suffix.
func scanETagOpaque(s string) (opaque, rest string, ok bool) {
	start := 0
	if strings.HasPrefix(s, "W/") {
		start = 2
	}
	if len(s)-start < 2 || s[start] != '"' {
		return "", "", false
	}
	for i := start + 1; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			return s[start : i+1], s[i+1:], true
		}
		// RFC 9110 §8.8.3: etagc = %x21 / %x23-7E / obs-text (%x80-FF).
		if c != 0x21 && (c < 0x23 || c > 0x7e) && c < 0x80 {
			return "", "", false
		}
	}
	return "", "", false
}

func negotiateEncoding(acceptHeader string, fsys fs.FS, basePath string) (encoding string, filePath string) {
	// RFC 9110 §12.5.3: rank available representations by client q-value (breaking
	// ties with server preference zstd > br > gzip > identity) and honor q=0.
	qMap, wildcardQ, hasWildcard := parseAcceptEncoding(acceptHeader)

	var bestEnc, bestPath string
	var bestQ float64

	for _, spec := range preferredEncodings {
		var q float64
		if explicitQ, ok := qMap[spec.coding]; ok {
			q = explicitQ
		} else if hasWildcard {
			q = wildcardQ
		}
		if q <= 0 || q <= bestQ {
			continue
		}
		cand := basePath + spec.ext
		if info, err := fs.Stat(fsys, cand); err == nil && !info.IsDir() {
			bestEnc = spec.coding
			bestPath = cand
			bestQ = q
		}
	}

	// If the client explicitly gave identity a strictly higher q-value than the
	// best available compressed variant, prefer identity when the base file exists.
	if idQ, explicit := qMap["identity"]; explicit {
		if idQ > 0 && idQ > bestQ {
			if info, err := fs.Stat(fsys, basePath); err == nil && !info.IsDir() {
				return "", basePath
			}
		}
		if bestPath != "" {
			return bestEnc, bestPath
		}
		if idQ <= 0 {
			return "", ""
		}
		if info, err := fs.Stat(fsys, basePath); err == nil && !info.IsDir() {
			return "", basePath
		}
		return "", ""
	}

	if bestPath != "" {
		return bestEnc, bestPath
	}

	// Identity fallback unless explicitly rejected via *;q=0.
	if hasWildcard && wildcardQ <= 0 {
		return "", ""
	}
	if info, err := fs.Stat(fsys, basePath); err == nil && !info.IsDir() {
		return "", basePath
	}
	return "", ""
}

func parseAcceptEncoding(header string) (qMap map[string]float64, wildcardQ float64, hasWildcard bool) {
	if strings.TrimSpace(header) == "" {
		return make(map[string]float64), 0, false
	}
	return parseAcceptEncodingValues([]string{header})
}

func parseAcceptEncodingValues(values []string) (qMap map[string]float64, wildcardQ float64, hasWildcard bool) {
	qMap = make(map[string]float64)
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			fields := strings.Split(part, ";")
			coding := strings.ToLower(strings.TrimSpace(fields[0]))
			if coding == "" {
				continue
			}
			q := 1.0
			for _, param := range fields[1:] {
				k, v, ok := strings.Cut(param, "=")
				if !ok {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(k), "q") {
					if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
						if parsed > 1.0 {
							parsed = 1.0
						}
						q = parsed
					}
				}
			}
			if coding == "*" {
				hasWildcard = true
				wildcardQ = q
				continue
			}
			qMap[coding] = q
		}
	}
	return qMap, wildcardQ, hasWildcard
}

type serverConfig struct {
	debugAddr       string
	shutdownTimeout time.Duration
	http2Opts       *HTTP2Options
	rolling         rollingDeployConfig
}

// WithDebugAddr enables an isolated debug/pprof HTTP server on addr (e.g. "127.0.0.1:6060").
func WithDebugAddr(addr string) ServerOption {
	return serverOptFn(func(c *serverConfig) {
		c.debugAddr = addr
	})
}

// WithShutdownTimeout sets the graceful shutdown timeout (default 15s).
func WithShutdownTimeout(d time.Duration) ServerOption {
	return serverOptFn(func(c *serverConfig) {
		if d > 0 {
			c.shutdownTimeout = d
		}
	})
}

func buildServerConfig(opts []ServerOption) serverConfig {
	cfg := serverConfig{
		shutdownTimeout: 15 * time.Second,
	}
	for _, opt := range opts {
		if fn, ok := opt.(serverOptFn); ok && fn != nil {
			fn(&cfg)
		} else if rfn, ok := opt.(rollingOptFn); ok && rfn != nil {
			rfn(&cfg.rolling)
		}
	}
	return cfg
}

// NewServer constructs an *http.Server with Slowloris-safe defaults
// (ReadHeaderTimeout: 5s, ReadTimeout: 15s, IdleTimeout: 60s, MaxHeaderBytes: 64 KiB, WriteTimeout: 0).
func NewServer(addr string, handler http.Handler, opts ...ServerOption) *http.Server {
	cfg := buildServerConfig(opts)
	handler = wrapRollingDeployHandler(handler, cfg.rolling)
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		WriteTimeout:      0,
		MaxHeaderBytes:    64 << 10,
	}
	applyHTTP2ServerConfig(srv, cfg.http2Opts)
	return srv
}

// ListenAndServe starts the HTTP server with Slowloris-safe defaults and graceful
// SIGINT/SIGTERM shutdown.
func ListenAndServe(addr string, handler http.Handler, opts ...ServerOption) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return ListenAndServeContext(ctx, addr, handler, opts...)
}

// ListenAndServeContext starts the HTTP server (and optional pprof debug server)
// and shuts down gracefully when ctx is canceled.
func ListenAndServeContext(ctx context.Context, addr string, handler http.Handler, opts ...ServerOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := buildServerConfig(opts)
	srv := NewServer(addr, handler, opts...)

	var debugSrv *http.Server
	if cfg.debugAddr != "" {
		mux := http.NewServeMux()
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
		debugSrv = &http.Server{
			Addr:              cfg.debugAddr,
			Handler:           mux,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      60 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    64 << 10,
		}
		go func() {
			_ = debugSrv.ListenAndServe()
		}()
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		if debugSrv != nil {
			_ = debugSrv.Close()
		}
		return err
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), cfg.shutdownTimeout)
		defer cancel()
		err := srv.Shutdown(shutCtx)
		if debugSrv != nil {
			_ = debugSrv.Shutdown(shutCtx)
		}
		if srvErr := <-errCh; srvErr != nil && err == nil {
			err = srvErr
		}
		return err
	}
}
