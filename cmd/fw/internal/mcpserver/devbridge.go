package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// ErrDevServerOffline indicates that no live loopback dev server is reachable
// via .fw/dev.json.
var ErrDevServerOffline = errors.New("dev server is offline")

// maxBridgeResponse bounds one dev server response. A full-page screenshot is
// by far the largest.
const maxBridgeResponse = 64 * 1024 * 1024

// DevDiscovery holds the parsed and loopback-validated metadata from .fw/dev.json.
type DevDiscovery struct {
	Addr      string `json:"addr"`
	MCPURL    string `json:"mcpUrl,omitempty"`
	MCPToken  string `json:"mcpToken"`
	PID       int    `json:"pid"`
	StartedAt string `json:"startedAt"`
}

// DiscoverDevFile reads and validates .fw/dev.json from projectDir using os.Root,
// rejecting any non-loopback target host.
func DiscoverDevFile(projectDir string) (DevDiscovery, error) {
	if projectDir == "" {
		return DevDiscovery{}, fmt.Errorf("%w: empty project directory", ErrDevServerOffline)
	}

	root, err := os.OpenRoot(projectDir)
	if err != nil {
		return DevDiscovery{}, fmt.Errorf("%w: open project root: %v", ErrDevServerOffline, err)
	}
	defer root.Close()

	raw, err := root.ReadFile(".fw/dev.json")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DevDiscovery{}, fmt.Errorf("%w: .fw/dev.json not found", ErrDevServerOffline)
		}
		return DevDiscovery{}, fmt.Errorf("read .fw/dev.json: %w", err)
	}

	var disc DevDiscovery
	if err := json.Unmarshal(raw, &disc); err != nil {
		return DevDiscovery{}, fmt.Errorf("parse .fw/dev.json: %w", err)
	}

	if disc.MCPURL != "" {
		u, err := url.Parse(disc.MCPURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || !isAllowedLoopbackHost(u.Host) {
			return DevDiscovery{}, fmt.Errorf("non-loopback mcpUrl %q rejected", disc.MCPURL)
		}
		if disc.Addr == "" {
			disc.Addr = u.Host
		}
	}

	if disc.Addr != "" {
		addrHost := disc.Addr
		if strings.Contains(addrHost, "://") {
			u, err := url.Parse(addrHost)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || !isAllowedLoopbackHost(u.Host) {
				return DevDiscovery{}, fmt.Errorf("non-loopback addr %q rejected", disc.Addr)
			}
			addrHost = u.Host
		} else if !isAllowedLoopbackHost(addrHost) {
			return DevDiscovery{}, fmt.Errorf("non-loopback addr %q rejected", disc.Addr)
		}
		if disc.MCPURL == "" {
			disc.MCPURL = "http://" + addrHost + "/_fw/mcp"
		}
	}

	if disc.MCPURL == "" {
		return DevDiscovery{}, errors.New("invalid .fw/dev.json: missing addr and mcpUrl")
	}
	if disc.MCPToken == "" {
		return DevDiscovery{}, errors.New("invalid .fw/dev.json: missing mcpToken")
	}

	return disc, nil
}

// RemoteHub implements RuntimeHub by lazily discovering .fw/dev.json on each
// call and proxying live runtime requests over loopback HTTP to /_fw/mcp.
type RemoteHub struct {
	projectDir string
	client     *http.Client
	// slow serves calls that legitimately take long, such as starting a browser.
	slow   *http.Client
	nextID atomic.Int64
}

var _ RuntimeHub = (*RemoteHub)(nil)

// RemoteToolError is a failed tool call on the dev server. It keeps the tool's
// whole failure envelope, with the canonical code readable through FWCode.
type RemoteToolError struct {
	Code      string
	Message   string
	Hint      string
	Retryable bool
	Details   map[string]any
}

// Error returns "CODE: message".
func (e *RemoteToolError) Error() string { return e.Code + ": " + e.Message }

// FWCode returns the canonical code the dev server's tool reported.
func (e *RemoteToolError) FWCode() string { return e.Code }

// NewRemoteHub constructs a RemoteHub that lazily discovers .fw/dev.json under
// projectDir and proxies RuntimeHub calls to the running dev server's /_fw/mcp.
func NewRemoteHub(projectDir string) *RemoteHub {
	return &RemoteHub{
		projectDir: projectDir,
		client:     &http.Client{Timeout: 5 * time.Second},
		slow:       &http.Client{Timeout: 2 * time.Minute},
	}
}

// Status implements RuntimeHub.
func (h *RemoteHub) Status() RuntimeStatus {
	var res struct {
		Contents []struct {
			Text string `json:"text"`
		} `json:"contents"`
	}
	if err := h.callJSONRPC(context.Background(), "resources/read", map[string]any{
		"uri": "fw://status",
	}, &res); err != nil || len(res.Contents) == 0 {
		return RuntimeStatus{Running: false, BuildStatus: "offline"}
	}
	var st RuntimeStatus
	if err := json.Unmarshal([]byte(res.Contents[0].Text), &st); err != nil {
		return RuntimeStatus{Running: false, BuildStatus: "offline"}
	}
	return st
}

// Sessions implements RuntimeHub.
func (h *RemoteHub) Sessions() []SessionInfo {
	var data struct {
		Sessions []SessionInfo `json:"sessions"`
	}
	if err := h.callTool(context.Background(), "fw_session_list", map[string]any{}, &data); err != nil {
		return nil
	}
	return data.Sessions
}

// Signals implements RuntimeHub.
func (h *RemoteHub) Signals(sessionID string) ([]SignalSnapshot, error) {
	var data struct {
		Signals []SignalSnapshot `json:"signals"`
	}
	args := map[string]any{}
	if sessionID != "" {
		args["sessionId"] = sessionID
	}
	if err := h.callTool(context.Background(), "fw_signal_list", args, &data); err != nil {
		return nil, err
	}
	return data.Signals, nil
}

// GetSignal implements RuntimeHub.
func (h *RemoteHub) GetSignal(sessionID, key string) (SignalSnapshot, error) {
	var sig SignalSnapshot
	args := map[string]any{"key": key}
	if sessionID != "" {
		args["sessionId"] = sessionID
	}
	if err := h.callTool(context.Background(), "fw_signal_get", args, &sig); err != nil {
		return SignalSnapshot{}, err
	}
	return sig, nil
}

// SetSignal implements RuntimeHub.
func (h *RemoteHub) SetSignal(ctx context.Context, sessionID, key string, value any) (SignalSnapshot, error) {
	var sig SignalSnapshot
	args := map[string]any{
		"key":   key,
		"value": value,
	}
	if sessionID != "" {
		args["sessionId"] = sessionID
	}
	if err := h.callMutatingTool(ctx, "fw_signal_set", args, &sig); err != nil {
		return SignalSnapshot{}, err
	}
	return sig, nil
}

// OwnerTree implements RuntimeHub.
func (h *RemoteHub) OwnerTree(sessionID string) (OwnerNode, error) {
	var tree OwnerNode
	args := map[string]any{}
	if sessionID != "" {
		args["sessionId"] = sessionID
	}
	if err := h.callTool(context.Background(), "fw_owner_tree", args, &tree); err != nil {
		return OwnerNode{}, err
	}
	return tree, nil
}

// Navigate implements RuntimeHub.
func (h *RemoteHub) Navigate(ctx context.Context, sessionID, targetURL string) error {
	args := map[string]any{"url": targetURL}
	if sessionID != "" {
		args["sessionId"] = sessionID
	}
	return h.callMutatingTool(ctx, "fw_navigate", args, nil)
}

// Reload implements RuntimeHub.
func (h *RemoteHub) Reload(ctx context.Context, sessionID string, hard bool) error {
	args := map[string]any{"hard": hard}
	if sessionID != "" {
		args["sessionId"] = sessionID
	}
	return h.callMutatingTool(ctx, "fw_reload", args, nil)
}

// CausalTrace implements RuntimeHub.
func (h *RemoteHub) CausalTrace(sessionID string) ([]CausalEvent, error) {
	var data struct {
		Events []CausalEvent `json:"events"`
	}
	args := map[string]any{}
	if sessionID != "" {
		args["sessionId"] = sessionID
	}
	if err := h.callTool(context.Background(), "fw_trace_causal", args, &data); err != nil {
		return nil, err
	}
	return data.Events, nil
}

// CrashReport implements RuntimeHub.
func (h *RemoteHub) CrashReport(sessionID string) (*CrashReport, error) {
	var data struct {
		Crash *CrashReport `json:"crash"`
	}
	args := map[string]any{}
	if sessionID != "" {
		args["sessionId"] = sessionID
	}
	if err := h.callTool(context.Background(), "fw_crash_report", args, &data); err != nil {
		return nil, err
	}
	return data.Crash, nil
}

func (h *RemoteHub) callMutatingTool(ctx context.Context, name string, args map[string]any, out any) error {
	return h.callMutatingToolWith(ctx, h.client, name, args, out)
}

func (h *RemoteHub) callMutatingToolWith(ctx context.Context, client *http.Client, name string, args map[string]any, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var lease Lease
	if err := h.callToolWith(ctx, client, "fw_lease_acquire", map[string]any{
		"holder": "fw-mcp-bridge",
		"reason": "remote runtime bridge: " + name,
		"ttlSec": 30,
	}, &lease); err != nil {
		return err
	}
	defer func() {
		if lease.LeaseID != "" {
			_ = h.callTool(context.Background(), "fw_lease_release", map[string]any{
				"leaseId": lease.LeaseID,
			}, nil)
		}
	}()

	callArgs := make(map[string]any, len(args)+1)
	for k, v := range args {
		callArgs[k] = v
	}
	callArgs["leaseId"] = lease.LeaseID
	return h.callToolWith(ctx, client, name, callArgs, out)
}

func (h *RemoteHub) callTool(ctx context.Context, name string, args map[string]any, out any) error {
	return h.callToolWith(ctx, h.client, name, args, out)
}

func (h *RemoteHub) callToolWith(ctx context.Context, client *http.Client, name string, args map[string]any, out any) error {
	var res mcpToolCallResult
	if err := h.callJSONRPCWith(ctx, client, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	}, &res); err != nil {
		return err
	}
	if len(res.Content) == 0 {
		if res.IsError {
			return fmt.Errorf("mcp tool %s failed", name)
		}
		return nil
	}

	raw := []byte(res.Content[0].Text)
	if res.IsError {
		var fail ToolFailure
		if err := json.Unmarshal(raw, &fail); err == nil && fail.Message != "" {
			return &RemoteToolError{Code: fail.Code, Message: fail.Message, Hint: fail.Hint, Retryable: fail.Retryable, Details: fail.Details}
		}
		return fmt.Errorf("mcp tool %s failed: %s", name, res.Content[0].Text)
	}

	if out == nil {
		return nil
	}
	var env struct {
		OK   bool            `json:"ok"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("decode %s envelope: %w", name, err)
	}
	if len(env.Data) == 0 {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("decode %s data: %w", name, err)
	}
	return nil
}

func (h *RemoteHub) callJSONRPC(ctx context.Context, method string, params any, out any) error {
	return h.callJSONRPCWith(ctx, h.client, method, params, out)
}

func (h *RemoteHub) callJSONRPCWith(ctx context.Context, client *http.Client, method string, params any, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	disc, err := DiscoverDevFile(h.projectDir)
	if err != nil {
		return err
	}

	id := h.nextID.Add(1)
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, disc.MCPURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDevServerOffline, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+disc.MCPToken)

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDevServerOffline, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBridgeResponse))
	if err != nil {
		return fmt.Errorf("read /_fw/mcp response: %w", err)
	}

	var rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		if resp.StatusCode >= 400 {
			return fmt.Errorf("mcp bridge http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		return fmt.Errorf("decode /_fw/mcp response: %w", err)
	}

	if rpcResp.Error != nil {
		if rpcResp.Error.Code == CodeDevServerOffline {
			return fmt.Errorf("%w: %s", ErrDevServerOffline, rpcResp.Error.Message)
		}
		return fmt.Errorf("%s (code %d)", rpcResp.Error.Message, rpcResp.Error.Code)
	}

	if resp.StatusCode >= 400 {
		return fmt.Errorf("mcp bridge http %d", resp.StatusCode)
	}
	if out != nil && len(rpcResp.Result) > 0 {
		if err := json.Unmarshal(rpcResp.Result, out); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
	}
	return nil
}

var (
	_ BrowserHub      = (*RemoteHub)(nil)
	_ AgentObserveHub = (*RemoteHub)(nil)
)

// OpenBrowser implements BrowserHub by asking the dev server to start a browser.
func (h *RemoteHub) OpenBrowser(ctx context.Context, req BrowserOpenRequest) (BrowserInfo, error) {
	args := map[string]any{}
	if req.URL != "" {
		args["url"] = req.URL
	}
	if req.Viewport != nil {
		args["viewport"] = map[string]any{"width": req.Viewport.Width, "height": req.Viewport.Height}
	}
	if req.Locale != "" {
		args["locale"] = req.Locale
	}
	if req.ColorScheme != "" {
		args["colorScheme"] = req.ColorScheme
	}
	if req.SameContext != "" {
		args["sameContext"] = req.SameContext
	}
	if req.ReducedMotion {
		args["reducedMotion"] = true
	}
	if req.TimeoutMs > 0 {
		args["timeoutMs"] = req.TimeoutMs
	}
	var info BrowserInfo
	if err := h.callMutatingToolWith(ctx, h.slow, "fw_browser_open", args, &info); err != nil {
		return BrowserInfo{}, err
	}
	return info, nil
}

// CloseBrowser implements BrowserHub.
func (h *RemoteHub) CloseBrowser(ctx context.Context, sessionID string) error {
	return h.callMutatingToolWith(ctx, h.slow, "fw_browser_close", map[string]any{"sessionId": sessionID}, nil)
}

// ListBrowsers implements BrowserHub.
func (h *RemoteHub) ListBrowsers(ctx context.Context) ([]BrowserInfo, error) {
	var data struct {
		Browsers []BrowserInfo `json:"browsers"`
	}
	if err := h.callTool(ctx, "fw_browser_list", map[string]any{}, &data); err != nil {
		return nil, err
	}
	return data.Browsers, nil
}

func sessionArgs(sessionID string, args map[string]any) map[string]any {
	if sessionID != "" {
		args["sessionId"] = sessionID
	}
	return args
}

// Inspect implements AgentInspectHub through the dev server.
func (h *RemoteHub) Inspect(ctx context.Context, sessionID string) (InspectSnapshot, error) {
	var snap InspectSnapshot
	err := h.callToolWith(ctx, h.slow, "fw_inspect", sessionArgs(sessionID, map[string]any{}), &snap)
	return snap, err
}

// Snapshot implements AgentSnapshotHub through the dev server.
func (h *RemoteHub) Snapshot(ctx context.Context, sessionID string, includeScreenshot bool) (DOMSnapshot, error) {
	var snap DOMSnapshot
	args := sessionArgs(sessionID, map[string]any{"includeScreenshot": includeScreenshot})
	err := h.callToolWith(ctx, h.slow, "fw_snapshot", args, &snap)
	return snap, err
}

// Why implements AgentWhyHub through the dev server. A target of the form
// "ref:e1" is sent as a ref, anything else as a selector.
func (h *RemoteHub) Why(ctx context.Context, sessionID, target string) (WhyExplanation, error) {
	args := map[string]any{}
	if ref, ok := strings.CutPrefix(target, "ref:"); ok {
		args["ref"] = ref
	} else {
		args["selector"] = target
	}
	var exp WhyExplanation
	err := h.callToolWith(ctx, h.slow, "fw_why", sessionArgs(sessionID, args), &exp)
	return exp, err
}

// Drive implements AgentDriveHub through the dev server.
func (h *RemoteHub) Drive(ctx context.Context, sessionID string, actions []DriveAction) (DriveResult, error) {
	var res DriveResult
	err := h.callMutatingToolWith(ctx, h.slow, "fw_drive", sessionArgs(sessionID, map[string]any{"actions": actions}), &res)
	return res, err
}

// Profile implements AgentProfileHub through the dev server.
func (h *RemoteHub) Profile(ctx context.Context, sessionID string, opts ProfileRequest) (ProfileReport, error) {
	args := sessionArgs(sessionID, map[string]any{"reset": opts.Reset, "topN": opts.TopN})
	var rep ProfileReport
	if len(opts.Actions) > 0 {
		args["actions"] = opts.Actions
		err := h.callMutatingToolWith(ctx, h.slow, "fw_profile", args, &rep)
		return rep, err
	}
	err := h.callToolWith(ctx, h.slow, "fw_profile", args, &rep)
	return rep, err
}
