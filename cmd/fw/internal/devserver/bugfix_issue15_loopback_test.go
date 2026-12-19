package devserver

import "testing"

// TestBugfixIssue15LoopbackHostForms covers #15 item 19: a bare IPv6 loopback
// literal ("::1") has colons but no port, so net.SplitHostPort rejects it and
// the host used to be refused. Bracketed and ported forms must keep working.
func TestBugfixIssue15LoopbackHostForms(t *testing.T) {
	cases := []struct {
		name string
		host string
		want bool
	}{
		{name: "bare ipv6 loopback", host: "::1", want: true},
		{name: "bracketed ipv6 loopback", host: "[::1]", want: true},
		{name: "bracketed ipv6 loopback with port", host: "[::1]:5173", want: true},
		{name: "ipv4 loopback with port", host: "127.0.0.1:5173", want: true},
		{name: "localhost", host: "localhost:8080", want: true},
		{name: "bare ipv6 non-loopback", host: "2001:db8::1", want: false},
		{name: "bare ipv6 unspecified", host: "::", want: false},
		{name: "empty", host: "", want: false},
		{name: "non-loopback name", host: "example.com:80", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isAllowedLoopbackHost(tc.host); got != tc.want {
				t.Fatalf("isAllowedLoopbackHost(%q) got %v, want %v", tc.host, got, tc.want)
			}
		})
	}
}
