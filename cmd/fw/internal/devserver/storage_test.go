package devserver

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

func TestRedactValue(t *testing.T) {
	tests := []struct{ name, key, value, want string }{
		{"empty", "token", "", ""},
		{"secret key", "authToken", "abc123", telemetry.Redacted},
		{"plain", "theme", "dark", "dark"},
		{"nested secret", "prefs", `{"password":"x","theme":"dark"}`, `{"password":"` + telemetry.Redacted + `","theme":"dark"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := redactValue(tc.key, tc.value); got != tc.want {
				t.Errorf("redactValue(%q, %q): got %q, want %q", tc.key, tc.value, got, tc.want)
			}
		})
	}
}

func TestExpandPermissions(t *testing.T) {
	got, err := expandPermissions([]string{"clipboard", "camera"})
	if err != nil || len(got) != 3 {
		t.Errorf("expandPermissions: got %v, %v; want clipboard read and write and camera", got, err)
	}
	if _, err := expandPermissions([]string{"everything"}); err == nil {
		t.Errorf("expandPermissions(everything): got nil, want an error")
	}
}
