//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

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
	refs.sizes = mf.Sizes
	return fsys, refs, &mf
}

type readinessState struct {
	mu      sync.Mutex
	refresh sync.Mutex
	results []ReadinessResult
	checked time.Time
}

func (s *readinessState) snapshot(cfg handlerConfig, parent context.Context) ReadinessSnapshot {
	s.mu.Lock()
	stale := time.Since(s.checked) >= time.Second
	s.mu.Unlock()
	if stale {
		s.refresh.Lock()
		s.mu.Lock()
		stale = time.Since(s.checked) >= time.Second
		s.mu.Unlock()
		if stale {
			results := make([]ReadinessResult, 0, len(cfg.readinessChecks))
			for _, check := range cfg.readinessChecks {
				ready := false
				if check.Check != nil {
					ctx, cancel := context.WithTimeout(parent, 250*time.Millisecond)
					done := make(chan error, 1)
					go func() { done <- check.Check(ctx) }()
					select {
					case err := <-done:
						ready = err == nil
					case <-ctx.Done():
					}
					cancel()
				}
				results = append(results, ReadinessResult{Name: check.Name, Required: check.Required, Ready: ready, CheckedAt: time.Now()})
			}
			s.mu.Lock()
			s.results, s.checked = results, time.Now()
			s.mu.Unlock()
		}
		s.refresh.Unlock()
	}
	s.mu.Lock()
	out := ReadinessSnapshot{Results: append([]ReadinessResult(nil), s.results...)}
	s.mu.Unlock()
	if cfg.draining != nil {
		out.Draining = cfg.draining()
	}
	return out
}

// Handler builds the production-hardened http.Handler serving SSR/CSR HTML,
// precompressed /_fw/assets/*, /_fw/rpc/*, health checks, and optional PWA routes.
func (a *App) Handler(opts ...HandlerOption) http.Handler {
	cfg := handlerConfig{
		ssrMode:       SSRStream,
		nonceFn:       defaultCSPNonce,
		streamTimeout: defaultStreamTimeout,
		preWasmSwap:   true,
		security:      defaultSecurityHeaders(),
		compression:   compressionDefaults,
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
	readiness := &readinessState{}
	compiledCSP := cfg.security.csp.compile(cfg.imagePreviews)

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

	a.builds.set(cfg.rolling.buildVersion, cfg.rolling.toleratedBuilds)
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
		if cfg.resolvedPeer {
			rpcOpts = append(rpcOpts, rpc.WithResolvedPeer())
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

	earlyLinks := earlyHintLinksFor(opts, assets, a.clientLoadMode())
	publicCache := publicCachePolicyFor(opts)
	exporter := newPrerenderExporter(a, &cfg, compiledCSP, assets, effectiveBuild)
	prerendered := newPrerenderedSite(a, &cfg, assets, effectiveBuild)
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if cfg.resolvedPeer {
			r = r.WithContext(peerctx.WithSSRLookup(r.Context()))
		}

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
			snapshot := readiness.snapshot(cfg, r.Context())
			status := http.StatusOK
			for _, result := range snapshot.Results {
				if result.Required && !result.Ready {
					status = http.StatusServiceUnavailable
				}
			}
			if snapshot.Draining {
				status = http.StatusServiceUnavailable
			}
			if cfg.readinessObserver != nil {
				cfg.readinessObserver(snapshot)
			}
			if status == http.StatusServiceUnavailable {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"status":"not_ready"}`))
			} else {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"status":"ready"}`))
			}
			return
		}

		if cfg.pwaCfg != nil {
			if p == "/manifest.webmanifest" {
				w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
				if w.Header().Get("Cache-Control") == "" {
					w.Header().Set("Cache-Control", "no-cache")
				}
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(manifestBytes)
				return
			}
			if p == "/sw.js" {
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
				if w.Header().Get("Cache-Control") == "" {
					w.Header().Set("Cache-Control", "no-cache")
				}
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
			if a.serveExternalCSS(w, r, strings.TrimPrefix(p, "/_fw/assets/")) {
				return
			}
			serveAssetWithFallback(w, r, assetsFS, cfg.rolling.prevAssets, strings.TrimPrefix(p, "/_fw/assets/"))
			return
		}

		if !cfg.compression.off && serveEncodedPublicFile(w, r, cfg.publicFiles, p, cfg.coiEnabled, cfg.coepMode, publicCache) {
			return
		}
		if servePublicFile(w, r, cfg.publicFiles, p, cfg.coiEnabled, cfg.coepMode, publicCache) {
			return
		}
		// Browsers ask for /favicon.ico on every page whether or not it is linked.
		// Without a favicon file (checked above) the answer is 204, not a 404 that
		// the router logs as a missing route. An application route registered at
		// this exact path still renders.
		if p == "/favicon.ico" && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !slices.Contains(a.mux.Patterns(), p) {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if exporter.serve(w, r) {
			return
		}

		if len(earlyLinks) > 0 && r.Method == http.MethodGet {
			w = newEarlyHintWriter(w, r, earlyLinks)
		}
		cw := &cacheControlWriter{ResponseWriter: w}
		w = cw
		reqID := resolveRequestID(r)
		ctx := WithRequestID(r.Context(), reqID)
		r = r.WithContext(ctx)
		w.Header().Set(HeaderFWRequestID, reqID)

		if prerendered.serve(w, r) {
			return
		}

		nonce := cfg.nonceFn(r)
		applyContentPolicyHeaders(w.Header(), compiledCSP.forPath(p), nonce)
		cfg.security.applyPageHeaders(w.Header(), r, a.contentLanguage(r, cfg.security), cfg.coiEnabled, cfg.coepMode)
		if w.Header().Get("Cache-Control") == "" {
			w.Header().Set("Cache-Control", "no-cache")
		}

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
				if writeSSROverload(w, err) {
					return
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
			if res.shell {
				w.Header().Set("Cache-Control", "no-store")
			}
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
		if err != nil && !cw.wroteHeader && !writeSSROverload(w, err) {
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
	if !cfg.compression.off {
		handler = compressResponses(cfg.compression.level)(handler)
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

// applySecurityHeaders writes the default security header set for a page: the
// content policy and the page headers from defaultSecurityHeaders. Handlers
// that have an app configuration call applyContentPolicyHeaders and then
// securityHeaders.applyPageHeaders instead, so the configured values are not
// overwritten by these defaults.
func applySecurityHeaders(h http.Header, nonce string, coi bool, coep COEPMode) {
	applyContentPolicyHeaders(h, defaultCSPPolicy(), nonce)
	defaultSecurityHeaders().applyPageHeaders(h, nil, "", coi, coep)
}

// applyContentPolicyHeaders writes the Content-Security-Policy, nosniff and
// Referrer-Policy headers for a page. The policy is rendered with the request
// nonce, so the SSR cache can swap the nonce for a placeholder and back.
func applyContentPolicyHeaders(h http.Header, policy cspPolicy, nonce string) {
	h.Set("Content-Security-Policy", policy.render(nonce))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
}

// writeSSROverload answers an SSR admission rejection with a bounded 503 and
// Retry-After, and reports whether err was such a rejection. The body is fixed
// text so limiter details never leak to clients. A data-free shell fallback is
// offered only through WithSSRShellFallback, handled before this runs.
func writeSSROverload(w http.ResponseWriter, err error) bool {
	var oe *ssrOverloadError
	if !errors.As(err, &oe) {
		return false
	}
	w.Header().Set("Retry-After", "1")
	http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	return true
}
