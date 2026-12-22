// Package mcpserver implements the GoWebFrameWerks MCP control plane over
// newline-delimited JSON-RPC 2.0 (stdio) and loopback-secured Streamable HTTP.
package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

// Options configures `fw mcp` and the embedded `/_fw/mcp` handler.
type Options struct {
	ProjectDir string
	Config     config.Config
	In         io.Reader
	Out        io.Writer
	MCPToken   string
	Runtime    RuntimeHub
	OnMutate   func()
	// Debug configures the debug sessions of the fw_debug_* tools. Production
	// leaves it empty; tests point Dlv at a fake.
	Debug delve.ManagerOptions
}

type toolHandler func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError)

type toolDef struct {
	Name           string         `json:"name"`
	Description    string         `json:"description"`
	InputSchema    map[string]any `json:"inputSchema"`
	Mutates        bool           `json:"-"`
	SupportsDryRun bool           `json:"-"`
	Handler        toolHandler    `json:"-"`
}

type asyncJob struct {
	ID        string             `json:"jobId"`
	Tool      string             `json:"tool"`
	Status    string             `json:"status"`
	StartedAt string             `json:"startedAt"`
	EndedAt   string             `json:"endedAt,omitempty"`
	Result    *mcpToolCallResult `json:"result,omitempty"`
	Error     string             `json:"error,omitempty"`
	cancel    context.CancelFunc
}

// Server is the GoWebFrameWerks MCP server.
type Server struct {
	opts               Options
	leases             *leaseManager
	tools              map[string]toolDef
	toolOrder          []string
	stdioLease         string
	stdioRenewInterval time.Duration

	mu          sync.Mutex
	jobs        map[string]*asyncJob
	inFlight    map[string]context.CancelFunc
	notifyOut   func(method string, params any)
	subscribers map[string]bool
	sse         *SSEBroker
	debug       debugState
}

// New constructs a configured MCP Server.
func New(opts Options) *Server {
	if opts.Config.SchemaVersion == 0 {
		if loaded, err := config.LoadProject(opts.ProjectDir, ""); err == nil {
			opts.Config = loaded
		} else {
			opts.Config = config.Default()
		}
	}
	s := &Server{
		opts:        opts,
		leases:      newLeaseManager(opts.ProjectDir),
		tools:       make(map[string]toolDef),
		jobs:        make(map[string]*asyncJob),
		inFlight:    make(map[string]context.CancelFunc),
		subscribers: make(map[string]bool),
		sse:         NewSSEBroker(),
	}
	s.notifyOut = s.sse.Broadcast
	s.registerConfigAndBuildTools()
	s.registerASTTools()
	s.registerRuntimeTools()
	s.registerServerLogTools()
	s.registerRecordingTools()
	s.registerI18nAndParallelTools()
	s.registerExtendedTools()
	s.registerReplayTools()
	s.registerHeadlessTools()
	s.registerAgentObserveTools()
	s.registerBrowserTools()
	s.registerEmulationTools()
	s.registerDebugTools()
	s.registerAgentDebugTools()
	s.registerAgentTelemetryTools()
	s.registerNetFaultTools()
	s.registerPerfTools()
	s.registerComponentTools()
	s.registerA11yTools()
	s.registerStylesTools()
	s.registerBrowserStateTools()
	s.registerAgentDXTools()
	s.registerSkillTools()
	return s
}

func (s *Server) registerTool(def toolDef) {
	if _, exists := s.tools[def.Name]; !exists {
		s.toolOrder = append(s.toolOrder, def.Name)
	}
	s.tools[def.Name] = def
}

// ServeStdio runs the newline-delimited JSON-RPC 2.0 MCP loop until EOF or ctx cancel.
func ServeStdio(ctx context.Context, opts Options) error {
	s := New(opts)
	return s.ServeStdio(ctx)
}

// RunStdio is an alias for ServeStdio.
func RunStdio(ctx context.Context, opts Options) error {
	return ServeStdio(ctx, opts)
}

// ServeStdio runs the newline-delimited JSON-RPC 2.0 loop on opts.In / opts.Out.
// Single-client stdio mode auto-acquires a session write lease and releases it on exit.
func (s *Server) ServeStdio(ctx context.Context) error {
	// ctx may already be cancelled when the loop returns, so the sessions are
	// stopped with a context of their own.
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.Close(stopCtx)
	}()
	if s.opts.Runtime == nil && s.opts.ProjectDir != "" {
		s.opts.Runtime = NewRemoteHub(s.opts.ProjectDir)
	}
	in := s.opts.In
	if in == nil {
		in = os.Stdin
	}
	out := s.opts.Out
	if out == nil {
		out = os.Stdout
	}

	lease, err, _ := s.leases.Acquire("stdio", "fw mcp stdio session", maxLeaseTTLSec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.stdioLease = lease.LeaseID
	renewInterval := s.stdioRenewInterval
	s.mu.Unlock()
	if renewInterval <= 0 {
		renewInterval = time.Duration(maxLeaseTTLSec/2) * time.Second
	}
	renewCtx, cancelRenew := context.WithCancel(ctx)
	renewStopped := make(chan struct{})
	go func() {
		defer close(renewStopped)
		ticker := time.NewTicker(renewInterval)
		defer ticker.Stop()
		for {
			select {
			case <-renewCtx.Done():
				return
			case <-ticker.C:
				s.mu.Lock()
				sid := s.stdioLease
				s.mu.Unlock()
				if sid != "" {
					_, _, _ = s.leases.Renew(sid, maxLeaseTTLSec)
				}
			}
		}
	}()
	defer func() {
		cancelRenew()
		<-renewStopped
		s.mu.Lock()
		sid := s.stdioLease
		s.stdioLease = ""
		s.mu.Unlock()
		if sid != "" {
			_ = s.leases.Release(sid)
		}
	}()

	var writeMu sync.Mutex
	writeJSON := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		writeMu.Lock()
		_, _ = out.Write(append(b, '\n'))
		writeMu.Unlock()
	}

	s.mu.Lock()
	s.notifyOut = func(method string, params any) {
		writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"method":  method,
			"params":  params,
		})
	}
	s.mu.Unlock()

	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	lineCh := make(chan []byte, 8)
	errCh := make(chan error, 1)
	go func() {
		defer close(lineCh)
		for scanner.Scan() {
			cp := append([]byte(nil), scanner.Bytes()...)
			lineCh <- cp
		}
		errCh <- scanner.Err()
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case line, ok := <-lineCh:
			if !ok {
				return <-errCh
			}
			if len(line) == 0 {
				continue
			}
			if resp := s.handleRawJSONRPC(ctx, line); resp != nil {
				writeJSON(resp)
			}
		}
	}
}

// HTTPHandler returns the loopback-secured Streamable HTTP MCP handler for /_fw/mcp.
func (s *Server) HTTPHandler() http.Handler {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var raw json.RawMessage
			dec := json.NewDecoder(io.LimitReader(r.Body, 4*1024*1024))
			if err := dec.Decode(&raw); err != nil {
				writeHTTPError(w, http.StatusBadRequest, CodeParseError, "invalid JSON-RPC payload")
				return
			}
			resp := s.handleRawJSONRPC(r.Context(), raw)
			if resp == nil {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(resp)

		case http.MethodGet:
			// Streamable HTTP SSE channel for notifications/keepalive.
			s.sse.ServeHTTP(w, r)

		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)

		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	return s.securityMiddleware(h)
}

func (s *Server) handleRawJSONRPC(ctx context.Context, raw []byte) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: CodeParseError, Message: "parse error"},
		}
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		id := req.ID
		if len(id) == 0 {
			id = json.RawMessage("null")
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: CodeInvalidRequest, Message: "invalid JSON-RPC 2.0 request"},
		}
	}

	// Notifications (no id) do not return a response.
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	if isNotification {
		s.handleNotification(req.Method, req.Params)
		return nil
	}

	reqCtx, cancel := context.WithCancel(ctx)
	reqKey := string(req.ID)
	s.mu.Lock()
	s.inFlight[reqKey] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.inFlight, reqKey)
		s.mu.Unlock()
	}()

	res, rpcErr := s.dispatch(reqCtx, req.Method, req.Params)
	if rpcErr != nil {
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}
	}
	return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
}

func (s *Server) handleNotification(method string, params json.RawMessage) {
	switch method {
	case "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(params, &p) == nil && len(p.RequestID) > 0 {
			s.mu.Lock()
			cancel := s.inFlight[string(p.RequestID)]
			s.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
	}
}

func (s *Server) dispatch(ctx context.Context, method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{"subscribe": true, "listChanged": false},
				"prompts":   map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "fw-mcp",
				"version": "0.1.0",
			},
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		list := make([]toolDef, 0, len(s.toolOrder))
		for _, name := range s.toolOrder {
			list = append(list, s.tools[name])
		}
		return map[string]any{"tools": list}, nil

	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
			Meta      struct {
				ProgressToken any `json:"progressToken,omitempty"`
			} `json:"_meta,omitempty"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &rpcError{Code: CodeInvalidParams, Message: "invalid tools/call params"}
		}
		td, ok := s.tools[p.Name]
		if !ok {
			return nil, &rpcError{Code: CodeMethodNotFound, Message: fmt.Sprintf("unknown tool %q", p.Name)}
		}
		if p.Arguments == nil {
			p.Arguments = map[string]any{}
		}
		dryRun, _ := p.Arguments["dryRun"].(bool)
		dryRunExempt := td.SupportsDryRun && dryRun
		if td.Mutates && !dryRunExempt {
			leaseID, _ := p.Arguments["leaseId"].(string)
			s.mu.Lock()
			stdioLeaseID := s.stdioLease
			s.mu.Unlock()
			if leaseID == "" && stdioLeaseID != "" {
				leaseID = stdioLeaseID
				if _, err, code := s.leases.Renew(leaseID, maxLeaseTTLSec); err != nil && code == CodeLeaseRequired {
					if renewed, acqErr, _ := s.leases.Acquire("stdio", "fw mcp stdio session", maxLeaseTTLSec); acqErr == nil {
						s.mu.Lock()
						s.stdioLease = renewed.LeaseID
						s.mu.Unlock()
						leaseID = renewed.LeaseID
					}
				}
			}
			if code, err := s.leases.Require(leaseID); err != nil {
				return nil, &rpcError{Code: code, Message: err.Error()}
			}
		}
		if p.Meta.ProgressToken != nil {
			s.emitProgress(p.Meta.ProgressToken, 0, 1, "starting "+p.Name)
		}
		res, rpcErr := td.Handler(ctx, p.Arguments)
		if p.Meta.ProgressToken != nil {
			s.emitProgress(p.Meta.ProgressToken, 1, 1, "completed "+p.Name)
		}
		if td.Mutates && !dryRunExempt && rpcErr == nil && !res.IsError && s.opts.OnMutate != nil {
			s.opts.OnMutate()
		}
		return res, rpcErr

	case "resources/list":
		return map[string]any{"resources": s.listResources()}, nil

	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.URI == "" {
			return nil, &rpcError{Code: CodeInvalidParams, Message: "resources/read requires uri"}
		}
		return s.readResource(ctx, p.URI)

	case "resources/subscribe":
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.URI == "" {
			return nil, &rpcError{Code: CodeInvalidParams, Message: "resources/subscribe requires uri"}
		}
		s.mu.Lock()
		s.subscribers[p.URI] = true
		s.mu.Unlock()
		return map[string]any{}, nil

	case "prompts/list":
		return map[string]any{"prompts": listPrompts()}, nil

	case "prompts/get":
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
			return nil, &rpcError{Code: CodeInvalidParams, Message: "prompts/get requires name"}
		}
		return getPrompt(p.Name, p.Arguments)

	default:
		return nil, &rpcError{Code: CodeMethodNotFound, Message: fmt.Sprintf("method %q not found", method)}
	}
}

func (s *Server) emitProgress(token any, progress, total float64, msg string) {
	s.mu.Lock()
	fn := s.notifyOut
	s.mu.Unlock()
	if fn != nil {
		fn("notifications/progress", map[string]any{
			"progressToken": token,
			"progress":      progress,
			"total":         total,
			"message":       msg,
		})
	}
}

func (s *Server) openProjectRoot() (*os.Root, error) {
	dir := s.opts.ProjectDir
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(dir)
}

func (s *Server) currentConfig() (config.Config, string, error) {
	if s.opts.ProjectDir != "" {
		cfgPath := filepath.Join(s.opts.ProjectDir, "fw.json")
		if _, err := os.Stat(cfgPath); err == nil {
			cfg, err := config.LoadProject(s.opts.ProjectDir, cfgPath)
			if err != nil {
				return config.Config{}, "", err
			}
			return cfg, config.Revision(cfg), nil
		}
	}
	s.mu.Lock()
	cfg := s.opts.Config
	s.mu.Unlock()
	if cfg.SchemaVersion == 0 {
		cfg = config.Default()
	}
	return cfg, config.Revision(cfg), nil
}

func (s *Server) saveConfig(cfg config.Config) (string, error) {
	if err := config.Validate(cfg); err != nil {
		return "", err
	}
	if s.opts.ProjectDir != "" {
		if err := config.Save(filepath.Join(s.opts.ProjectDir, "fw.json"), cfg); err != nil {
			return "", err
		}
	}
	s.mu.Lock()
	s.opts.Config = cfg
	s.mu.Unlock()
	return config.Revision(cfg), nil
}

var _ = errors.New
