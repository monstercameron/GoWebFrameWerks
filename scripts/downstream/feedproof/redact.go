package feedproof

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

// Sensitive content, which must not reach the saved trace, is: credentials
// (bearer and login tokens, approval references and CSRF values), cookies,
// post and draft text, and database connection strings. Everything else
// (methods, paths, protocols, statuses, versions, log message names) is kept.

// Event is one request as a hop saw it.
type Event struct {
	Hop       string      `json:"hop"`
	Instance  string      `json:"instance,omitempty"`
	Proto     string      `json:"proto"`
	Backend   string      `json:"backendProto,omitempty"`
	Method    string      `json:"method"`
	Protocol  string      `json:"connectProtocol,omitempty"`
	Path      string      `json:"path"`
	Status    int         `json:"status,omitempty"`
	Header    http.Header `json:"header,omitempty"`
	Request   string      `json:"request,omitempty"`
	Response  string      `json:"response,omitempty"`
	LostReply bool        `json:"lostReply,omitempty"`
}

// Trace is the saved record of one run.
type Trace struct {
	Versions  map[string]string   `json:"versions"`
	Protocols map[string]string   `json:"protocolPerHop"`
	Events    []Event             `json:"events"`
	Logs      map[string][]string `json:"logs"`
}

const redacted = "[redacted]"

// A header keeps its value only when its name is listed here.
var safeHeaders = map[string]bool{
	"Accept": true, "Content-Type": true, "Content-Length": true, "User-Agent": true, "Sec-Websocket-Protocol": true,
	"Sec-Websocket-Version": true, "Mcp-Method": true, "Mcp-Name": true, "Mcp-Protocol-Version": true, "Te": true,
}

// A JSON value keeps its content only under these keys, so a new field is
// private until someone decides otherwise.
var safeKeys = map[string]bool{
	"jsonrpc": true, "id": true, "method": true, "name": true, "resultType": true, "isError": true, "status": true,
	"feed_id": true, "sequence": true, "cursor": true, "code": true, "mode": true, "action": true, "type": true,
}

var patterns = []*regexp.Regexp{
	regexp.MustCompile(`postgres(ql)?://[^\s"']+`),
	regexp.MustCompile(`(?i)bearer\s+[^\s"',]+`),
	regexp.MustCompile(`(?i)\b(token|password|csrf|digest|feed_session|requestState)=[^\s&;"']+`),
	regexp.MustCompile(`/approve/[A-Za-z0-9_%=-]+`),
	regexp.MustCompile(`svc\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`),
}

// Redact returns the trace as JSON without sensitive content. secrets are the
// run's own values, removed wherever they appear, plain or base64.
func Redact(trace Trace, secrets []string) ([]byte, error) {
	clean := func(s string) string {
		for _, secret := range secrets {
			if secret == "" {
				continue
			}
			s = strings.ReplaceAll(s, secret, redacted)
			s = strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte(secret)), redacted)
		}
		for _, p := range patterns {
			s = p.ReplaceAllStringFunc(s, func(match string) string {
				if strings.HasPrefix(match, "/approve/") {
					return "/approve/" + redacted
				}
				return redacted
			})
		}
		return s
	}
	events := make([]Event, len(trace.Events))
	for i, e := range trace.Events {
		header := http.Header{}
		for name, values := range e.Header {
			if !safeHeaders[http.CanonicalHeaderKey(name)] {
				header[name] = []string{redacted}
				continue
			}
			for _, v := range values {
				header[name] = append(header[name], clean(v))
			}
		}
		e.Header, e.Path = header, clean(e.Path)
		e.Request, e.Response = clean(redactPayload(e.Request)), clean(redactPayload(e.Response))
		events[i] = e
	}
	logs := map[string][]string{}
	for name, lines := range trace.Logs {
		for _, line := range lines {
			logs[name] = append(logs[name], clean(line))
		}
	}
	trace.Events, trace.Logs = events, logs
	return json.MarshalIndent(trace, "", "  ")
}

// redactPayload keeps the shape of a JSON payload and drops its values. Any
// other payload (HTML, a form, plain text) is dropped whole.
func redactPayload(payload string) string {
	if payload == "" {
		return ""
	}
	var value any
	if json.Unmarshal([]byte(payload), &value) != nil {
		return redacted
	}
	out, err := json.Marshal(redactValue("", value))
	if err != nil {
		return redacted
	}
	return string(out)
}

func redactValue(key string, value any) any {
	switch v := value.(type) {
	case map[string]any:
		for k, inner := range v {
			v[k] = redactValue(k, inner)
		}
		return v
	case []any:
		for i, inner := range v {
			v[i] = redactValue(key, inner)
		}
		return v
	case nil, bool:
		return v
	default:
		if safeKeys[key] {
			return v
		}
		return redacted
	}
}
