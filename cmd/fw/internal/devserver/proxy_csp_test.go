package devserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const testDevSources = "'self' ws://localhost:3000 http://localhost:3000 ws://localhost:* ws://127.0.0.1:*"

// TestApplyDevCSP covers #235: the dev sources are added to what a policy allows,
// and nothing else in it changes.
func TestApplyDevCSP(t *testing.T) {
	const strictDefault = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; connect-src " +
		testDevSources + "; worker-src 'self'; object-src 'none'; base-uri 'self'"
	for _, tc := range []struct {
		name   string
		strict bool
		in     []string
		want   []string
	}{
		{"hosts of the app stay", true,
			[]string{"default-src 'self'; connect-src https://api.example.com; img-src data:"},
			[]string{"default-src 'self'; connect-src https://api.example.com " + testDevSources + "; img-src data:"}},
		{"sources are not repeated", true,
			[]string{"connect-src 'self' ws://localhost:*"},
			[]string{"connect-src 'self' ws://localhost:* ws://localhost:3000 http://localhost:3000 ws://127.0.0.1:*"}},
		{"none is dropped", true,
			[]string{"connect-src 'None'"}, []string{"connect-src " + testDevSources}},
		{"an empty list allows nothing", true,
			[]string{"connect-src"}, []string{"connect-src " + testDevSources}},
		{"default-src is carried over", true,
			[]string{"default-src https://cdn.example.com 'unsafe-inline' 'nonce-abc'; script-src 'self';"},
			[]string{"default-src https://cdn.example.com 'unsafe-inline' 'nonce-abc'; script-src 'self'; connect-src https://cdn.example.com " + testDevSources}},
		{"default-src none", true,
			[]string{"default-src 'none'"}, []string{"default-src 'none'; connect-src " + testDevSources}},
		{"a policy that limits no connection is unchanged", true,
			[]string{"img-src 'self'; object-src 'none'"}, []string{"img-src 'self'; object-src 'none'"}},
		{"names match whole and in any case", true,
			[]string{"connect-src-x https://a.example; Connect-Src https://b.example"},
			[]string{"connect-src-x https://a.example; Connect-Src https://b.example " + testDevSources}},
		{"default-src names match whole", true,
			[]string{"default-src-x 'none'"}, []string{"default-src-x 'none'"}},
		{"the first of two directives counts", true,
			[]string{"connect-src https://a.example; connect-src https://b.example"},
			[]string{"connect-src https://a.example " + testDevSources + "; connect-src https://b.example"}},
		{"every policy of every header", true,
			[]string{"connect-src https://a.example, default-src 'none'", "script-src 'self'", "connect-src https://b.example"},
			[]string{"connect-src https://a.example " + testDevSources + ", default-src 'none'; connect-src " + testDevSources,
				"script-src 'self'", "connect-src https://b.example " + testDevSources}},
		{"an app policy is relaxed without strictCSP too", false,
			[]string{"connect-src https://a.example"}, []string{"connect-src https://a.example " + testDevSources}},
		{"no policy, strict", true, nil, []string{strictDefault}},
		{"an empty policy is none", true, []string{" , "}, []string{strictDefault}},
		{"no policy, not strict", false, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{}
			for _, v := range tc.in {
				h.Add("Content-Security-Policy", v)
			}
			applyDevCSP(h, "localhost:3000", tc.strict, "")
			if got := h.Values("Content-Security-Policy"); !slices.Equal(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

// TestApplyDevCSPReportOnly checks that a report-only policy is relaxed, so that
// it does not report the dev client, and does not stand in for an enforced one.
func TestApplyDevCSPReportOnly(t *testing.T) {
	h := http.Header{}
	h.Set("Content-Security-Policy-Report-Only", "connect-src https://a.example")
	applyDevCSP(h, "localhost:3000", true, "")
	if got, want := h.Get("Content-Security-Policy-Report-Only"), "connect-src https://a.example "+testDevSources; got != want {
		t.Errorf("report-only: got %q, want %q", got, want)
	}
	if got := h.Get("Content-Security-Policy"); !strings.HasPrefix(got, "default-src 'self'; ") {
		t.Errorf("enforced: got %q, want the strict default", got)
	}
}

// TestDevProxyLeavesRefusedPagesAlone asks for pages through the proxy. A page
// that gets no dev client must keep its policy, and the other way round.
func TestDevProxyLeavesRefusedPagesAlone(t *testing.T) {
	const page = "<!doctype html><html><head></head><body>hi</body></html>"
	for _, tc := range []struct {
		name     string
		token    string
		status   int
		header   map[string]string
		wantTags bool
		wantSame bool // the policy arrives as sent
	}{
		{name: "ordinary page", token: "tok", header: map[string]string{"Content-Security-Policy": "connect-src 'none'"}, wantTags: true},
		{name: "sandbox", token: "tok", header: map[string]string{"Content-Security-Policy": "default-src 'none'; Sandbox allow-scripts"}, wantSame: true},
		{name: "sandbox in a second policy", token: "tok", header: map[string]string{"Content-Security-Policy": "connect-src 'none', sandbox"}, wantSame: true},
		{name: "sandbox is a whole name", token: "tok", header: map[string]string{"Content-Security-Policy": "connect-src 'none'; sandbox-x"}, wantTags: true},
		{name: "sandbox is ignored in report-only", token: "tok", header: map[string]string{
			"Content-Security-Policy": "connect-src 'none'", "Content-Security-Policy-Report-Only": "sandbox"}, wantTags: true},
		{name: "opt-out", token: "tok", header: map[string]string{"X-FW-Dev": "Off", "Content-Security-Policy": "connect-src 'none'"}, wantSame: true},
		{name: "opt-out without a policy", token: "tok", header: map[string]string{"X-FW-Dev": "off"}, wantSame: true},
		{name: "another value is no opt-out", token: "tok", header: map[string]string{"X-FW-Dev": "on", "Content-Security-Policy": "connect-src 'none'"}, wantTags: true},
		{name: "no dev token", header: map[string]string{"Content-Security-Policy": "connect-src 'none'"}, wantSame: true},
		{name: "byte range", token: "tok", status: http.StatusPartialContent, header: map[string]string{"Content-Security-Policy": "connect-src 'none'"}, wantSame: true},
		{name: "unreadable coding", token: "tok", header: map[string]string{"Content-Encoding": "zstd", "Content-Security-Policy": "connect-src 'none'"}, wantSame: true},
		// The browser puts these headers on the document it holds, which has the tags.
		{name: "not modified", token: "tok", status: http.StatusNotModified, header: map[string]string{"Content-Security-Policy": "connect-src 'none'"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				if tc.status != http.StatusNotModified {
					_, _ = io.WriteString(w, page)
				}
			}))
			t.Cleanup(upstream.Close)
			front := httptest.NewServer(newAppProxyHandler(func() string { return upstream.URL }, nil, t.TempDir(), "", "", tc.token, "localhost:3000", true, false, ""))
			t.Cleanup(front.Close)

			resp, err := http.Get(front.URL + "/")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(body), "fw-dev-session"); got != tc.wantTags {
				t.Errorf("dev tags in the page: got %v, want %v", got, tc.wantTags)
			}
			if !tc.wantTags && tc.status != http.StatusNotModified && string(body) != page {
				t.Errorf("body: got %q, want it unchanged", body)
			}
			got, sent := resp.Header.Get("Content-Security-Policy"), tc.header["Content-Security-Policy"]
			if tc.wantSame && got != sent {
				t.Errorf("policy: got %q, want %q as sent", got, sent)
			}
			if !tc.wantSame && !strings.Contains(got, "connect-src "+testDevSources) {
				t.Errorf("policy: got %q, want the dev sources in it", got)
			}
			if got, want := resp.Header.Get("X-FW-Dev"), tc.header["X-FW-Dev"]; got != want {
				t.Errorf("X-FW-Dev: got %q, want %q passed on", got, want)
			}
		})
	}
}
