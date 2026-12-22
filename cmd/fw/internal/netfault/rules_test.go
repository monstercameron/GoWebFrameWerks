package netfault

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  Request
		ok   bool
	}{
		{"read only", Request{}, true},
		{"status by rpc", Request{Rules: []Rule{{RPC: "a", Status: 503}}}, true},
		{"delay then abort", Request{Rules: []Rule{{URL: "*", DelayMs: 5, Abort: true}}}, true},
		{"socket close", Request{CloseSockets: &SocketClose{Code: 4001}}, true},
		{"matches nothing", Request{Rules: []Rule{{Status: 500}}}, false},
		{"does nothing", Request{Rules: []Rule{{RPC: "a"}}}, false},
		{"status and abort", Request{Rules: []Rule{{RPC: "a", Status: 500, Abort: true}}}, false},
		{"hang and delay", Request{Rules: []Rule{{RPC: "a", Hang: true, DelayMs: 1}}}, false},
		{"bad status", Request{Rules: []Rule{{RPC: "a", Status: 99}}}, false},
		{"long delay", Request{Rules: []Rule{{RPC: "a", DelayMs: maxDelayMs + 1}}}, false},
		{"once and times", Request{Rules: []Rule{{RPC: "a", Abort: true, Once: true, Times: 2}}}, false},
		{"body without status", Request{Rules: []Rule{{RPC: "a", Abort: true, Body: json.RawMessage(`1`)}}}, false},
		{"reserved close code", Request{CloseSockets: &SocketClose{Code: 1006}}, false},
		{"too many", Request{Rules: make([]Rule, maxRules+1)}, false},
		{"binary body", Request{Rules: []Rule{{RPC: "a", Status: 200, BodyBase64: "AAEC"}}}, true},
		{"binary body without status", Request{Rules: []Rule{{RPC: "a", BodyBase64: "AAEC"}}}, false},
		{"binary body not base64", Request{Rules: []Rule{{RPC: "a", Status: 200, BodyBase64: "%%"}}}, false},
		{"body and binary body", Request{Rules: []Rule{{RPC: "a", Status: 200, Body: json.RawMessage(`1`), BodyBase64: "AAEC"}}}, false},
		{"binary body too large", Request{Rules: []Rule{{RPC: "a", Status: 200, BodyBase64: strings.Repeat("AAAA", maxBodyBytes)}}}, false},
		{"socket close by method", Request{CloseSockets: &SocketClose{Method: "/chat.Echo/Say", Code: 4001}}, true},
		{"socket method without slash", Request{CloseSockets: &SocketClose{Method: "chat.Echo/Say"}}, false},
		{"socket method with url", Request{CloseSockets: &SocketClose{Method: "/chat.Echo/Say", URL: "/grpc"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.req)
			if (err == nil) != tc.ok {
				t.Fatalf("Validate = %v, want ok %v", err, tc.ok)
			}
			var coded *Error
			if err != nil && (!errors.As(err, &coded) || coded.FWCode() != CodeInvalid) {
				t.Errorf("error = %#v, want code %s", err, CodeInvalid)
			}
		})
	}
}

func TestMatchURL(t *testing.T) {
	const url = "http://127.0.0.1:1/_fw/rpc/cart.add?in=1"
	for _, tc := range []struct {
		pattern string
		want    bool
	}{
		{"cart.add", true},
		{"cart.remove", false},
		{"*", true},
		{"*/_fw/rpc/*", true},
		{"http://*cart*", true},
		{"*cart.add", false},
		{"*in=1", true},
		{"https://*", false},
		{"*rpc*rpc*", false},
	} {
		if got := MatchURL(tc.pattern, url); got != tc.want {
			t.Errorf("MatchURL(%q) = %v, want %v", tc.pattern, got, tc.want)
		}
	}
}

func TestPickCountsAndSpends(t *testing.T) {
	in := New(nil)
	in.rules = []*RuleState{{Rule: Rule{RPC: "a", Status: 500, Once: true}}, {Rule: Rule{URL: "*", Abort: true, Times: 2}}}
	var got []int
	for range 4 {
		rule, ok := in.pick("http://h/_fw/rpc/a")
		switch {
		case !ok:
			got = append(got, 0)
		case rule.Abort:
			got = append(got, 1)
		default:
			got = append(got, rule.Status)
		}
	}
	want := []int{500, 1, 1, 0}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("applied = %v, want %v", got, want)
		}
	}
	st := in.State()
	if st.Rules[0].Hits != 1 || st.Rules[1].Hits != 2 || !st.Rules[1].Spent {
		t.Errorf("state = %+v, want both rules spent", st.Rules)
	}
	if _, ok := in.pick("http://h/_fw/dev/client.js"); ok {
		t.Errorf("a dev server route was faulted")
	}
}

func TestResponseBody(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{``, ""},
		{`null`, ""},
		{`"plain text"`, "plain text"},
		{`{"code":"X"}`, `{"code":"X"}`},
	} {
		if got := string(Rule{Body: json.RawMessage(tc.body)}.responseBody()); got != tc.want {
			t.Errorf("responseBody(%s) = %q, want %q", tc.body, got, tc.want)
		}
	}
}

func TestResponseBodyDecodesBinary(t *testing.T) {
	want := []byte{0, 1, 2, 0xff}
	r := Rule{RPC: "a", Status: 200, BodyBase64: base64.StdEncoding.EncodeToString(want)}
	if got := r.responseBody(); string(got) != string(want) {
		t.Errorf("got %v, want the exact bytes %v", got, want)
	}
	fill := fulfillParams("id", r)
	for _, h := range fill.ResponseHeaders {
		if h.Name == "Content-Type" && h.Value != "application/octet-stream" {
			t.Errorf("got Content-Type %q, want application/octet-stream for a binary body", h.Value)
		}
	}
	if fill.ResponseCode != 200 || string(fill.Body) != string(want) {
		t.Errorf("got status %d and body %v, want 200 and %v", fill.ResponseCode, fill.Body, want)
	}
}
