package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/wireadapter"
)

func TestWireFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
		bad  bool
	}{
		{name: "wire separate", args: []string{"--wire", "settings.json"}, want: "settings.json"},
		{name: "wire inline", args: []string{"--wire=settings.json"}, want: "settings.json"},
		{name: "wire with wasm", args: []string{"--wasm", "app.wasm", "--wire=settings.json"}, want: "settings.json"},
		{name: "duplicate wire", args: []string{"--wire", "one.json", "--wire=two.json"}, bad: true},
		{name: "unknown flag", args: []string{"--wire", "settings.json", "--token=private-value"}, bad: true},
		{name: "missing wire value", args: []string{"--wire"}, bad: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, errMsg := parseCheckFlags(tc.args)
			if tc.bad {
				if errMsg == "" {
					t.Fatal("parseCheckFlags accepted invalid flags")
				}
				return
			}
			if errMsg != "" || got.wirePath != tc.want {
				t.Fatalf("parseCheckFlags = (%q, %q), want wire path %q and no error", got.wirePath, errMsg, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{name: "status accepts pair", args: []string{"--url=https://example.invalid", "--app", "feed-a"}, want: true},
		{name: "status duplicate", args: []string{"--url", "https://example.invalid", "--url", "https://other.invalid", "--app", "feed-a"}},
		{name: "serve accepts pair", args: []string{"--wire", "settings.json", "--app=/tmp/app"}, want: true},
		{name: "serve unknown flag", args: []string{"--wire", "settings.json", "--app", "/tmp/app", "--credential=secret"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, second := "--url", "--app"
			if strings.HasPrefix(tc.name, "serve") {
				first = "--wire"
			}
			_, _, got := wirePair(tc.args, first, second)
			if got != tc.want {
				t.Fatalf("wirePair accepted = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWireDocument(t *testing.T) {
	t.Setenv("FW_WIRE_ADAPTER", "")
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	const limit = 1 << 20
	tests := []struct {
		name string
		path string
		want int
		bad  bool
	}{
		{name: "valid regular document", path: write("valid.json", []byte(`{"engine":"sqlite"}`)), want: len(`{"engine":"sqlite"}`)},
		{name: "size boundary accepted", path: write("boundary.json", []byte(strings.Repeat("x", limit))), want: limit},
		{name: "empty document rejected", path: write("empty.json", nil), bad: true},
		{name: "oversized document rejected", path: write("oversized.json", []byte(strings.Repeat("x", limit+1))), bad: true},
		{name: "directory rejected", path: dir, bad: true},
		{name: "missing document rejected", path: filepath.Join(dir, "missing.json"), bad: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readWireDocument(tc.path)
			if tc.bad {
				if !errors.Is(err, wireadapter.ErrInvalidRequest) {
					t.Fatalf("readWireDocument error = %v, want invalid request", err)
				}
				return
			}
			if err != nil || len(got) != tc.want {
				t.Fatalf("readWireDocument length/error = %d/%v, want %d/nil", len(got), err, tc.want)
			}
		})
	}

	validPath := write("request.json", []byte(`{"engine":"sqlite"}`))
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "status", args: []string{"status", "--url", "https://example.invalid", "--app", "feed-a"}},
		{name: "migrate", args: []string{"migrate", "plan", validPath}},
		{name: "serve", args: []string{"serve", "--wire", validPath, "--app", filepath.Join(dir, "app")}},
	} {
		t.Run(tc.name+" missing helper", func(t *testing.T) {
			code, messages := invokeWireTestCommand(t, tc.args)
			if code != exitMissingDep || !strings.Contains(messages, "trusted fw-wire executable") {
				t.Fatalf("command result = (%d, %q), want missing helper", code, messages)
			}
		})
	}
	t.Run("check wire missing helper", func(t *testing.T) {
		flags, errMsg := parseCheckFlags([]string{"--wire", validPath})
		if errMsg != "" || flags.wirePath != validPath {
			t.Fatalf("parseCheckFlags = (%q, %q), want accepted Wire path", flags.wirePath, errMsg)
		}
		_, _, err := inspectWire(context.Background(), flags.wirePath)
		if !errors.Is(err, errWireMissing) {
			t.Fatalf("inspectWire error = %v, want missing helper", err)
		}
	})

	t.Run("rejected argument is not echoed", func(t *testing.T) {
		secret := "private-wire-credential-7d92"
		code, messages := invokeWireTestCommand(t, []string{"status", "--url", "https://example.invalid", "--app", "feed-a", "--credential", secret})
		if code != exitUsageOrConfig {
			t.Fatalf("command exit = %d, want %d", code, exitUsageOrConfig)
		}
		if strings.Contains(messages, secret) || strings.Contains(messages, "--credential") {
			t.Fatalf("rejected argument leaked in output: %q", messages)
		}
	})
}

func invokeWireTestCommand(t *testing.T, args []string) (int, string) {
	t.Helper()
	var messages strings.Builder
	emit := func(code int, _ any, diagnostics []diag.Diagnostic, _ []string) int {
		for _, diagnostic := range diagnostics {
			messages.WriteString(diagnostic.Message)
		}
		return code
	}
	code := runWireCommand(context.Background(), args[0], args[1:], false, "", &messages, &messages, emit)
	return code, messages.String()
}
