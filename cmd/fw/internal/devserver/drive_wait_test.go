package devserver

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

func TestStepWaitRequest(t *testing.T) {
	tests := []struct {
		name string
		act  mcpserver.DriveAction
		want telemetry.WaitRequest
	}{
		{
			name: "default timeout",
			act:  mcpserver.DriveAction{Type: "waitFor", Condition: "selectorVisible", Selector: "#a"},
			want: telemetry.WaitRequest{Condition: "selectorVisible", Selector: "#a", TimeoutMs: 5000},
		},
		{
			name: "signal value is JSON",
			act:  mcpserver.DriveAction{Type: "waitFor", Condition: "signalEquals", SignalKey: "count", Value: "3", TimeoutMs: 200},
			want: telemetry.WaitRequest{Condition: "signalEquals", Key: "count", Value: float64(3), TimeoutMs: 200},
		},
		{
			name: "signal value that is not JSON stays text",
			act:  mcpserver.DriveAction{Type: "waitFor", Condition: "signalEquals", SignalKey: "name", Value: "ada"},
			want: telemetry.WaitRequest{Condition: "signalEquals", Key: "name", Value: "ada", TimeoutMs: 5000},
		},
		{
			name: "console and network fields",
			act:  mcpserver.DriveAction{Type: "waitFor", Condition: "consoleMatch", Level: "error", Contains: "x", QuietMs: 50, Text: "t"},
			want: telemetry.WaitRequest{Condition: "consoleMatch", Level: "error", Contains: "x", QuietMs: 50, Text: "t", TimeoutMs: 5000},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := stepWaitRequest(tc.act); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDriveBudget(t *testing.T) {
	wait := func(ms int) mcpserver.DriveAction {
		return mcpserver.DriveAction{Type: "waitFor", TimeoutMs: ms}
	}
	tests := []struct {
		name    string
		actions []mcpserver.DriveAction
		want    time.Duration
	}{
		{name: "no waits", actions: []mcpserver.DriveAction{{Type: "click", TimeoutMs: 9000}}, want: 15 * time.Second},
		{name: "waits add up", actions: []mcpserver.DriveAction{wait(20_000), {Type: "click"}, wait(0)}, want: 40 * time.Second},
		{name: "capped", actions: []mcpserver.DriveAction{wait(100_000), wait(100_000)}, want: maxDriveTimeout},
		{name: "huge timeout does not overflow", actions: []mcpserver.DriveAction{wait(int(^uint(0) >> 1))}, want: maxDriveTimeout},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := driveBudget(inPageDriveTimeout, tc.actions); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValidateWaitSteps(t *testing.T) {
	tests := []struct {
		name string
		act  mcpserver.DriveAction
		ok   bool
	}{
		{name: "other actions are not checked", act: mcpserver.DriveAction{Type: "click"}, ok: true},
		{name: "complete", act: mcpserver.DriveAction{Type: "waitFor", Condition: "networkIdle"}, ok: true},
		{name: "no condition", act: mcpserver.DriveAction{Type: "waitFor"}},
		{name: "unknown condition", act: mcpserver.DriveAction{Type: "waitFor", Condition: "later"}},
		{name: "missing field", act: mcpserver.DriveAction{Type: "waitFor", Condition: "signalEquals"}},
		{name: "timeout too long", act: mcpserver.DriveAction{Type: "waitFor", Condition: "networkIdle", TimeoutMs: 100_001}},
		{name: "negative timeout", act: mcpserver.DriveAction{Type: "waitFor", Condition: "networkIdle", TimeoutMs: -1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateWaitSteps([]mcpserver.DriveAction{{Type: "click"}, tc.act})
			if tc.ok {
				if err != nil {
					t.Errorf("got %v, want no error", err)
				}
				return
			}
			var coded interface{ FWCode() string }
			if !errors.As(err, &coded) || coded.FWCode() != telemetry.CodeWaitInvalid || !strings.HasPrefix(err.Error(), "action[1] waitFor: ") {
				t.Errorf("got %v, want %s naming action[1]", err, telemetry.CodeWaitInvalid)
			}
		})
	}
}

func TestWaitStepError(t *testing.T) {
	act := mcpserver.DriveAction{Type: "waitFor", Condition: "textPresent"}
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "coded", err: &telemetry.Error{Code: telemetry.CodeWaitTimeout, Message: "too slow"}, want: "[FW-TELEMETRY-WAIT-TIMEOUT] too slow"},
		{name: "overall deadline", err: fmt.Errorf("rpc: %w", context.DeadlineExceeded), want: "[FW-TELEMETRY-WAIT-TIMEOUT] condition textPresent was still waiting when fw_drive reached its overall time limit"},
		{name: "transport", err: errors.New("session has no active WebSocket connection"), want: "session has no active WebSocket connection"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := waitStepError(act, tc.err); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
