//go:build !js || !wasm

package app

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestResolvePeer(t *testing.T) {
	type hdr = map[string][]string
	tests := []struct {
		name       string
		remote     string
		host       string
		headers    hdr
		tls        bool
		status     int
		wantClient string
		wantHost   string
		wantScheme string
	}{
		{name: "direct IPv4", remote: "192.0.2.8:1234", status: 200, wantClient: "192.0.2.8", wantHost: "example.test", wantScheme: "http"},
		{name: "direct IPv6", remote: "[2001:db8::8]:1234", status: 200, wantClient: "2001:db8::8", wantHost: "example.test", wantScheme: "http"},
		{name: "direct IPv4-mapped", remote: "[::ffff:192.0.2.8]:1234", status: 200, wantClient: "192.0.2.8", wantHost: "example.test", wantScheme: "http"},
		{name: "direct TLS", remote: "192.0.2.8:1", tls: true, status: 200, wantClient: "192.0.2.8", wantHost: "example.test", wantScheme: "https"},
		{name: "non-IP remote", remote: "pipe", status: 200, wantClient: "", wantHost: "example.test", wantScheme: "http"},
		{name: "untrusted spoof ignored", remote: "192.0.2.8:1234", status: 200, wantClient: "192.0.2.8", wantHost: "example.test", wantScheme: "http",
			headers: hdr{"X-Forwarded-For": {"203.0.113.9"}, "X-Forwarded-Proto": {"https"}, "X-Forwarded-Host": {"evil.test"}, "Forwarded": {"for=1.1.1.1"}}},
		{name: "untrusted garbage ignored", remote: "192.0.2.8:1234", status: 200, wantClient: "192.0.2.8", wantHost: "example.test", wantScheme: "http",
			headers: hdr{"X-Forwarded-For": {"bad", "worse"}, "X-Forwarded-Host": {"a/b"}}},
		{name: "trusted IPv4 chain", remote: "10.0.0.2:1", status: 200, wantClient: "198.51.100.7", wantHost: "example.test", wantScheme: "http",
			headers: hdr{"X-Forwarded-For": {"198.51.100.7, 10.0.0.1"}}},
		{name: "multi-hop skips client-supplied left entries", remote: "10.0.0.2:1", status: 200, wantClient: "198.51.100.7", wantHost: "example.test", wantScheme: "http",
			headers: hdr{"X-Forwarded-For": {"1.2.3.4, 198.51.100.7, 10.0.0.9, 10.0.0.1"}}},
		{name: "trusted IPv6 client", remote: "10.0.0.2:1", status: 200, wantClient: "2001:db8::1", wantHost: "example.test", wantScheme: "http",
			headers: hdr{"X-Forwarded-For": {"2001:db8::1"}}},
		{name: "trusted IPv4-mapped client", remote: "10.0.0.2:1", status: 200, wantClient: "198.51.100.7", wantHost: "example.test", wantScheme: "http",
			headers: hdr{"X-Forwarded-For": {"::ffff:198.51.100.7"}}},
		{name: "trusted IPv4-mapped peer", remote: "[::ffff:10.0.0.2]:1", status: 200, wantClient: "198.51.100.7", wantHost: "example.test", wantScheme: "http",
			headers: hdr{"X-Forwarded-For": {"198.51.100.7"}}},
		{name: "fully trusted chain uses leftmost", remote: "10.0.0.2:1", status: 200, wantClient: "10.0.0.5", wantHost: "example.test", wantScheme: "http",
			headers: hdr{"X-Forwarded-For": {"10.0.0.5, 10.0.0.1"}}},
		{name: "trusted without headers is the peer", remote: "10.0.0.2:1", status: 200, wantClient: "10.0.0.2", wantHost: "example.test", wantScheme: "http"},
		{name: "trusted proto and host", remote: "10.0.0.2:1", status: 200, wantClient: "10.0.0.2", wantHost: "app.example.com:8443", wantScheme: "https",
			headers: hdr{"X-Forwarded-Proto": {"https"}, "X-Forwarded-Host": {"App.Example.com:8443"}}},
		{name: "trusted bracketed IPv6 host", remote: "10.0.0.2:1", status: 200, wantClient: "10.0.0.2", wantHost: "[2001:db8::1]:443", wantScheme: "http",
			headers: hdr{"X-Forwarded-Host": {"[2001:db8::1]:443"}}},
		{name: "duplicate XFF", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-For": {"1.1.1.1", "2.2.2.2"}}},
		{name: "duplicate proto", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Proto": {"http", "https"}}},
		{name: "duplicate host", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a.test", "b.test"}}},
		{name: "Forwarded rejected when trusted", remote: "10.0.0.2:1", status: 400, headers: hdr{"Forwarded": {"for=1.1.1.1"}}},
		{name: "bad XFF entry", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-For": {"bad"}}},
		{name: "empty XFF entry", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-For": {"1.1.1.1,,10.0.0.1"}}},
		{name: "empty XFF value", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-For": {""}}},
		{name: "bad proto", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Proto": {"ftp"}}},
		{name: "proto list", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Proto": {"https,http"}}},
		{name: "host list", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a.test,b.test"}}},
		{name: "host slash", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a.test/x"}}},
		{name: "host userinfo", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"u@a.test"}}},
		{name: "host query", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a.test?x"}}},
		{name: "host fragment", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a.test#x"}}},
		{name: "host backslash", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {`a.test\x`}}},
		{name: "host control byte", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a\x01.test"}}},
		{name: "host space", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a .test"}}},
		{name: "host empty", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {""}}},
		{name: "host only port", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {":80"}}},
		{name: "host empty port", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a.test:"}}},
		{name: "host big port", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a.test:65536"}}},
		{name: "host letter port", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"a.test:80a"}}},
		{name: "host unbracketed IPv6", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"2001:db8::1"}}},
		{name: "host bad bracket", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"[2001:db8::1"}}},
		{name: "host bracket IPv4", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"[1.2.3.4]"}}},
		{name: "host bracket junk after", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"[::1]x"}}},
		{name: "host bracket empty port", remote: "10.0.0.2:1", status: 400, headers: hdr{"X-Forwarded-Host": {"[::1]:"}}},
		{name: "r.Host invalid untrusted", remote: "192.0.2.8:1", host: "a.test/x", status: 400},
		{name: "r.Host empty", remote: "192.0.2.8:1", host: "-", status: 400},
		{name: "r.Host IPv6 literal", remote: "192.0.2.8:1", host: "[::1]:8080", status: 200, wantClient: "192.0.2.8", wantHost: "[::1]:8080", wantScheme: "http"},
	}
	mw := ResolvePeer("10.0.0.0/8")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got Peer
			var called bool
			next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				called = true
				got, _ = PeerFrom(r.Context())
			})
			r := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
			r.RemoteAddr = tt.remote
			switch tt.host {
			case "":
			case "-":
				r.Host = ""
			default:
				r.Host = tt.host
			}
			if tt.tls {
				r.TLS = &tls.ConnectionState{}
			}
			for k, vs := range tt.headers {
				r.Header[http.CanonicalHeaderKey(k)] = vs
			}
			w := httptest.NewRecorder()
			mw(next).ServeHTTP(w, r)
			if w.Code != tt.status {
				t.Fatalf("got status %v, want %v", w.Code, tt.status)
			}
			if tt.status != 200 {
				if called {
					t.Fatal("handler ran for a rejected request")
				}
				return
			}
			var want netip.Addr
			if tt.wantClient != "" {
				want = netip.MustParseAddr(tt.wantClient)
			}
			if got.Client != want {
				t.Errorf("got client %v, want %v", got.Client, want)
			}
			if got.Host != tt.wantHost {
				t.Errorf("got host %q, want %q", got.Host, tt.wantHost)
			}
			if got.Scheme != tt.wantScheme {
				t.Errorf("got scheme %q, want %q", got.Scheme, tt.wantScheme)
			}
			if got.Raw != tt.remote {
				t.Errorf("got raw %q, want %q", got.Raw, tt.remote)
			}
		})
	}
}

func TestResolvePeerNoTrust(t *testing.T) {
	var got Peer
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got, _ = PeerFrom(r.Context()) })
	r := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
	r.RemoteAddr = "10.0.0.2:1"
	r.Header.Set("X-Forwarded-For", "198.51.100.7")
	ResolvePeer()(next).ServeHTTP(httptest.NewRecorder(), r)
	if want := netip.MustParseAddr("10.0.0.2"); got.Client != want {
		t.Fatalf("got client %v, want %v", got.Client, want)
	}
}

func TestPeerFromAbsent(t *testing.T) {
	if _, ok := PeerFrom(httptest.NewRequest(http.MethodGet, "/", nil).Context()); ok {
		t.Fatal("got peer, want none")
	}
}

func TestResolvePeerNilNext(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	ResolvePeer()(nil).ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("got status %v, want %v", w.Code, http.StatusNotFound)
	}
}

func TestResolvePeerInvalidCIDR(t *testing.T) {
	for _, cidr := range []string{"nope", "10.0.0.0", "10.0.0.0/33", ""} {
		t.Run(cidr, func(t *testing.T) {
			defer func() {
				e, ok := recover().(*errcode.Error)
				if !ok || e.Code != errcode.AppInvalidConfig {
					t.Fatalf("got panic %v, want %v", e, errcode.AppInvalidConfig)
				}
			}()
			ResolvePeer("10.0.0.0/8", cidr)
		})
	}
}
