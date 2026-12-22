package validate

import "testing"

// The host and address rules follow the WHATWG URL host parser that browsers
// use for email domains and URL hosts, so each case is a host a browser accepts
// or rejects.
func TestIsValidHost(t *testing.T) {
	long := ""
	for len(long) < 254 {
		long += "a."
	}
	tests := []struct {
		name string
		host string
		want bool
	}{
		{name: "ascii domain", host: "example.com", want: true},
		{name: "underscore and hyphen", host: "my_host-1.example.com", want: true},
		{name: "empty", host: "", want: false},
		{name: "over 253 bytes", host: long[:254], want: false},
		{name: "leading dot", host: ".example.com", want: false},
		{name: "trailing dot", host: "example.com.", want: false},
		{name: "empty label", host: "example..com", want: false},
		{name: "unicode letters", host: "例子.测试", want: true},
		{name: "combining mark in a label", host: "e\u0301xample.com", want: true},
		{name: "non-letter symbol is rejected", host: "exa€mple.com", want: false},
		{name: "ASCII symbol is rejected", host: "exa!mple.com", want: false},
		{name: "numeric last label is an IPv4 address", host: "127.0.0.1", want: true},
		{name: "out of range IPv4 is rejected", host: "256.0.0.1", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isValidHost(tc.host); got != tc.want {
				t.Fatalf("isValidHost(%q) = %v, want %v", tc.host, got, tc.want)
			}
		})
	}
}

func TestIsValidEmailDomainRules(t *testing.T) {
	tests := []struct {
		email string
		want  bool
	}{
		{email: "user@example.com", want: true},
		{email: "user@exa_mple.com", want: false},
		{email: "user@-example.com", want: false},
		{email: "user@example-.com", want: false},
		{email: "user@a.com", want: true},
		{email: "@example.com", want: false},
	}
	for _, tc := range tests {
		if got := isValidEmail(tc.email); got != tc.want {
			t.Errorf("isValidEmail(%q) = %v, want %v", tc.email, got, tc.want)
		}
	}
}

func TestEndsInNumber(t *testing.T) {
	tests := []struct {
		label string
		want  bool
	}{
		{label: "123", want: true},
		{label: "0x1f", want: true},
		{label: "0XFF", want: true},
		{label: "0xg", want: false},
		{label: "12a", want: false},
		{label: "com", want: false},
		{label: "", want: false},
	}
	for _, tc := range tests {
		if got := endsInNumber(tc.label); got != tc.want {
			t.Errorf("endsInNumber(%q) = %v, want %v", tc.label, got, tc.want)
		}
	}
}

func TestIsValidIPv4(t *testing.T) {
	tests := []struct {
		name string
		host string
		want bool
	}{
		{name: "dotted quad", host: "192.168.0.1", want: true},
		{name: "hex first part and short form", host: "0x7f.1", want: true},
		{name: "octal part", host: "010.0.0.1", want: true},
		{name: "single 32-bit number", host: "4294967295", want: true},
		{name: "single number past 32 bits", host: "4294967296", want: false},
		{name: "first part above 255", host: "256.1.1.1", want: false},
		{name: "last part past its range", host: "1.2.3.256", want: false},
		{name: "five parts", host: "1.2.3.4.5", want: false},
		{name: "octal digit 8", host: "08.1.1.1", want: false},
		{name: "non-hex digit after 0x", host: "0xzz.1", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isValidIPv4(tc.host); got != tc.want {
				t.Fatalf("isValidIPv4(%q) = %v, want %v", tc.host, got, tc.want)
			}
		})
	}
}
