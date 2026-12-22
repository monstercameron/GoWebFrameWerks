//go:build !js || !wasm

package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"syscall"
	"time"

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
	assets            fs.FS
	publicFiles       fs.FS
	compression       compressionSettings
	ssrMode           SSRMode
	hasSSRMode        bool
	nonceFn           func(*http.Request) string
	coiEnabled        bool
	imagePreviews     bool
	coepMode          COEPMode
	trustedOrigins    []string
	resolvedPeer      bool
	streamTimeout     time.Duration
	preWasmSwap       bool
	hasPreWasmSwap    bool
	pwaCfg            *pwa.ServerConfig
	logger            *slog.Logger
	livePath          string
	readyPath         string
	readinessChecks   []ReadinessCheck
	draining          func() bool
	readinessObserver func(ReadinessSnapshot)
	observer          Observer
	middlewares       []func(http.Handler) http.Handler
	h3Liveness        HTTP3Liveness
	rolling           rollingDeployConfig
	maintenance       maintenanceConfig
	security          securityHeaders
	// prerendered is the export WithPrerendered serves.
	prerendered fs.FS
}

// ReadinessCheck describes a dependency probe. Optional failures are reported
// to snapshots but do not make the application unready.
type ReadinessCheck struct {
	Name     string
	Required bool
	Check    func(context.Context) error
}

// ReadinessResult is a credential-free observation of one dependency check.
type ReadinessResult struct {
	Name      string
	Required  bool
	Ready     bool
	CheckedAt time.Time
}

// ReadinessSnapshot reports cached dependency observations and drain state.
type ReadinessSnapshot struct {
	Results  []ReadinessResult
	Draining bool
}

// WithDraining reports the process as unready while the supplied function returns true.
func WithDraining(draining func() bool) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) { c.draining = draining })
}

// WithReadinessObserver receives safe snapshots after readiness probes.
func WithReadinessObserver(observer func(ReadinessSnapshot)) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) { c.readinessObserver = observer })
}

// WithReadinessChecks adds dependency probes to the configured readiness path.
func WithReadinessChecks(checks ...ReadinessCheck) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) { c.readinessChecks = append(c.readinessChecks, checks...) })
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
	SRI   map[string]string `json:"sri"`
	Sizes map[string]int64  `json:"sizes"`
}

// WithAssets configures the static asset filesystem served at /_fw/assets/*.
// If fsys contains a single "dist/" root without a root fw-manifest.json,
// "dist/" is stripped automatically. If fw-manifest.json is present, hashed
// asset paths, SRI hashes, and buildHash are wired automatically.
func WithAssets(fsys fs.FS) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.assets = devAssets(fsys)
	})
}

// WithPublicFiles serves application public files from fsys at their URL
// paths, so a stylesheet's url("fonts/x.woff2") resolves as it does in dev and
// in the static export (fw export copies the same app.publicDir). Relative
// paths are preserved. Only GET and HEAD requests for existing regular files
// are served; hidden files, debug/symbol artifacts, "/", "/index.html" and
// anything under the reserved /_fw/ namespace fall through to the application.
// A public file takes precedence over an application route with the same path,
// so keep public names distinct from routes. Responses revalidate on every
// request because these files are not content-hashed.
func WithPublicFiles(fsys fs.FS) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.publicFiles = fsys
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

// WithImagePreviews adds img-src 'self' blob: to the Content-Security-Policy so
// h.ImagePreview can show a dropped or pasted image (h.PreviewURL). The default
// policy has no img-src and blocks blob: images; the directive is added only
// when this option is set. An application that writes its own policy needs the
// same directive.
func WithImagePreviews() HandlerOption {
	return handlerOptFn(func(c *handlerConfig) { c.imagePreviews = true })
}

// WithResolvedPeer makes the RPC handler use the endpoint validated by
// ResolvePeer for its cross-origin check, Call.ClientAddr and security log
// records (rpc.WithResolvedPeer). It is off by default and has no effect on a
// request that ResolvePeer did not resolve, so ResolvePeer must wrap the
// handler. It does not change the rate limiter; see ResolvedPeerKeyFunc.
func WithResolvedPeer() HandlerOption {
	return handlerOptFn(func(c *handlerConfig) { c.resolvedPeer = true })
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
	if warnDevChecks {
		// A plain go build keeps the development checks on for every render.
		slog.Default().Warn("development checks are enabled in this server build; build the server with -tags=production", "addr", addr)
	}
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
