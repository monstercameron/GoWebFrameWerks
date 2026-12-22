package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
)

// Storage areas of fw_storage.
const (
	AreaLocalStorage   = "localStorage"
	AreaSessionStorage = "sessionStorage"
	AreaIndexedDB      = "indexedDB"
	AreaCacheStorage   = "cacheStorage"
	AreaCookies        = "cookies"
	AreaServiceWorkers = "serviceWorkers"
)

// TargetEntry is one page, frame or worker of a managed browser.
type TargetEntry struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	// Label is what console and network entries of the target carry.
	Label string `json:"label,omitempty"`
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	// SessionID is the agent-hub session of a page the dev server manages.
	SessionID string `json:"sessionId,omitempty"`
}

// TargetsResult is the fw_targets payload.
type TargetsResult struct {
	SessionID string        `json:"sessionId"`
	Targets   []TargetEntry `json:"targets"`
}

// StorageRequest is the fw_storage input.
type StorageRequest struct {
	Op       string `json:"op"`
	Area     string `json:"area"`
	Key      string `json:"key,omitempty"`
	Database string `json:"database,omitempty"`
	Store    string `json:"store,omitempty"`
	Cache    string `json:"cache,omitempty"`
	// IncludeValues asks for cookie values, which are redacted like any secret.
	IncludeValues bool `json:"includeValues,omitempty"`
	Limit         int  `json:"limit,omitempty"`
}

// StorageEntry is one key, record, cached response or cookie. Values are
// redacted by the telemetry rules.
type StorageEntry struct {
	Key    string `json:"key"`
	Value  string `json:"value,omitempty"`
	Size   int    `json:"size,omitempty"`
	Status int    `json:"status,omitempty"`
	// Cookie attributes.
	Domain   string `json:"domain,omitempty"`
	Path     string `json:"path,omitempty"`
	HTTPOnly bool   `json:"httpOnly,omitempty"`
	Secure   bool   `json:"secure,omitempty"`
}

// StorageStore is one IndexedDB object store.
type StorageStore struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// StorageDatabase is one IndexedDB database.
type StorageDatabase struct {
	Name    string         `json:"name"`
	Version int            `json:"version"`
	Stores  []StorageStore `json:"stores"`
}

// StorageCache is one Cache Storage cache.
type StorageCache struct {
	Name string   `json:"name"`
	URLs []string `json:"urls"`
}

// ServiceWorkerEntry is one service worker registration.
type ServiceWorkerEntry struct {
	Scope      string `json:"scope"`
	Installing string `json:"installing,omitempty"`
	Waiting    string `json:"waiting,omitempty"`
	Active     string `json:"active,omitempty"`
	// State is the lifecycle state of the newest worker.
	State string `json:"state,omitempty"`
}

// StorageResult is the fw_storage payload.
type StorageResult struct {
	SessionID      string               `json:"sessionId"`
	Area           string               `json:"area"`
	Op             string               `json:"op"`
	Origin         string               `json:"origin,omitempty"`
	Entries        []StorageEntry       `json:"entries,omitempty"`
	Databases      []StorageDatabase    `json:"databases,omitempty"`
	Caches         []StorageCache       `json:"caches,omitempty"`
	ServiceWorkers []ServiceWorkerEntry `json:"serviceWorkers,omitempty"`
	// Truncated reports that more items exist than were returned.
	Truncated bool `json:"truncated,omitempty"`
	Cleared   int  `json:"cleared,omitempty"`
}

// GeoPosition is an emulated location.
type GeoPosition struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Accuracy  float64 `json:"accuracy,omitempty"`
}

// Orientation is an emulated device orientation in degrees.
type Orientation struct {
	Alpha float64 `json:"alpha"`
	Beta  float64 `json:"beta"`
	Gamma float64 `json:"gamma"`
}

// PermissionsRequest is the fw_permissions input.
type PermissionsRequest struct {
	Grant       []string     `json:"grant,omitempty"`
	Deny        []string     `json:"deny,omitempty"`
	Reset       bool         `json:"reset,omitempty"`
	Geolocation *GeoPosition `json:"geolocation,omitempty"`
	Orientation *Orientation `json:"orientation,omitempty"`
}

// Changes reports whether the request changes anything.
func (r PermissionsRequest) Changes() bool {
	return r.Reset || len(r.Grant) > 0 || len(r.Deny) > 0 || r.Geolocation != nil || r.Orientation != nil
}

// PermissionsResult is the fw_permissions payload: what this session has set.
type PermissionsResult struct {
	SessionID   string            `json:"sessionId"`
	Permissions map[string]string `json:"permissions"`
}

// WebAuthnRequest is the fw_webauthn input.
type WebAuthnRequest struct {
	Op              string `json:"op"`
	AuthenticatorID string `json:"authenticatorId,omitempty"`
	// Protocol is ctap2 (default) or u2f.
	Protocol string `json:"protocol,omitempty"`
	// Transport is internal (default), usb, nfc or ble.
	Transport string `json:"transport,omitempty"`
	// UserVerified is whether the user passes verification (default true).
	UserVerified *bool `json:"userVerified,omitempty"`
	// PRF is PRFNone (default), PRFSignIn or PRFCreate.
	PRF string `json:"prf,omitempty"`
}

// Values of WebAuthnRequest.PRF: when a virtual authenticator answers the
// WebAuthn prf extension. Real authenticators exist of all three kinds.
const (
	PRFNone   = "none"
	PRFSignIn = "signin" // enabled at creation, results only at sign-in
	PRFCreate = "create" // results at creation and at sign-in
)

// PasskeyCredential describes a credential of a virtual authenticator. The
// private key is never returned.
type PasskeyCredential struct {
	AuthenticatorID string `json:"authenticatorId"`
	CredentialID    string `json:"credentialId"`
	RPID            string `json:"rpId,omitempty"`
	Resident        bool   `json:"residentKey"`
	SignCount       int    `json:"signCount"`
}

// WebAuthnResult is the fw_webauthn payload.
type WebAuthnResult struct {
	SessionID       string              `json:"sessionId"`
	AuthenticatorID string              `json:"authenticatorId,omitempty"`
	Authenticators  []string            `json:"authenticators"`
	Credentials     []PasskeyCredential `json:"credentials,omitempty"`
}

// AgentStateHub is the optional capability interface on RuntimeHub for
// fw_targets, fw_storage, fw_permissions and fw_webauthn. All work only on
// browsers the dev server owns.
type AgentStateHub interface {
	Targets(ctx context.Context, sessionID string) (TargetsResult, error)
	Storage(ctx context.Context, sessionID string, req StorageRequest) (StorageResult, error)
	Permissions(ctx context.Context, sessionID string, req PermissionsRequest) (PermissionsResult, error)
	WebAuthn(ctx context.Context, sessionID string, req WebAuthnRequest) (WebAuthnResult, error)
}

var _ AgentStateHub = (*RemoteHub)(nil)

// Targets implements AgentStateHub through the dev server.
func (h *RemoteHub) Targets(ctx context.Context, sessionID string) (TargetsResult, error) {
	var res TargetsResult
	err := h.callToolWith(ctx, h.slow, "fw_targets", sessionArgs(sessionID, map[string]any{}), &res)
	return res, err
}

// Storage implements AgentStateHub through the dev server. Only clear takes
// the write lease.
func (h *RemoteHub) Storage(ctx context.Context, sessionID string, req StorageRequest) (StorageResult, error) {
	var res StorageResult
	call := h.callToolWith
	if req.Op == "clear" {
		call = h.callMutatingToolWith
	}
	err := call(ctx, h.slow, "fw_storage", sessionArgs(sessionID, structArgs(req)), &res)
	return res, err
}

// Permissions implements AgentStateHub through the dev server.
func (h *RemoteHub) Permissions(ctx context.Context, sessionID string, req PermissionsRequest) (PermissionsResult, error) {
	var res PermissionsResult
	call := h.callToolWith
	if req.Changes() {
		call = h.callMutatingToolWith
	}
	err := call(ctx, h.slow, "fw_permissions", sessionArgs(sessionID, structArgs(req)), &res)
	return res, err
}

// WebAuthn implements AgentStateHub through the dev server.
func (h *RemoteHub) WebAuthn(ctx context.Context, sessionID string, req WebAuthnRequest) (WebAuthnResult, error) {
	var res WebAuthnResult
	call := h.callMutatingToolWith
	if req.Op == "list" {
		call = h.callToolWith
	}
	err := call(ctx, h.slow, "fw_webauthn", sessionArgs(sessionID, structArgs(req)), &res)
	return res, err
}

// structArgs is the tool-argument form of a request struct.
func structArgs(req any) map[string]any {
	out := map[string]any{}
	if raw, err := json.Marshal(req); err == nil {
		// The request types hold only strings, numbers and booleans.
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// decodeArgs fills a request struct from tool arguments.
func decodeArgs(args map[string]any, into any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

func (s *Server) registerBrowserStateTools() {
	s.registerStateTool("fw_targets",
		"List a managed browser's pages, iframes, Web Workers and service workers. Console and network entries of a worker carry its label in target. Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		map[string]any{}, nil,
		func(ctx context.Context, hub AgentStateHub, sid string, args map[string]any) (any, *rpcError, error) {
			res, err := hub.Targets(ctx, sid)
			return res, nil, err
		})

	s.registerStateTool("fw_storage",
		"List, read or clear a managed browser's storage for the app origin: localStorage, sessionStorage, indexedDB, cacheStorage, cookies and serviceWorkers. Values are redacted like fw_network. Cookie values need includeValues. clear needs leaseId and keeps keys starting fw_, which the dev client uses. indexedDB takes database, store and key; cacheStorage takes cache and key (the URL)",
		map[string]any{
			"op":            map[string]any{"type": "string", "enum": []string{"list", "get", "clear"}},
			"area":          map[string]any{"type": "string", "enum": []string{AreaLocalStorage, AreaSessionStorage, AreaIndexedDB, AreaCacheStorage, AreaCookies, AreaServiceWorkers}},
			"key":           strProp("Storage key, record key, cached URL or cookie name"),
			"database":      strProp("IndexedDB database"),
			"store":         strProp("IndexedDB object store"),
			"cache":         strProp("Cache Storage cache name"),
			"includeValues": boolProp("Return cookie values (still redacted)"),
			"limit":         intProp("Most items to return (default 100, at most 500)"),
		}, []string{"op", "area"},
		func(ctx context.Context, hub AgentStateHub, sid string, args map[string]any) (any, *rpcError, error) {
			var req StorageRequest
			if err := decodeArgs(args, &req); err != nil {
				return nil, nil, invalidParams("fw_storage: " + err.Error())
			}
			switch req.Area {
			case AreaLocalStorage, AreaSessionStorage, AreaIndexedDB, AreaCacheStorage, AreaCookies, AreaServiceWorkers:
			default:
				return nil, nil, invalidParams("fw_storage area must be localStorage, sessionStorage, indexedDB, cacheStorage, cookies or serviceWorkers")
			}
			switch req.Op {
			case "list", "get":
			case "clear":
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return nil, rpcErr, nil
				}
			default:
				return nil, nil, invalidParams("fw_storage op must be list, get or clear")
			}
			res, err := hub.Storage(ctx, sid, req)
			return res, nil, err
		})

	names := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	s.registerStateTool("fw_permissions",
		"Grant or deny browser permissions for the app origin in a managed browser: geolocation, notifications, camera, microphone, clipboard (or clipboard-read, clipboard-write), midi, persistent-storage. geolocation and orientation emulate the sensors. reset undoes everything; closing the session does too. With no change it reports what this session set",
		map[string]any{
			"grant": names,
			"deny":  names,
			"reset": boolProp("Undo this session's permissions and sensor overrides first"),
			"geolocation": objSchema(map[string]any{
				"latitude":  map[string]any{"type": "number"},
				"longitude": map[string]any{"type": "number"},
				"accuracy":  map[string]any{"type": "number", "description": "Metres (default 1)"},
			}),
			"orientation": objSchema(map[string]any{
				"alpha": map[string]any{"type": "number"},
				"beta":  map[string]any{"type": "number"},
				"gamma": map[string]any{"type": "number"},
			}),
		}, nil,
		func(ctx context.Context, hub AgentStateHub, sid string, args map[string]any) (any, *rpcError, error) {
			var req PermissionsRequest
			if err := decodeArgs(args, &req); err != nil {
				return nil, nil, invalidParams("fw_permissions: " + err.Error())
			}
			if req.Changes() {
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return nil, rpcErr, nil
				}
			}
			res, err := hub.Permissions(ctx, sid, req)
			return res, nil, err
		})

	s.registerStateTool("fw_webauthn",
		"Virtual passkey authenticator in a managed browser. add creates one (CTAP2, resident keys, user verification) so passkey flows run with no hardware; list shows credentials without private keys; remove deletes one (or all); setUserVerified with userVerified false makes verification fail. prf on add gives it the WebAuthn prf extension. Open the app on http://localhost:<port>/ because passkeys refuse IP addresses. Authenticators end with the session",
		map[string]any{
			"op":              map[string]any{"type": "string", "enum": []string{"add", "list", "remove", "setUserVerified"}},
			"authenticatorId": strProp("Authenticator from add (default all for list and remove)"),
			"protocol":        map[string]any{"type": "string", "enum": []string{"ctap2", "u2f"}},
			"transport":       map[string]any{"type": "string", "enum": []string{"internal", "usb", "nfc", "ble"}},
			"userVerified":    boolProp("Whether user verification succeeds (default true)"),
			"prf":             map[string]any{"type": "string", "enum": []string{PRFNone, PRFSignIn, PRFCreate}, "description": "add: when the authenticator gives prf results: never (default), only at sign-in, or already at creation"},
		}, []string{"op"},
		func(ctx context.Context, hub AgentStateHub, sid string, args map[string]any) (any, *rpcError, error) {
			var req WebAuthnRequest
			if err := decodeArgs(args, &req); err != nil {
				return nil, nil, invalidParams("fw_webauthn: " + err.Error())
			}
			switch req.Op {
			case "list":
			case "add", "remove", "setUserVerified":
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return nil, rpcErr, nil
				}
			default:
				return nil, nil, invalidParams("fw_webauthn op must be add, list, remove or setUserVerified")
			}
			res, err := hub.WebAuthn(ctx, sid, req)
			return res, nil, err
		})
}

// paramError marks a tool argument the handler refuses.
type paramError struct{ msg string }

func (e *paramError) Error() string  { return e.msg }
func (e *paramError) FWCode() string { return "FW-MCP-INVALID-PARAMS" }

func invalidParams(msg string) error { return &paramError{msg: msg} }

// registerStateTool registers a tool served by an AgentStateHub, forwarding it
// when this server has no runtime of its own.
func (s *Server) registerStateTool(name, description string, props map[string]any, required []string,
	call func(context.Context, AgentStateHub, string, map[string]any) (any, *rpcError, error)) {
	props["sessionId"] = strProp("Session ID from fw_browser_open (optional if 1 active)")
	if name != "fw_targets" {
		props["leaseId"] = strProp("Active write leaseId (needed to change anything)")
	}
	s.registerTool(toolDef{
		Name:        name,
		Description: description,
		InputSchema: objSchema(props, required...),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, name, args)
			}
			hub, ok := s.opts.Runtime.(AgentStateHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support "+name, "", false, nil), nil
			}
			res, rpcErr, err := call(ctx, hub, strings.TrimSpace(strArg(args, "sessionId")), args)
			if rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			if err != nil {
				return browserToolErr("FW-MCP-BROWSER-STATE", err), nil
			}
			return toolOK("", res), nil
		},
	})
}
