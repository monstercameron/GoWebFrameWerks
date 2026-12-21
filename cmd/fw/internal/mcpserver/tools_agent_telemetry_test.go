package mcpserver

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

type mockTelemetryHub struct {
	baseOnlyRuntimeHub

	console    telemetry.ConsoleQuery
	network    telemetry.NetworkQuery
	wait       telemetry.WaitRequest
	shot       telemetry.ScreenshotRequest
	waitErr    error
	shotErr    error
	waitCalled bool
}

var _ AgentTelemetryHub = (*mockTelemetryHub)(nil)

func (m *mockTelemetryHub) Console(_ context.Context, sid string, q telemetry.ConsoleQuery) (telemetry.ConsoleResult, error) {
	m.console = q
	return telemetry.ConsoleResult{SessionID: sid, Source: "cdp", LastSeq: 7}, nil
}

func (m *mockTelemetryHub) Network(_ context.Context, sid string, q telemetry.NetworkQuery) (telemetry.NetworkResult, error) {
	m.network = q
	return telemetry.NetworkResult{SessionID: sid, Source: "page", LastSeq: 3}, nil
}

func (m *mockTelemetryHub) WaitFor(_ context.Context, sid string, req telemetry.WaitRequest) (telemetry.WaitResult, error) {
	m.wait, m.waitCalled = req, true
	if m.waitErr != nil {
		return telemetry.WaitResult{}, m.waitErr
	}
	return telemetry.WaitResult{SessionID: sid, Condition: req.Condition, Matched: true, ElapsedMs: 12}, nil
}

func (m *mockTelemetryHub) Screenshot(_ context.Context, sid string, req telemetry.ScreenshotRequest) (telemetry.ScreenshotResult, error) {
	m.shot = req
	if m.shotErr != nil {
		return telemetry.ScreenshotResult{}, m.shotErr
	}
	return telemetry.ScreenshotResult{SessionID: sid, Source: "cdp", Format: "png", Data: "AAAA"}, nil
}

func TestAgentTelemetryToolsPassArguments(t *testing.T) {
	hub := &mockTelemetryHub{}
	_, h := newObserveTestServer(t, hub)

	resp, _, env := callObserveTool(t, h, 1, "fw_console", map[string]any{"sessionId": "s1", "level": "warn", "source": "csp", "since": 4, "limit": 20})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_console failed: %+v %+v", resp.Error, env)
	}
	if want := (telemetry.ConsoleQuery{Level: "warn", Source: "csp", Since: 4, Limit: 20}); hub.console != want {
		t.Errorf("hub got %+v, want %+v", hub.console, want)
	}
	if data := env["data"].(map[string]any); data["entries"] == nil || data["lastSeq"] != float64(7) {
		t.Errorf("fw_console data = %v, want an entries array and lastSeq 7", data)
	}

	resp, _, env = callObserveTool(t, h, 2, "fw_network", map[string]any{"filter": "Cart", "failed": true, "includeBodies": true, "includeHeaders": true, "since": 1, "limit": 5})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_network failed: %+v %+v", resp.Error, env)
	}
	if want := (telemetry.NetworkQuery{Since: 1, Filter: "Cart", Failed: true, Limit: 5, IncludeBodies: true, IncludeHeaders: true}); hub.network != want {
		t.Errorf("hub got %+v, want %+v", hub.network, want)
	}

	resp, _, env = callObserveTool(t, h, 3, "fw_wait_for", map[string]any{"condition": "signalEquals", "key": "count", "value": 3, "timeoutMs": 500})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_wait_for failed: %+v %+v", resp.Error, env)
	}
	want := telemetry.WaitRequest{Condition: "signalEquals", Key: "count", Value: float64(3), TimeoutMs: 500}
	if !reflect.DeepEqual(hub.wait, want) {
		t.Errorf("hub got %+v, want %+v", hub.wait, want)
	}

	resp, _, env = callObserveTool(t, h, 4, "fw_screenshot", map[string]any{"selector": " #box ", "fullPage": true})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_screenshot failed: %+v %+v", resp.Error, env)
	}
	if want := (telemetry.ScreenshotRequest{Selector: "#box", FullPage: true}); hub.shot != want {
		t.Errorf("hub got %+v, want %+v", hub.shot, want)
	}
}

func TestAgentTelemetryToolsRejectBadInput(t *testing.T) {
	hub := &mockTelemetryHub{}
	_, h := newObserveTestServer(t, hub)
	tests := []struct {
		name     string
		tool     string
		args     map[string]any
		wantCode string
	}{
		{"console level", "fw_console", map[string]any{"level": "fatal"}, "FW-MCP-INVALID-PARAMS"},
		{"console source", "fw_console", map[string]any{"source": "css"}, "FW-MCP-INVALID-PARAMS"},
		{"wait unknown condition", "fw_wait_for", map[string]any{"condition": "sleep"}, "FW-TELEMETRY-WAIT-INVALID"},
		{"wait no condition", "fw_wait_for", map[string]any{}, "FW-TELEMETRY-WAIT-INVALID"},
		{"wait selector missing", "fw_wait_for", map[string]any{"condition": "selectorVisible"}, "FW-TELEMETRY-WAIT-INVALID"},
		{"wait text missing", "fw_wait_for", map[string]any{"condition": "textPresent"}, "FW-TELEMETRY-WAIT-INVALID"},
		{"wait key missing", "fw_wait_for", map[string]any{"condition": "signalEquals"}, "FW-TELEMETRY-WAIT-INVALID"},
		{"wait console empty", "fw_wait_for", map[string]any{"condition": "consoleMatch"}, "FW-TELEMETRY-WAIT-INVALID"},
		{"wait too long", "fw_wait_for", map[string]any{"condition": "networkIdle", "timeoutMs": 200000}, "FW-TELEMETRY-WAIT-INVALID"},
		{"wait negative", "fw_wait_for", map[string]any{"condition": "networkIdle", "quietMs": -1}, "FW-TELEMETRY-WAIT-INVALID"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, env := callObserveTool(t, h, 1, tc.tool, tc.args)
			if env["ok"] != false || env["code"] != tc.wantCode {
				t.Errorf("%s = %v, want code %s", tc.tool, env, tc.wantCode)
			}
		})
	}
	if hub.waitCalled {
		t.Error("the hub was called for an invalid fw_wait_for")
	}
}

func TestAgentTelemetryToolsKeepHubCodes(t *testing.T) {
	hub := &mockTelemetryHub{
		waitErr: &telemetry.Error{Code: telemetry.CodeWaitTimeout, Message: "condition networkIdle did not hold within 100ms"},
		shotErr: errors.New("session s1 is a tab a person opened"),
	}
	_, h := newObserveTestServer(t, hub)
	_, _, env := callObserveTool(t, h, 1, "fw_wait_for", map[string]any{"condition": "networkIdle"})
	if env["code"] != "FW-TELEMETRY-WAIT-TIMEOUT" {
		t.Errorf("fw_wait_for timeout = %v, want code FW-TELEMETRY-WAIT-TIMEOUT", env)
	}
	_, _, env = callObserveTool(t, h, 2, "fw_screenshot", map[string]any{})
	if env["code"] != "FW-MCP-SCREENSHOT" {
		t.Errorf("fw_screenshot error = %v, want the fallback code FW-MCP-SCREENSHOT", env)
	}
}
