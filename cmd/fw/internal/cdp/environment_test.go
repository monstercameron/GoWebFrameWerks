package cdp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestApplyEnvironmentSendsOnlyTheDifference checks every transition calls the
// protocol for the fields that differ, and removes an override that goes back
// to its zero value.
func TestApplyEnvironmentSendsOnlyTheDifference(t *testing.T) {
	got := make(chan command, 64)
	c := dialFake(t, func(f *fakeConn) {
		for {
			cmd, ok := f.readCommand()
			if !ok {
				return
			}
			got <- cmd
			f.result(cmd.ID, map[string]any{})
		}
	})
	s := c.Session("S1")
	full := Environment{
		Width: 375, Height: 812, DeviceScaleFactor: 2, Touch: true, ColorScheme: "dark", Contrast: "more",
		ReducedMotion: true, ForcedColors: true, Locale: "ar-EG", Timezone: "Africa/Cairo", CPUThrottle: 4,
		Network: NetworkOffline, VisionDeficiency: "protanopia",
	}
	for _, tc := range []struct {
		name     string
		from, to Environment
		methods  []string
		contains []string
	}{
		{"nothing", full, full, nil, nil},
		{"one feature", Environment{}, Environment{ColorScheme: "dark"}, []string{"Emulation.setEmulatedMedia"},
			[]string{`"name":"prefers-color-scheme"`, `"value":"dark"`}},
		{"everything", Environment{}, full, []string{
			"Emulation.setDeviceMetricsOverride", "Emulation.setTouchEmulationEnabled", "Emulation.setEmulatedMedia",
			"Emulation.setLocaleOverride", "Emulation.setUserAgentOverride", "Emulation.setTimezoneOverride",
			"Emulation.setCPUThrottlingRate", "Network.emulateNetworkConditions", "Emulation.setEmulatedVisionDeficiency",
		}, []string{`"width":375`, `"deviceScaleFactor":2`, `"acceptLanguage":"ar-EG"`, `"forced-colors"`, `"offline":true`}},
		{"back to nothing", full, Environment{}, []string{
			"Emulation.clearDeviceMetricsOverride", "Emulation.setTouchEmulationEnabled", "Emulation.setEmulatedMedia",
			"Emulation.setLocaleOverride", "Emulation.setUserAgentOverride", "Emulation.setTimezoneOverride",
			"Emulation.setCPUThrottlingRate", "Network.emulateNetworkConditions", "Emulation.setEmulatedVisionDeficiency",
		}, []string{`"features":[]`, `"locale":""`, `"timezoneId":""`, `"rate":1`, `"offline":false`, `"type":"none"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.ApplyEnvironment(ctx, tc.from, tc.to); err != nil {
				t.Fatalf("ApplyEnvironment: %v", err)
			}
			var methods []string
			var sent strings.Builder
			for range len(got) {
				cmd := <-got
				methods = append(methods, cmd.Method)
				raw, _ := json.Marshal(cmd.Params)
				sent.Write(raw)
			}
			if !slices.Equal(methods, tc.methods) {
				t.Errorf("got %v, want %v", methods, tc.methods)
			}
			for _, part := range tc.contains {
				if !strings.Contains(sent.String(), part) {
					t.Errorf("got params %s, want them to contain %s", sent.String(), part)
				}
			}
		})
	}
}
