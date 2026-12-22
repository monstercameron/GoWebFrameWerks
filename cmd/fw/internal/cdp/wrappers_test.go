package cdp

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestTypedWrappersSendTheirProtocolCommands drives each typed wrapper against
// the fake endpoint and checks the method, the session it was sent on, and the
// parameters the protocol expects. Results come from the scripted server, so
// the wrappers' decoding is exercised too.
func TestTypedWrappersSendTheirProtocolCommands(t *testing.T) {
	record := make(chan command, 64)
	results := map[string]any{
		"WebAuthn.addVirtualAuthenticator": map[string]any{"authenticatorId": "A1"},
		"WebAuthn.getCredentials": map[string]any{"credentials": []any{
			map[string]any{"credentialId": "c1", "rpId": "example.test", "isResidentCredential": true, "signCount": 3},
		}},
		"Profiler.stop":           map[string]any{"profile": map[string]any{"nodes": []any{}}},
		"Network.getResponseBody": map[string]any{"body": "hi", "base64Encoded": false},
		"Runtime.queryObjects":    map[string]any{"objects": map[string]any{"objectId": "O9"}},
		"Target.createTarget":     map[string]any{"targetId": "T9"},
		"Network.getCookies":      map[string]any{"cookies": []any{map[string]any{"name": "sid"}}},
		"Target.getTargetInfo":    map[string]any{"targetInfo": map[string]any{"targetId": "T1"}},
	}
	c := dialFake(t, scriptedServer(results, record))
	s := c.Session("S1")
	ctx := context.Background()

	type wrapperCase struct {
		method, want string
		run          func() error
	}
	cases := []wrapperCase{
		{"Target.getTargetInfo", "", func() error {
			ti, err := s.CurrentTarget(ctx)
			if err == nil && ti.TargetID != "T1" {
				t.Errorf("CurrentTarget returned %q", ti.TargetID)
			}
			return err
		}},
		{"Target.setAutoAttach", `"waitForDebuggerOnStart":true`, func() error {
			return s.SetAutoAttach(ctx, true, "page")
		}},
		{"Runtime.runIfWaitingForDebugger", "", func() error { return s.RunIfWaitingForDebugger(ctx) }},
		{"Target.setAutoAttach", `"type":"service_worker"`, func() error {
			return c.SetBrowserAutoAttach(ctx, false, "service_worker")
		}},
		{"Overlay.highlightRect", `"outlineColor":{"r":249,"g":115,"b":22}`, func() error {
			return s.OverlayHighlightRect(ctx, 1, 2, 3, 4, Color{R: 249, G: 115, B: 22, A: 0.14}, Color{R: 249, G: 115, B: 22})
		}},
		{"Overlay.hideHighlight", "", func() error { return s.OverlayHideHighlight(ctx) }},
		{"Target.createTarget", `"url":"https://example.test/"`, func() error {
			id, err := c.CreateTarget(ctx, "https://example.test/", true)
			if err == nil && id != "T9" {
				t.Errorf("CreateTarget returned %q", id)
			}
			return err
		}},
		{"Target.closeTarget", `"targetId":"T9"`, func() error { return c.CloseTarget(ctx, "T9") }},
		{"Target.detachFromTarget", `"sessionId":"S1"`, func() error { return c.DetachFromTarget(ctx, "S1") }},
		{"Browser.setPermission", `"setting":"granted"`, func() error {
			return c.SetPermission(ctx, "https://example.test", "geolocation", "granted")
		}},
		{"Fetch.enable", `"requestStage":"Request"`, func() error {
			return s.FetchEnable(ctx, []FetchPattern{{URLPattern: "*", RequestStage: "Request"}})
		}},
		{"Fetch.disable", "", func() error { return s.FetchDisable(ctx) }},
		{"Fetch.continueRequest", `"requestId":"R1"`, func() error { return s.FetchContinueRequest(ctx, "R1") }},
		{"Fetch.failRequest", `"errorReason":"Failed"`, func() error { return s.FetchFailRequest(ctx, "R1", "Failed") }},
		{"Fetch.fulfillRequest", `"body":"aGk="`, func() error {
			return s.FetchFulfillRequest(ctx, FetchFulfill{RequestID: "R1", ResponseCode: 200,
				ResponseHeaders: []FetchHeader{{Name: "X", Value: "1"}}, Body: []byte("hi")})
		}},
		{"Network.emulateNetworkConditions", `"latency":0`, func() error {
			return s.NetworkEmulateConditions(ctx, true, 0, -1, -1)
		}},
		{"Network.getCookies", "", func() error {
			cookies, err := s.NetworkGetCookies(ctx)
			if err == nil && (len(cookies) != 1 || cookies[0].Name != "sid") {
				t.Errorf("NetworkGetCookies returned %+v", cookies)
			}
			return err
		}},
		{"Network.deleteCookies", `"domain":"example.test"`, func() error {
			return s.NetworkDeleteCookie(ctx, "sid", "example.test", "/")
		}},
		{"Network.getResponseBody", `"requestId":"R1"`, func() error {
			body, err := s.NetworkGetResponseBody(ctx, "R1")
			if err == nil && body.Body != "hi" {
				t.Errorf("NetworkGetResponseBody returned %q", body.Body)
			}
			return err
		}},
		{"Page.reload", "", func() error { return s.Reload(ctx) }},
		{"Page.addScriptToEvaluateOnNewDocument", `"source":"window.x=1"`, func() error {
			return s.AddScriptOnNewDocument(ctx, "window.x=1")
		}},
		{"Emulation.setGeolocationOverride", `"latitude":1.5`, func() error {
			return s.EmulationSetGeolocation(ctx, 1.5, 2.5, 10)
		}},
		{"Emulation.clearGeolocationOverride", "", func() error { return s.EmulationClearGeolocation(ctx) }},
		{"DeviceOrientation.setDeviceOrientationOverride", `"beta":2`, func() error {
			return s.DeviceOrientationSetOverride(ctx, 1, 2, 3)
		}},
		{"DeviceOrientation.clearDeviceOrientationOverride", "", func() error {
			return s.DeviceOrientationClearOverride(ctx)
		}},
		{"Runtime.queryObjects", `"prototypeObjectId":"P1"`, func() error {
			id, err := s.QueryObjects(ctx, "P1", "grp")
			if err == nil && id != "O9" {
				t.Errorf("QueryObjects returned %q", id)
			}
			return err
		}},
		{"Page.enable", "", func() error { return s.Enable(ctx, "Page") }},
		{"Performance.enable", "", func() error { return s.PerformanceEnable(ctx) }},
		{"Profiler.enable", "", func() error { return s.ProfilerEnable(ctx) }},
		{"Profiler.setSamplingInterval", `"interval":100`, func() error { return s.ProfilerSetSamplingInterval(ctx, 100) }},
		{"Profiler.start", "", func() error { return s.ProfilerStart(ctx) }},
		{"Profiler.stop", "", func() error {
			raw, err := s.ProfilerStop(ctx)
			if err == nil && !strings.Contains(string(raw), `"nodes"`) {
				t.Errorf("ProfilerStop returned %s", raw)
			}
			return err
		}},
		{"Profiler.disable", "", func() error { return s.ProfilerDisable(ctx) }},
		{"Tracing.start", `"transferMode":"ReturnAsStream"`, func() error {
			return s.TracingStart(ctx, []string{"devtools.timeline"})
		}},
		{"Tracing.end", "", func() error { return s.TracingEnd(ctx) }},
		{"WebAuthn.enable", `"enableUI":false`, func() error { return s.WebAuthnEnable(ctx, false) }},
		{"WebAuthn.addVirtualAuthenticator", `"automaticPresenceSimulation":true`, func() error {
			id, err := s.WebAuthnAddVirtualAuthenticator(ctx, VirtualAuthenticator{Protocol: "ctap2", Transport: "internal", HasResidentKey: true, AutomaticPresenceSimulation: true})
			if err == nil && id != "A1" {
				t.Errorf("WebAuthnAddVirtualAuthenticator returned %q", id)
			}
			return err
		}},
		{"WebAuthn.addVirtualAuthenticator", `"hasPrf":true`, func() error {
			_, err := s.WebAuthnAddVirtualAuthenticator(ctx, VirtualAuthenticator{Protocol: "ctap2", CTAP2Version: "ctap2_1", HasPRF: true})
			return err
		}},
		{"WebAuthn.removeVirtualAuthenticator", `"authenticatorId":"A1"`, func() error {
			return s.WebAuthnRemoveVirtualAuthenticator(ctx, "A1")
		}},
		{"WebAuthn.setUserVerified", `"isUserVerified":true`, func() error {
			return s.WebAuthnSetUserVerified(ctx, "A1", true)
		}},
		{"WebAuthn.getCredentials", `"authenticatorId":"A1"`, func() error {
			creds, err := s.WebAuthnGetCredentials(ctx, "A1")
			if err == nil && (len(creds) != 1 || creds[0].CredentialID != "c1" || creds[0].SignCount != 3) {
				t.Errorf("WebAuthnGetCredentials returned %+v", creds)
			}
			return err
		}},
	}
	for _, tc := range cases {
		if err := tc.run(); err != nil {
			t.Fatalf("%s: %v", tc.method, err)
		}
		select {
		case cmd := <-record:
			if cmd.Method != tc.method {
				t.Fatalf("sent %s, want %s", cmd.Method, tc.method)
			}
			if tc.want != "" && !strings.Contains(string(cmd.Params), tc.want) {
				t.Fatalf("%s params %s, want %s", tc.method, cmd.Params, tc.want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: no command reached the endpoint", tc.method)
		}
	}
}
