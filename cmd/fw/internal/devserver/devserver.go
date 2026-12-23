// Package devserver provides the in-process live-reload dev server,
// strict-CSP proxy, AgentHub runtime bridge, and embedded MCP HTTP endpoint.
package devserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

// ErrPortOrLockConflict indicates a port, file lock, or singleton conflict (exit code 5).
var ErrPortOrLockConflict = errors.New("dev server port or lock conflict")

// Event describes a devserver lifecycle or build event.
type Event struct {
	Type        string            `json:"type"`
	BuildHash   string            `json:"buildHash,omitempty"`
	DurationMs  int64             `json:"durationMs,omitempty"`
	Diagnostics []diag.Diagnostic `json:"diagnostics,omitempty"`
	Message     string            `json:"message,omitempty"`
	Files       []string          `json:"files,omitempty"`
}

// Options configures `fw dev`.
type Options struct {
	ProjectDir   string
	Config       config.Config
	JSONStream   bool
	FastNoDwarf  bool
	ProdParity   bool
	UpstreamAddr string
	BuildFunc    func(context.Context) (builder.BuildResult, error)
	OnEvent      func(Event)

	// PreviewAddr, when non-empty, starts a second listener (for example
	// "0.0.0.0:3001") for testing on other devices. It serves only application
	// pages and their built assets: MCP, dev events, the agent socket, the dev
	// client, the session token, and state snapshots are never served on it,
	// and it does not check the Host header, so a phone on the local network
	// can reach it. Empty (the default) keeps the server loopback-only.
	// Preview pages are plain HTTP on a LAN address, so browsers treat them as
	// insecure contexts: service workers and crypto.subtle are unavailable.
	PreviewAddr string

	// OpenBrowser starts one managed headless browser on the app once the
	// server is listening (fw dev --browser). A failure is reported as a
	// "browser-error" event and does not stop the server.
	OpenBrowser bool
	// BrowserExecutable overrides browser discovery; empty means FW_CHROME or the usual locations.
	BrowserExecutable string
	// BrowserProfileRoot holds managed browsers' temporary profiles; empty means <temp dir>/fw-browsers.
	BrowserProfileRoot string
}

// Server is the in-process GoWebFrameWerks dev server.
type Server struct {
	opts         Options
	mcpToken     string
	browserToken string
	hub          *AgentHub
	mcpSrv       *mcpserver.Server
	watcher      *watchCoordinator
	browsers     *BrowserManager
	upstream     *upstreamManager
	mux          *http.ServeMux

	mu          sync.Mutex
	httpSrv     *http.Server
	previewSrv  *http.Server
	releaseLock func()
	addr        string
	port        int
}

// New constructs a Server with dual 256-bit CSPRNG tokens, AgentHub, MCP
// handler, and strict-CSP dev proxy. It is directly testable via httptest.NewServer(s.Handler()).
func New(opts Options) (*Server, error) {
	if opts.Config.SchemaVersion == 0 {
		opts.Config = config.Default()
	}
	mcpTok, err := generateToken256()
	if err != nil {
		return nil, err
	}
	browserTok, err := generateToken256()
	if err != nil {
		return nil, err
	}

	addr := opts.Config.Dev.Addr
	if addr == "" {
		addr = "127.0.0.1:3000"
	}
	_, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)

	hub := NewAgentHub(browserTok, addr, port, os.Getpid())

	s := &Server{
		opts:         opts,
		mcpToken:     mcpTok,
		browserToken: browserTok,
		hub:          hub,
		addr:         addr,
		port:         port,
		mux:          http.NewServeMux(),
	}

	if opts.UpstreamAddr == "" && hasGoPackageFiles(opts.ProjectDir, opts.Config.App.ServerPkg) {
		s.upstream = newUpstreamManager(opts.ProjectDir, opts.Config.App.ServerPkg)
		s.upstream.distDir = opts.Config.App.OutDir
	}
	hub.upstream = s.upstream

	s.watcher = newWatchCoordinator(opts.ProjectDir, opts.Config.Dev.DebounceMs, func(buildCtx context.Context) {
		s.runBuild(buildCtx)
	})
	s.watcher.paths = projectWatchPaths(opts.ProjectDir, opts.Config)
	s.watcher.onWatchError = func(err error) {
		s.emitEvent(Event{Type: "watch-error", Message: "cannot watch the project, so changes may not start a build: " + err.Error()})
	}
	s.watcher.SetCSSReloadHandler(func(files []string) {
		s.hub.BroadcastWS(map[string]any{
			"type":  "css-reload",
			"files": files,
			"ts":    time.Now().UnixMilli(),
		})
		s.emitEvent(Event{
			Type:  "css-reload",
			Files: files,
		})
	})

	s.mcpSrv = mcpserver.New(mcpserver.Options{
		ProjectDir: opts.ProjectDir,
		Config:     opts.Config,
		MCPToken:   mcpTok,
		Runtime:    hub,
		OnMutate: func() {
			if s.watcher != nil {
				s.watcher.Coalesce(250 * time.Millisecond)
			}
		},
	})

	s.browsers = NewBrowserManager(BrowserManagerOptions{
		Hub:         hub,
		BaseURL:     s.baseURL,
		Max:         opts.Config.Dev.MaxBrowsers,
		Executable:  opts.BrowserExecutable,
		ProfileRoot: opts.BrowserProfileRoot,
		ArtifactDir: filepath.Join(opts.ProjectDir, ".fw", "matrix"),
		OnEvent:     s.emitEvent,
	})
	hub.browsers = s.browsers
	hub.projectDir = opts.ProjectDir

	s.registerRoutes()
	return s, nil
}

// baseURL returns the dev server's origin as listening (or configured, before Start).
func (s *Server) baseURL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return "http://" + s.addr
}

// Browsers returns the manager of the headless browsers this server owns.
func (s *Server) Browsers() *BrowserManager { return s.browsers }

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/_fw/dev/client.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(ClientJS))
	})
	s.mux.HandleFunc("/_fw/dev/overlay.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(OverlayCSS))
	})
	s.mux.HandleFunc("/_fw/assets/", s.serveAssets)
	s.mux.HandleFunc("/_fw/dev/events", s.hub.HandleSSE)
	s.mux.HandleFunc("/_fw/agent-ws", s.hub.HandleAgentWS)

	if s.opts.Config.Dev.MCP {
		s.mux.Handle("/_fw/mcp", s.mcpSrv.HTTPHandler())
	}

	s.mux.Handle("/", s.appProxy(s.browserToken, s.addr, s.opts.Config.Dev.StateSnapshot))
}

// serveAssets serves files from the dev build output directory under /_fw/assets/.
func (s *Server) serveAssets(w http.ResponseWriter, r *http.Request) {
	outDir := builder.DevOutDir(s.opts.ProjectDir)
	serveDistAsset(w, r, s.opts.ProjectDir, outDir, strings.TrimPrefix(r.URL.Path, "/_fw/assets/"), s.opts.Config.Security.CrossOriginIsolation)
}

// upstreamURL returns the address of the application server, or "" when none is known.
func (s *Server) upstreamURL() string {
	if s.opts.UpstreamAddr != "" {
		return s.opts.UpstreamAddr
	}
	if s.upstream != nil {
		return s.upstream.TargetURL()
	}
	return ""
}

// upstreamStarting reports whether a managed application server is starting or restarting.
func (s *Server) upstreamStarting() bool {
	return s.upstream != nil && s.upstream.Starting()
}

// appProxy returns the handler for application pages. devHost and browserToken
// feed the dev CSP and the dev meta tags; an empty browserToken emits no dev markers.
func (s *Server) appProxy(browserToken, devHost string, stateSnapshot bool) http.Handler {
	csrMode := strings.EqualFold(strings.TrimSpace(s.opts.Config.Features.SSRMode), "csr")
	return s.buildFailureHandler(newAppProxyHandlerWithCSR(
		s.upstreamURL,
		s.upstreamStarting,
		s.opts.ProjectDir,
		s.opts.Config.App.PublicDir,
		builder.DevOutDir(s.opts.ProjectDir),
		browserToken,
		devHost,
		s.opts.Config.Security.StrictCSP,
		csrMode,
		stateSnapshot,
		s.opts.Config.Security.CrossOriginIsolation,
		s.pageStatus,
	), browserToken, devHost)
}

// pageStatus is the build state for the pages fw dev answers itself while no app
// server is up. A client-only app that was built before in this run keeps its
// last good build when a later build fails, and shows the error over it.
func (s *Server) pageStatus() (state, message string) {
	if s.hub == nil {
		return "", ""
	}
	state, message = s.hub.BuildStatus()
	if state == "error" && s.upstream == nil {
		select {
		case <-s.hub.builtSignal():
			return "ready", ""
		default:
		}
	}
	return state, message
}

// buildFailureHandler answers a page request with 500 and the failure when no
// app server is up and the last build or server start failed. Without this the
// request could get the shell of an earlier run, which hides the error. Other
// requests, such as public files and assets, still reach next.
func (s *Server) buildFailureHandler(next http.Handler, browserToken, devHost string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.upstreamURL() == "" && isDevDocumentRequest(r) {
			state, msg := s.pageStatus()
			if state != "error" {
				msg = s.upstream.StartupFailure() // still true until the next start
			}
			if state == "error" || msg != "" {
				sec := s.opts.Config.Security
				serveFallbackHTML(w, r, http.StatusInternalServerError, buildDevStatusHTML("error", msg), browserToken, devHost, sec.StrictCSP, s.opts.Config.Dev.StateSnapshot, sec.CrossOriginIsolation)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// devOnlyRoutes lists the roots the dev mux registers that the preview
// listener must never serve: the dev client, overlay and event stream under
// /_fw/dev, the agent socket, and MCP. A request matches a root when its
// cleaned path equals the root or lies below it.
func devOnlyRoutes() []string {
	return []string{"/_fw/dev", "/_fw/agent-ws", "/_fw/mcp"}
}

// isDevOnlyPath reports whether the cleaned request path is one of devOnlyRoutes
// or lies below one.
func isDevOnlyPath(cleaned string) bool {
	for _, root := range devOnlyRoutes() {
		if cleaned == root || strings.HasPrefix(cleaned, root+"/") {
			return true
		}
	}
	return false
}

// previewHandler is the handler for the preview listener. Built assets under
// /_fw/assets/ are served locally. Dev-only routes (devOnlyRoutes) are 404.
// Every other request, including application routes such as /_fw/rpc/, goes
// to the application server. The application proxy gets no session token and
// no state snapshot flag, so nothing from the dev session reaches preview clients.
// Matching uses the decoded, cleaned path, so percent-encoded or
// doubled-slash spellings of a dev route are refused too.
func (s *Server) previewHandler(devHost string) http.Handler {
	app := s.appProxy("", devHost, false)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleaned := path.Clean("/" + r.URL.Path)
		if isDevOnlyPath(cleaned) {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(cleaned, "/_fw/assets/") {
			s.serveAssets(w, r)
			return
		}
		app.ServeHTTP(w, r)
	})
}

// Handler returns the root http.Handler for the dev server, wrapped with
// loopback Host header validation to prevent DNS rebinding attacks.
func (s *Server) Handler() http.Handler {
	return loopbackHostMiddleware(s.mux)
}

func loopbackHostMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedLoopbackHost(r.Host) {
			http.Error(w, "forbidden Host header", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isAllowedLoopbackHost(host string) bool {
	if host == "" {
		return false
	}
	h := host
	if strings.Contains(h, ":") {
		parsedHost, _, err := net.SplitHostPort(h)
		if err != nil {
			// A bare IPv6 literal such as "::1" has colons but no port; SplitHostPort
			// rejects it, so accept it directly when it parses as an IP.
			ip := net.ParseIP(strings.Trim(h, "[]"))
			return ip != nil && ip.IsLoopback()
		}
		h = parsedHost
	}
	switch strings.ToLower(h) {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

// Hub returns the server's AgentHub.
func (s *Server) Hub() *AgentHub {
	return s.hub
}

// MCPServer returns the embedded MCP server instance.
func (s *Server) MCPServer() *mcpserver.Server {
	return s.mcpSrv
}

// MCPToken returns the 256-bit MCP bearer token (stored only in .fw/dev.json).
func (s *Server) MCPToken() string {
	return s.mcpToken
}

// BrowserSessionToken returns the 256-bit browser dev-session token.
func (s *Server) BrowserSessionToken() string {
	return s.browserToken
}

// CancelBuild immediately cancels any in-flight Wasm build.
func (s *Server) CancelBuild() {
	if s.watcher != nil {
		s.watcher.CancelBuild()
	}
}

// TriggerBuild runs a debounced/cancellable dev Wasm build.
func (s *Server) TriggerBuild(ctx context.Context) {
	s.runBuild(ctx)
}

func (s *Server) clientPkg() string {
	if s.opts.Config.App.ClientPkg != "" {
		return s.opts.Config.App.ClientPkg
	}
	return "./cmd/client"
}

func (s *Server) runBuild(ctx context.Context) {
	start := time.Now()
	s.hub.SetBuildState("building", "", 0, nil)
	s.emitEvent(Event{Type: "build-start"})

	var (
		res builder.BuildResult
		err error
	)
	if s.opts.BuildFunc != nil {
		res, err = s.opts.BuildFunc(ctx)
	} else if hasGoPackageFiles(s.opts.ProjectDir, s.clientPkg()) {
		if twVet, vetErr := tools.RunTWVet(s.opts.ProjectDir); vetErr != nil {
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{Code: "FW-VET-TW-CLASS", Severity: "error", Message: vetErr.Error()})
			err = vetErr
		} else if len(twVet.Diagnostics) > 0 {
			res.Diagnostics = append(res.Diagnostics, twVet.Diagnostics...)
			err = errors.New("invalid css/tw class token(s) detected")
		} else {
			res, err = builder.BuildWasm(ctx, builder.BuildOptions{
				ProjectDir:  s.opts.ProjectDir,
				OutDir:      builder.DevOutDir(s.opts.ProjectDir),
				Config:      s.opts.Config,
				Profile:     builder.ProfileDev,
				FastNoDwarf: s.opts.FastNoDwarf,
			})
		}
	}
	if ctx.Err() != nil {
		s.hub.SetBuildState("canceled", "", time.Since(start).Milliseconds(), nil)
		s.emitEvent(Event{Type: "build-canceled"})
		return
	}
	dur := time.Since(start).Milliseconds()
	if err != nil {
		s.buildFailed(start, res.Diagnostics, err)
		return
	}

	if s.upstream != nil {
		if upErr := s.upstream.StartOrRestart(ctx); upErr != nil {
			if ctx.Err() != nil {
				s.hub.SetBuildState("canceled", "", time.Since(start).Milliseconds(), nil)
				s.emitEvent(Event{Type: "build-canceled"})
				return
			}
			s.buildFailed(start, upstreamDiagnostics(upErr), upErr)
			return
		}
	}

	s.watcher.BuildFinished(false)
	s.hub.SetBuildState("ready", res.BuildHash, dur, nil)
	wasmURL := "/_fw/assets/" + res.WasmFile
	if res.WasmFile == "" {
		wasmURL = ""
	}
	s.hub.BroadcastSSE("build-ok", map[string]any{
		"ok":            true,
		"buildHash":     res.BuildHash,
		"wasmURL":       wasmURL,
		"preserveState": s.opts.Config.Dev.StateSnapshot,
	})
	s.emitEvent(Event{Type: "build-ok", BuildHash: res.BuildHash, DurationMs: dur})
}

// buildFailed reports a failed build or server start to the hub, the pages and
// the terminal, and lets the watcher retry on the next change.
func (s *Server) buildFailed(start time.Time, diags []diag.Diagnostic, err error) {
	diags = builder.FailureDiagnostics(diags, err)
	dur := time.Since(start).Milliseconds()
	// The payload is stored before the state says "error", so whoever sees the
	// state also gets the reason.
	s.hub.BroadcastBuildError(map[string]any{
		"ok":          false,
		"diagnostics": diags,
		"message":     err.Error(),
	})
	s.hub.SetBuildState("error", "", dur, diags)
	s.emitEvent(Event{Type: "build-error", DurationMs: dur, Diagnostics: diags, Message: err.Error()})
	s.watcher.BuildFinished(true)
}

func (s *Server) emitEvent(ev Event) {
	if s.opts.OnEvent != nil {
		s.opts.OnEvent(ev)
	}
}

// Start binds the loopback TCP listener, acquires .fw/dev.lock, writes .fw/dev.json,
// runs the fsnotify watcher, triggers the initial build, and blocks until ctx is canceled.
func (s *Server) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("%w: listen %s: %v", ErrPortOrLockConflict, s.addr, err)
	}
	tcpAddr, _ := ln.Addr().(*net.TCPAddr)
	port := s.port
	if tcpAddr != nil {
		port = tcpAddr.Port
		s.mu.Lock()
		s.addr = ln.Addr().String()
		s.port = port
		s.mu.Unlock()
	}
	s.hub.mu.Lock()
	s.hub.addr = s.addr
	s.hub.port = port
	s.hub.mu.Unlock()

	releaseLock, err := acquireLock(s.opts.ProjectDir, os.Getpid(), port)
	if err != nil {
		_ = ln.Close()
		return err
	}

	s.browsers.reopen()
	// A crashed earlier run may have left a browser or its profile behind; only
	// profiles whose lock names a dead owner are touched.
	if n := s.browsers.CleanStale(); n > 0 {
		s.emitEvent(Event{Type: "browser-cleanup", Message: fmt.Sprintf("removed %d stale browser profile(s)", n)})
	}

	if err := writeDevJSON(s.opts.ProjectDir, DevRuntimeInfo{
		PID:        os.Getpid(),
		Port:       port,
		Addr:       s.addr,
		MCPToken:   s.mcpToken,
		StartedAt:  time.Now().UTC().Format(time.RFC3339),
		ProjectDir: s.opts.ProjectDir,
	}); err != nil {
		releaseLock()
		_ = ln.Close()
		return err
	}

	var previewLn net.Listener
	var previewSrv *http.Server
	if s.opts.PreviewAddr != "" {
		previewLn, err = net.Listen("tcp", s.opts.PreviewAddr)
		if err != nil {
			releaseLock()
			_ = ln.Close()
			removeDevJSON(s.opts.ProjectDir)
			return fmt.Errorf("%w: preview listen %s: %v", ErrPortOrLockConflict, s.opts.PreviewAddr, err)
		}
		previewSrv = &http.Server{
			Handler:           s.previewHandler(previewLn.Addr().String()),
			ReadHeaderTimeout: 5 * time.Second,
		}
	}

	httpSrv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	s.mu.Lock()
	s.httpSrv = httpSrv
	s.previewSrv = previewSrv
	s.releaseLock = releaseLock
	s.mu.Unlock()

	if previewSrv != nil {
		s.emitEvent(Event{Type: "preview-ready", Message: previewLn.Addr().String()})
		go func() {
			if err := previewSrv.Serve(previewLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.emitEvent(Event{Type: "preview-error", Message: err.Error()})
			}
		}()
	}

	watchCtx, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()

	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		if err := s.watcher.Run(watchCtx); err != nil {
			s.watcher.watchError(err)
		}
	}()
	// A change the first build does not see must reach the watcher.
	select {
	case <-s.watcher.ready:
	case <-watchDone:
	}

	willBuild := s.opts.BuildFunc != nil || hasGoPackageFiles(s.opts.ProjectDir, s.clientPkg()) || s.upstream != nil
	s.hub.markBuildExpected(willBuild)
	if willBuild {
		s.watcher.startBuild(watchCtx)
	}

	srvErr := make(chan error, 1)
	go func() {
		err := httpSrv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		srvErr <- err
	}()

	var openWG sync.WaitGroup
	if s.opts.OpenBrowser {
		openWG.Add(1)
		go func() {
			defer openWG.Done()
			// The browser opens once the first build has succeeded, so its first
			// load gets a bundle (#180). A failed build keeps it closed until one succeeds.
			select {
			case <-s.hub.builtSignal():
			case <-ctx.Done():
				return
			}
			info, err := s.browsers.Open(ctx, mcpserver.BrowserOpenRequest{})
			if err != nil {
				s.emitEvent(Event{Type: "browser-error", Message: err.Error()})
				return
			}
			s.emitEvent(Event{Type: "browser-ready", Message: info.SessionID})
		}()
	}

	select {
	case <-ctx.Done():
		cancelWatch()
		_ = s.Close()
		openWG.Wait()
		<-watchDone
		return <-srvErr
	case err := <-srvErr:
		cancelWatch()
		_ = s.Close()
		openWG.Wait()
		<-watchDone
		return err
	}
}

// Close stops the managed browsers, shuts down the HTTP server, cancels any
// active builds, stops any supervised upstream server, and unlinks .fw/dev.json and .fw/dev.lock.
func (s *Server) Close() error {
	// Browsers first: their pages hold agent sockets that the HTTP shutdown waits on.
	if s.browsers != nil {
		// The rest of the shutdown goes on; what a browser left behind is reported.
		if err := s.browsers.CloseAll(); err != nil {
			s.emitEvent(Event{Type: "browser-error", Message: err.Error()})
		}
	}
	// Debug sessions (fw_debug_*) are dlv processes this server owns.
	if s.mcpSrv != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		s.mcpSrv.Close(stopCtx)
		cancel()
	}
	s.CancelBuild()
	if s.watcher != nil {
		s.watcher.Wait()
	}
	if s.upstream != nil {
		s.upstream.Stop()
	}
	s.mu.Lock()
	httpSrv := s.httpSrv
	s.httpSrv = nil
	previewSrv := s.previewSrv
	s.previewSrv = nil
	release := s.releaseLock
	s.releaseLock = nil
	s.mu.Unlock()

	var err error
	if httpSrv != nil || previewSrv != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if httpSrv != nil {
			err = httpSrv.Shutdown(shutCtx)
		}
		if previewSrv != nil {
			if perr := previewSrv.Shutdown(shutCtx); err == nil {
				err = perr
			}
		}
		cancel()
	}
	removeDevJSON(s.opts.ProjectDir)
	if release != nil {
		release()
	}
	return err
}

// Run starts the dev server until ctx is canceled.
func Run(ctx context.Context, opts Options) error {
	srv, err := New(opts)
	if err != nil {
		return err
	}
	return srv.Start(ctx)
}
