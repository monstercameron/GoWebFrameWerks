package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestVetAcceptsPackagePattern covers #34: fw vet takes one package pattern or
// directory and scans only that tree, defaulting to the working directory.
func TestVetAcceptsPackagePattern(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "top.go"), []byte("package top\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.go"), []byte("package sub\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Cleanup(func() { _ = os.Chdir(wd) })

	cases := []struct {
		name    string
		args    []string
		wantN   int
		wantErr bool
	}{
		{name: "default scans whole tree", args: []string{"vet"}, wantN: 2},
		{name: "recursive pattern scopes to dir", args: []string{"vet", "./sub/..."}, wantN: 1},
		{name: "plain dir scopes to dir", args: []string{"vet", "sub"}, wantN: 1},
		{name: "missing dir is usage error", args: []string{"vet", "./nope/..."}, wantErr: true},
		{name: "two patterns rejected", args: []string{"vet", "./sub", "./sub"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), append([]string{"--json"}, tc.args...), &stdout, &stderr)
			if tc.wantErr {
				if code != exitUsageOrConfig {
					t.Fatalf("code = %d, want %d; stderr=%s", code, exitUsageOrConfig, stderr.String())
				}
				return
			}
			var env struct {
				Data struct {
					FilesScanned int `json:"FilesScanned"`
				} `json:"data"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
				t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
			}
			if env.Data.FilesScanned != tc.wantN {
				t.Fatalf("FilesScanned got %d, want %d (code %d)", env.Data.FilesScanned, tc.wantN, code)
			}
		})
	}
}
