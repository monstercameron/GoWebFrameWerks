package mcpserver

import (
	"context"
	"testing"
)

// TestFWSnapshotIncludeScreenshotIsNeverSilentlyIgnored checks that fw_snapshot
// never returns success for includeScreenshot=true without an image. A runtime
// that cannot capture screenshots gets FW-MCP-SCREENSHOT-UNSUPPORTED instead of a
// snapshot that quietly lacks the requested field.
func TestFWSnapshotIncludeScreenshotIsNeverSilentlyIgnored(t *testing.T) {
	const shot = "data:image/png;base64,AAAA"
	cases := []struct {
		name           string
		includeShot    bool
		runtimeShot    string
		wantOK         bool
		wantCode       string
		wantScreenshot string
	}{
		{
			name:        "screenshot not requested and none returned",
			includeShot: false,
			runtimeShot: "",
			wantOK:      true,
		},
		{
			name:           "screenshot requested and returned",
			includeShot:    true,
			runtimeShot:    shot,
			wantOK:         true,
			wantScreenshot: shot,
		},
		{
			name:        "screenshot requested but runtime returned none",
			includeShot: true,
			runtimeShot: "",
			wantOK:      false,
			wantCode:    "FW-MCP-SCREENSHOT-UNSUPPORTED",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := &mockObserveHub{
				snapshotFn: func(_ context.Context, sessionID string, includeScreenshot bool) (DOMSnapshot, error) {
					if includeScreenshot != tc.includeShot {
						t.Errorf("runtime got includeScreenshot=%v, want %v", includeScreenshot, tc.includeShot)
					}
					return DOMSnapshot{SessionID: sessionID, Route: "/", RefCount: 1, Screenshot: tc.runtimeShot}, nil
				},
			}
			_, h := newObserveTestServer(t, hub)

			resp, _, env := callObserveTool(t, h, 1, "fw_snapshot", map[string]any{
				"sessionId":         "tab-1",
				"includeScreenshot": tc.includeShot,
			})
			if resp.Error != nil {
				t.Fatalf("got rpc error %+v, want a tool result", resp.Error)
			}
			if env["ok"] != tc.wantOK {
				t.Fatalf("got ok=%v, want %v (env=%+v)", env["ok"], tc.wantOK, env)
			}
			if !tc.wantOK {
				if env["code"] != tc.wantCode {
					t.Fatalf("got code=%v, want %s (env=%+v)", env["code"], tc.wantCode, env)
				}
				return
			}
			data, _ := env["data"].(map[string]any)
			if got, _ := data["screenshot"].(string); got != tc.wantScreenshot {
				t.Fatalf("got screenshot=%q, want %q", got, tc.wantScreenshot)
			}
		})
	}
}
