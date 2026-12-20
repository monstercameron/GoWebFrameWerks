package validate_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// URL is a pure FieldRule, so each input is checked directly. The table covers
// the scheme, authority, IPv6, port and host-label branches of the validator.
func TestURLRuleAcceptsAndRejects(t *testing.T) {
	const msg = "bad url"
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{"empty is left to Required", "", true},
		{"plain http", "http://example.com", true},
		{"https with path and port", "https://example.com:8443/a/b", true},
		{"userinfo before host", "http://user@example.com", true},
		{"ipv6 literal", "http://[::1]/", true},
		{"ipv6 literal with port", "https://[2001:db8::1]:443/", true},
		{"missing scheme", "example.com", false},
		{"unsupported scheme", "ftp://example.com", false},
		{"empty host", "http://", false},
		{"userinfo with no host", "http://user@", false},
		{"at sign first in authority", "http://@example.com", false},
		{"empty ipv6 literal", "http://[]/", false},
		{"non-hex ipv6 literal", "http://[zz]/", false},
		{"ipv6 tail not a port", "http://[::1]x", false},
		{"ipv6 port out of range", "http://[::1]:0", false},
		{"two colons outside ipv6", "http://a:b:c/", false},
		{"empty port", "http://example.com:/", false},
		{"non-digit port", "http://example.com:8x/", false},
		{"port zero", "http://example.com:0/", false},
		{"port above 65535", "http://example.com:70000/", false},
		{"leading dot host", "http://.example.com", false},
		{"trailing dot host", "http://example.com./", false},
		{"double dot host", "http://a..b.com", false},
		{"label starts with hyphen", "http://-a.com", false},
		{"label ends with hyphen", "http://a-.com", false},
		{"underscore in host", "http://a_b.com", true},
		{"unicode IDN host", "http://m\u00fcnchen.de/", true},
		{"punycode IDN host", "http://xn--mnchen-3ya.de/", true},
		{"dotted quad", "http://1.2.3.4/", true},
		{"hex IPv4 part", "http://0x7f.1/", true},
		{"IPv4 part above 255", "http://999.999.999.999/", false},
		{"IPv4 last part too large", "http://1.2.3.256/", false},
		{"numeric-looking TLD not IPv4", "http://example.123/", false},
		{"label longer than 63", "http://" + repeat('a', 64) + ".com", false},
		{"host longer than 253", "http://" + repeat('a', 63) + "." + repeat('b', 63) + "." + repeat('c', 63) + "." + repeat('d', 63) + "/", false},
	}
	rule := validate.URL(msg)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := rule(tc.input)
			want := ""
			if !tc.valid {
				want = msg
			}
			if got != want {
				t.Fatalf("URL(%q) = %q, want %q", tc.input, got, want)
			}
		})
	}
}

// repeat returns n copies of c; a helper for length-boundary inputs.
func repeat(c byte, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = c
	}
	return string(b)
}
