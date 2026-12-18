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
	nextID     atomic.Int64
}

var _ RuntimeHub = (*RemoteHub)(nil)

// NewRemoteHub constructs a RemoteHub that lazily discovers .fw/dev.json under
// projectDir and proxies RuntimeHub calls to the running dev server's /_fw/mcp.
func NewRemoteHub(projectDir string) *RemoteHub {
	return &RemoteHub{
		projectDir: projectDir,
		client:     &http.Client{Timeout: 5 * time.Second},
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
	if ctx == nil {
		ctx = context.Background()
	}
	var lease Lease
	if err := h.callTool(ctx, "fw_lease_acquire", map[string]any{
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
	return h.callTool(ctx, name, callArgs, out)
}

func (h *RemoteHub) callTool(ctx context.Context, name string, args map[string]any, out any) error {
	var res mcpToolCallResult
	if err := h.callJSONRPC(ctx, "tools/call", map[string]any{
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
			return fmt.Errorf("%s: %s", fail.Code, fail.Message)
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

	resp, err := h.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDevServerOffline, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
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
