// Package netfault makes the network of one managed browser misbehave on
// purpose: rules that delay, fail, hang or answer requests through the
// DevTools Fetch domain, offline emulation, and closing live WebSockets.
//
// Everything here lives in the browser the dev server owns and in an Injector
// bound to that browser's page, so no fault can outlive the browser session.
package netfault

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
)

// Codes of this package. They are registered in internal/errcode.
const (
	// CodeInvalid marks a fault request with a bad or contradictory rule.
	CodeInvalid = "FW-NETFAULT-INVALID"
	// CodeNoSocket marks a socket close that matched no open WebSocket.
	CodeNoSocket = "FW-NETFAULT-NO-SOCKET"
)

// Limits on one request.
const (
	maxRules     = 32
	maxDelayMs   = 60_000
	maxBodyBytes = 256 << 10
	maxTimes     = 10_000
)

// Error is a coded fault error; FWCode lets the MCP layer report the code.
type Error struct {
	Code    string
	Message string
}

// Error returns the message.
func (e *Error) Error() string { return e.Message }

// FWCode returns the canonical code.
func (e *Error) FWCode() string { return e.Code }

func invalid(msg string) error { return &Error{Code: CodeInvalid, Message: msg} }

// Rule is one fault. It matches requests by URL, RPC name or both, and does
// one of: answer with Status, Abort, Hang, or only delay (DelayMs, which also
// combines with Status and Abort).
type Rule struct {
	// URL matches the full request URL: a substring, or a glob when it has "*".
	URL string `json:"url,omitempty"`
	// RPC matches the procedure name of an /_fw/rpc/<name> request.
	RPC string `json:"rpc,omitempty"`
	// Status answers the request with this HTTP status, without reaching the server.
	Status int `json:"status,omitempty"`
	// Body is the response body: a JSON string is sent as its text, any other
	// JSON value as JSON.
	Body json.RawMessage `json:"body,omitempty"`
	// BodyBase64 is the response body as exact bytes, for a typed codec's
	// binary output: encode the value with the app's codec, then base64 it.
	BodyBase64 string `json:"bodyBase64,omitempty"`
	// Headers are response headers sent with Status.
	Headers map[string]string `json:"headers,omitempty"`
	// DelayMs holds the request this long before it goes on.
	DelayMs int `json:"delayMs,omitempty"`
	// Abort fails the request with a network error.
	Abort bool `json:"abort,omitempty"`
	// Hang never answers. The request ends when the page cancels it or the
	// rules are cleared, which lets it reach the server.
	Hang bool `json:"hang,omitempty"`
	// Once is short for Times 1.
	Once bool `json:"once,omitempty"`
	// Times is how many requests the rule applies to; 0 means every one.
	Times int `json:"times,omitempty"`
}

// RuleState is a rule in force and how often it has applied.
type RuleState struct {
	Rule
	// Hits counts the requests the rule was applied to.
	Hits int `json:"hits"`
	// Spent reports a once or times rule that applies to no further request.
	Spent bool `json:"spent,omitempty"`
}

// SocketClose asks to close the page's open WebSockets whose URL matches.
type SocketClose struct {
	// URL matches like Rule.URL; empty matches every application socket.
	URL string `json:"url,omitempty"`
	// Method closes the sockets that carried a gRPC-WS call of this method,
	// as the dev server finds them in the frames it recorded. It is resolved
	// to URL before the close and cannot be combined with URL.
	Method string `json:"method,omitempty"`
	// Code is the close code: 1000 (default) or 3000 to 4999, the codes script may send.
	Code   int    `json:"code,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Request is the fw_net_fault input. With no field set it only reads the state.
type Request struct {
	// Rules, when not empty, replace the rules in force.
	Rules []Rule `json:"rules,omitempty"`
	// Clear removes every rule first and releases hung and delayed requests.
	Clear bool `json:"clear,omitempty"`
	// CloseSockets closes live WebSockets.
	CloseSockets *SocketClose `json:"closeSockets,omitempty"`
}

// Changes reports whether the request modifies the browser.
func (r Request) Changes() bool { return r.Clear || len(r.Rules) > 0 || r.CloseSockets != nil }

// State is the result of fw_net_fault and fw_offline.
type State struct {
	SessionID string      `json:"sessionId,omitempty"`
	Rules     []RuleState `json:"rules"`
	Offline   bool        `json:"offline"`
	// Held counts the requests hang rules have taken and not yet released,
	// including any the page has canceled since.
	Held int `json:"held,omitempty"`
	// ClosedSockets counts the WebSockets this call closed.
	ClosedSockets int `json:"closedSockets,omitempty"`
}

// Validate checks a request and reports the first problem as a coded error.
func Validate(req Request) error {
	if len(req.Rules) > maxRules {
		return invalid("at most " + strconv.Itoa(maxRules) + " rules")
	}
	for i, r := range req.Rules {
		if msg := checkRule(r); msg != "" {
			return invalid("rule " + strconv.Itoa(i) + ": " + msg)
		}
	}
	if c := req.CloseSockets; c != nil {
		if c.Code != 0 && c.Code != 1000 && (c.Code < 3000 || c.Code > 4999) {
			return invalid("closeSockets.code must be 1000 or 3000 to 4999: script cannot send other close codes")
		}
		if len(c.Reason) > 123 {
			return invalid("closeSockets.reason must be at most 123 bytes")
		}
		if c.Method != "" && (c.URL != "" || !strings.HasPrefix(c.Method, "/") || strings.ContainsAny(c.Method, " \t\n")) {
			return invalid("closeSockets.method must be a gRPC method such as /pkg.Service/Call, and cannot be combined with url")
		}
	}
	return nil
}

func checkRule(r Rule) string {
	switch {
	case r.URL == "" && r.RPC == "":
		return "needs url or rpc (url \"*\" matches every request)"
	case r.Status != 0 && (r.Status < 200 || r.Status > 599):
		return "status must be 200 to 599"
	case r.DelayMs < 0 || r.DelayMs > maxDelayMs:
		return "delayMs must be 0 to " + strconv.Itoa(maxDelayMs)
	case r.Times < 0 || r.Times > maxTimes:
		return "times must be 0 to " + strconv.Itoa(maxTimes)
	case r.Once && r.Times > 1:
		return "once and times contradict each other"
	case r.Abort && r.Status != 0, r.Hang && (r.Abort || r.Status != 0 || r.DelayMs != 0):
		return "choose one of status, abort and hang"
	case r.Status == 0 && !r.Abort && !r.Hang && r.DelayMs == 0:
		return "does nothing: set status, abort, hang or delayMs"
	case r.Status == 0 && (len(r.Body) > 0 || r.BodyBase64 != "" || len(r.Headers) > 0):
		return "body, bodyBase64 and headers need status"
	case len(r.Body) > 0 && r.BodyBase64 != "":
		return "choose one of body and bodyBase64"
	}
	if r.BodyBase64 != "" {
		raw, err := base64.StdEncoding.DecodeString(r.BodyBase64)
		if err != nil {
			return "bodyBase64 is not base64"
		}
		if len(raw) > maxBodyBytes {
			return "body is over " + strconv.Itoa(maxBodyBytes) + " bytes"
		}
	}
	if len(r.Body) > maxBodyBytes {
		return "body is over " + strconv.Itoa(maxBodyBytes) + " bytes"
	}
	return ""
}

// limit returns how many requests the rule may apply to; 0 means no limit.
func (r Rule) limit() int {
	if r.Once {
		return 1
	}
	return r.Times
}

// matches reports whether the rule applies to a request for url whose RPC
// procedure name, if any, is rpc.
func (r Rule) matches(url, rpc string) bool {
	if r.RPC != "" && r.RPC != rpc {
		return false
	}
	return r.URL == "" || MatchURL(r.URL, url)
}

// MatchURL reports whether url matches pattern: a substring, or, when the
// pattern has "*", a glob over the whole URL where "*" matches any run.
func MatchURL(pattern, url string) bool {
	if !strings.Contains(pattern, "*") {
		return strings.Contains(url, pattern)
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(url, parts[0]) {
		return false
	}
	url = url[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(url, p)
		if i < 0 {
			return false
		}
		url = url[i+len(p):]
	}
	return strings.HasSuffix(url, last)
}

// responseBody returns the bytes a status rule sends. A bodyBase64 that does
// not decode was refused by checkRule.
func (r Rule) responseBody() []byte {
	if r.BodyBase64 != "" {
		raw, _ := base64.StdEncoding.DecodeString(r.BodyBase64)
		return raw
	}
	if len(r.Body) == 0 || string(r.Body) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(r.Body, &s) == nil {
		return []byte(s)
	}
	return r.Body
}
