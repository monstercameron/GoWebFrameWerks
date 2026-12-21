package devserver

import (
	"context"
	"slices"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

var _ mcpserver.AgentStateHub = (*AgentHub)(nil)

// Targets implements mcpserver.AgentStateHub.
func (h *AgentHub) Targets(ctx context.Context, sessionID string) (mcpserver.TargetsResult, error) {
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return mcpserver.TargetsResult{}, err
	}
	infos, err := mb.browser.Client().Targets(ctx)
	if err != nil {
		return mcpserver.TargetsResult{}, err
	}
	labels := map[string]string{}
	var children []childTarget
	pages := map[string]string{} // target ID to agent session
	m := h.browsers
	m.mu.Lock()
	for _, tab := range m.browsers {
		if tab.browser == mb.browser {
			pages[tab.targetID] = tab.sessionID
			if tab.targets != nil {
				children = append(children, tab.targets.list()...)
			}
		}
	}
	m.mu.Unlock()
	for _, c := range children {
		labels[c.info.TargetID] = c.label
	}
	seen := map[string]bool{}
	res := mcpserver.TargetsResult{SessionID: mb.sessionID, Targets: []mcpserver.TargetEntry{}}
	add := func(t cdp.TargetInfo) {
		switch t.Type {
		case "page", "iframe", "worker", "service_worker", "shared_worker":
		default:
			return
		}
		if seen[t.TargetID] || !appURL(t.URL) || (t.Type == "page" && pages[t.TargetID] == "" && t.URL == "about:blank") {
			return
		}
		seen[t.TargetID] = true
		res.Targets = append(res.Targets, mcpserver.TargetEntry{
			TargetID: t.TargetID, Type: t.Type, Label: labels[t.TargetID],
			URL: telemetry.RedactURL(t.URL), Title: telemetry.RedactText(t.Title), SessionID: pages[t.TargetID],
		})
	}
	for _, t := range infos {
		add(t)
	}
	// Dedicated workers are not always in the browser's own list.
	for _, c := range children {
		add(c.info)
	}
	slices.SortFunc(res.Targets, func(a, b mcpserver.TargetEntry) int {
		if a.Type != b.Type {
			if a.Type < b.Type {
				return -1
			}
			return 1
		}
		if a.Label+a.TargetID < b.Label+b.TargetID {
			return -1
		}
		return 1
	})
	return res, nil
}

// permissionNames maps the names fw_permissions accepts to the descriptors the
// browser knows.
var permissionNames = map[string][]string{
	"geolocation":        {"geolocation"},
	"notifications":      {"notifications"},
	"camera":             {"camera"},
	"microphone":         {"microphone"},
	"clipboard":          {"clipboard-read", "clipboard-write"},
	"clipboard-read":     {"clipboard-read"},
	"clipboard-write":    {"clipboard-write"},
	"midi":               {"midi"},
	"persistent-storage": {"persistent-storage"},
}

// Permission settings of Browser.setPermission.
const (
	permissionGranted = "granted"
	permissionDenied  = "denied"
	permissionPrompt  = "prompt"
)

// Keys under which a session's sensor overrides are reported.
const (
	sensorGeolocation = "emulated-geolocation"
	sensorOrientation = "emulated-orientation"
)

func expandPermissions(names []string) ([]string, error) {
	var out []string
	for _, n := range names {
		full, ok := permissionNames[n]
		if !ok {
			return nil, newBrowserError("FW-MCP-INVALID-PARAMS", "unknown permission "+strconv.Quote(n), nil)
		}
		out = append(out, full...)
	}
	return out, nil
}

func setPermission(ctx context.Context, mb *ManagedBrowser, origin, name, setting string) error {
	return mb.browser.Client().Browser().Call(ctx, "Browser.setPermission", map[string]any{
		"permission": map[string]any{"name": name},
		"setting":    setting,
		"origin":     origin,
	}, nil)
}

// pageOrigin returns the origin the tab is on.
func pageOrigin(ctx context.Context, mb *ManagedBrowser) (string, error) {
	var origin string
	err := evaluateState(ctx, mb.page, "location.origin", &origin)
	return origin, err
}

// Permissions implements mcpserver.AgentStateHub.
func (h *AgentHub) Permissions(ctx context.Context, sessionID string, req mcpserver.PermissionsRequest) (mcpserver.PermissionsResult, error) {
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return mcpserver.PermissionsResult{}, err
	}
	grant, err := expandPermissions(req.Grant)
	if err != nil {
		return mcpserver.PermissionsResult{}, err
	}
	deny, err := expandPermissions(req.Deny)
	if err != nil {
		return mcpserver.PermissionsResult{}, err
	}
	if req.Reset {
		if err := h.browsers.resetState(ctx, mb); err != nil {
			return mcpserver.PermissionsResult{}, err
		}
	}
	var origin string
	if len(grant)+len(deny) > 0 {
		if origin, err = pageOrigin(ctx, mb); err != nil {
			return mcpserver.PermissionsResult{}, err
		}
	}
	mb.stateMu.Lock()
	defer mb.stateMu.Unlock()
	if mb.permissions == nil {
		mb.permissions = map[string]string{}
	}
	for _, set := range []struct {
		names   []string
		setting string
	}{{grant, permissionGranted}, {deny, permissionDenied}} {
		for _, name := range set.names {
			if err := setPermission(ctx, mb, origin, name, set.setting); err != nil {
				return mcpserver.PermissionsResult{}, err
			}
			mb.permissions[name] = set.setting
		}
	}
	if g := req.Geolocation; g != nil {
		accuracy := g.Accuracy
		if accuracy <= 0 {
			accuracy = 1
		}
		err := mb.page.Call(ctx, "Emulation.setGeolocationOverride", map[string]any{
			"latitude": g.Latitude, "longitude": g.Longitude, "accuracy": accuracy,
		}, nil)
		if err != nil {
			return mcpserver.PermissionsResult{}, err
		}
		mb.permissions[sensorGeolocation] = strconv.FormatFloat(g.Latitude, 'f', -1, 64) + "," + strconv.FormatFloat(g.Longitude, 'f', -1, 64)
	}
	if o := req.Orientation; o != nil {
		err := mb.page.Call(ctx, "DeviceOrientation.setDeviceOrientationOverride", map[string]any{
			"alpha": o.Alpha, "beta": o.Beta, "gamma": o.Gamma,
		}, nil)
		if err != nil {
			return mcpserver.PermissionsResult{}, err
		}
		mb.permissions[sensorOrientation] = "set"
	}
	res := mcpserver.PermissionsResult{SessionID: mb.sessionID, Permissions: map[string]string{}}
	for k, v := range mb.permissions {
		res.Permissions[k] = v
	}
	return res, nil
}

// resetState undoes the permissions and sensor overrides one session set.
// Permissions belong to the browser context, so a setting another tab of the
// same browser made is put back.
func (m *BrowserManager) resetState(ctx context.Context, mb *ManagedBrowser) error {
	others := map[string]string{}
	m.mu.Lock()
	var tabs []*ManagedBrowser
	for _, tab := range m.browsers {
		if tab != mb && tab.browser == mb.browser {
			tabs = append(tabs, tab)
		}
	}
	m.mu.Unlock()
	for _, tab := range tabs {
		tab.stateMu.Lock()
		for k, v := range tab.permissions {
			others[k] = v
		}
		tab.stateMu.Unlock()
	}
	mb.stateMu.Lock()
	defer mb.stateMu.Unlock()
	if len(mb.permissions) == 0 {
		return nil
	}
	origin, err := pageOrigin(ctx, mb)
	if err != nil {
		return err
	}
	for name := range mb.permissions {
		switch name {
		case sensorGeolocation:
			err = mb.page.Call(ctx, "Emulation.clearGeolocationOverride", nil, nil)
		case sensorOrientation:
			err = mb.page.Call(ctx, "DeviceOrientation.clearDeviceOrientationOverride", nil, nil)
		default:
			setting := others[name]
			if setting == "" {
				setting = permissionPrompt
			}
			err = setPermission(ctx, mb, origin, name, setting)
		}
		if err != nil {
			return err
		}
		delete(mb.permissions, name)
	}
	return nil
}

// closeTab undoes what a second tab's session changed and closes the tab. The
// browser and its first tab keep running.
func (m *BrowserManager) closeTab(ctx context.Context, mb *ManagedBrowser) error {
	err := m.resetState(ctx, mb)
	if werr := removeAuthenticators(ctx, mb, ""); err == nil {
		err = werr
	}
	mb.stopTelemetry()
	closeTarget(mb.browser, mb.targetID)
	return err
}

// Virtual authenticators.

func removeAuthenticators(ctx context.Context, mb *ManagedBrowser, only string) error {
	mb.stateMu.Lock()
	defer mb.stateMu.Unlock()
	kept := mb.authenticators[:0:0]
	var first error
	for _, id := range mb.authenticators {
		if only != "" && id != only {
			kept = append(kept, id)
			continue
		}
		err := mb.page.Call(ctx, "WebAuthn.removeVirtualAuthenticator", map[string]any{"authenticatorId": id}, nil)
		if err != nil && first == nil {
			first = err
			kept = append(kept, id)
		}
	}
	mb.authenticators = kept
	return first
}

func addAuthenticator(ctx context.Context, mb *ManagedBrowser, req mcpserver.WebAuthnRequest) (string, error) {
	protocol, transport := req.Protocol, req.Transport
	if protocol == "" {
		protocol = "ctap2"
	}
	if transport == "" {
		transport = "internal"
	}
	if err := mb.page.Call(ctx, "WebAuthn.enable", map[string]any{"enableUI": false}, nil); err != nil {
		return "", err
	}
	ctap2 := protocol == "ctap2"
	var out struct {
		AuthenticatorID string `json:"authenticatorId"`
	}
	err := mb.page.Call(ctx, "WebAuthn.addVirtualAuthenticator", map[string]any{"options": map[string]any{
		"protocol":                    protocol,
		"transport":                   transport,
		"hasResidentKey":              ctap2,
		"hasUserVerification":         ctap2,
		"isUserVerified":              ctap2 && (req.UserVerified == nil || *req.UserVerified),
		"automaticPresenceSimulation": true,
	}}, &out)
	if err != nil {
		return "", err
	}
	mb.stateMu.Lock()
	mb.authenticators = append(mb.authenticators, out.AuthenticatorID)
	mb.stateMu.Unlock()
	return out.AuthenticatorID, nil
}

// WebAuthn implements mcpserver.AgentStateHub.
func (h *AgentHub) WebAuthn(ctx context.Context, sessionID string, req mcpserver.WebAuthnRequest) (mcpserver.WebAuthnResult, error) {
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return mcpserver.WebAuthnResult{}, err
	}
	res := mcpserver.WebAuthnResult{SessionID: mb.sessionID}
	mb.stateMu.Lock()
	ids := slices.Clone(mb.authenticators)
	mb.stateMu.Unlock()
	if req.AuthenticatorID != "" && !slices.Contains(ids, req.AuthenticatorID) {
		return res, newBrowserError("FW-MCP-INVALID-PARAMS", "this session has no authenticator "+strconv.Quote(req.AuthenticatorID), nil)
	}
	switch req.Op {
	case "add":
		if res.AuthenticatorID, err = addAuthenticator(ctx, mb, req); err != nil {
			return res, err
		}
	case "remove":
		if err := removeAuthenticators(ctx, mb, req.AuthenticatorID); err != nil {
			return res, err
		}
	case "setUserVerified":
		verified := req.UserVerified == nil || *req.UserVerified
		for _, id := range ids {
			if req.AuthenticatorID != "" && id != req.AuthenticatorID {
				continue
			}
			err := mb.page.Call(ctx, "WebAuthn.setUserVerified", map[string]any{"authenticatorId": id, "isUserVerified": verified}, nil)
			if err != nil {
				return res, err
			}
		}
	case "list":
		for _, id := range ids {
			if req.AuthenticatorID != "" && id != req.AuthenticatorID {
				continue
			}
			var out struct {
				Credentials []struct {
					CredentialID         string `json:"credentialId"`
					RPID                 string `json:"rpId"`
					IsResidentCredential bool   `json:"isResidentCredential"`
					SignCount            int    `json:"signCount"`
				} `json:"credentials"`
			}
			if err := mb.page.Call(ctx, "WebAuthn.getCredentials", map[string]any{"authenticatorId": id}, &out); err != nil {
				return res, err
			}
			for _, c := range out.Credentials {
				res.Credentials = append(res.Credentials, mcpserver.PasskeyCredential{
					AuthenticatorID: id, CredentialID: c.CredentialID, RPID: c.RPID,
					Resident: c.IsResidentCredential, SignCount: c.SignCount,
				})
			}
		}
	}
	mb.stateMu.Lock()
	res.Authenticators = append([]string{}, mb.authenticators...)
	mb.stateMu.Unlock()
	return res, nil
}
