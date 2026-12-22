package feedproof

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

// TestRedaction plants a value of every sensitive kind in each place the trace
// records and requires that none survives, with and without knowing them.
func TestRedaction(t *testing.T) {
	planted := []string{
		"PLANTED-bearer-token", "PLANTED-cookie-value", "PLANTED-set-cookie", "PLANTED post text", "PLANTED draft text",
		"PLANTED-db-password", "PLANTED-login-token", "PLANTEDapprovalreference", "PLANTED-csrf", "PLANTED-request-state",
		"PLANTED-custom-header", "PLANTED minutes in html",
	}
	trace := Trace{
		Versions:  map[string]string{"go": "go1.28rc1"},
		Protocols: map[string]string{"browser->proxy": "HTTP/2.0"},
		Events: []Event{{
			Hop: "client->proxy", Proto: "HTTP/2.0", Method: http.MethodPost, Path: "/approve/PLANTEDapprovalreference", Status: 200,
			Header: http.Header{
				"Authorization": {"Bearer PLANTED-bearer-token"}, "Cookie": {"feed_session=PLANTED-cookie-value"},
				"Set-Cookie": {"feed_session=PLANTED-set-cookie"}, "X-Anything": {"PLANTED-custom-header"}, "Content-Type": {"application/json"},
			},
			Request: `{"method":"tools/call","params":{"arguments":{"body":"PLANTED post text","draft":"PLANTED draft text",` +
				`"encoded":"` + base64.StdEncoding.EncodeToString([]byte("PLANTED post text")) + `"},"requestState":"PLANTED-request-state"}}`,
			Response: "<html><li>PLANTED minutes in html</li></html>",
		}, {
			Hop: "client->proxy", Path: "/_feed/session", Request: "token=PLANTED-login-token&csrf=PLANTED-csrf",
		}},
		Logs: map[string][]string{"A": {
			"dial postgres://feed:PLANTED-db-password@127.0.0.1:5432/feed failed",
			"Authorization: Bearer PLANTED-bearer-token", "csrf=PLANTED-csrf digest=abc", "GET /approve/PLANTEDapprovalreference 200",
		}},
	}
	for name, secrets := range map[string][]string{"structural rules only": nil, "with the run's values": planted} {
		t.Run(name, func(t *testing.T) {
			out, err := Redact(trace, secrets)
			if err != nil {
				t.Fatal(err)
			}
			for _, value := range planted {
				for _, form := range []string{value, base64.StdEncoding.EncodeToString([]byte(value))} {
					if strings.Contains(string(out), form) {
						t.Errorf("%q survived redaction:\n%s", value, out)
					}
				}
			}
			for _, kept := range []string{"HTTP/2.0", "go1.28rc1", "tools/call", "/_feed/session", "application/json", "/approve/[redacted]"} {
				if !strings.Contains(string(out), kept) {
					t.Errorf("%q was lost", kept)
				}
			}
		})
	}
	// A value that only the run knows, in a place no rule covers.
	trace = Trace{Logs: map[string][]string{"A": {"unexpected PLANTED post text here"}}}
	out, err := Redact(trace, planted)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "PLANTED") {
		t.Errorf("known value survived in a log line: %s", out)
	}
}
