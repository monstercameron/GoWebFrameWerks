package fwlog

import (
	"strings"
	"testing"
)

func TestRedactValue(t *testing.T) {
	tests := []struct {
		name, key, value, want string
	}{
		{"sensitive key", "Password", "hunter2", "[REDACTED]"},
		{"sensitive key substring", "user_token_value", "abc", "[REDACTED]"},
		{"plain value", "sku", "A1", "A1"},
		{"bearer in value", "header", "Authorization: Bearer abc.def.ghi", "Authorization: Bearer [REDACTED]"},
		{"query token", "url", "https://x.test/?access_token=zzz&ok=1", "https://x.test/?access_token=[REDACTED]&ok=1"},
		{"empty key", "", "plain", "plain"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactValue(tc.key, tc.value)
			if tc.want != "" && !strings.EqualFold(got, tc.want) {
				t.Errorf("RedactValue(%q, %q) = %q, want %q", tc.key, tc.value, got, tc.want)
			}
		})
	}
}
