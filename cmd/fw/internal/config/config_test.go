package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{
			name:   "default config is valid",
			mutate: func(c *Config) {},
		},
		{
			name:    "invalid schema version",
			mutate:  func(c *Config) { c.SchemaVersion = 99 },
			wantErr: "unsupported schemaVersion",
		},
		{
			name:    "invalid ssrMode",
			mutate:  func(c *Config) { c.Features.SSRMode = "invalid" },
			wantErr: "invalid features.ssrMode",
		},
		{
			name: "hashMode requires csr",
			mutate: func(c *Config) {
				c.Features.HashMode = true
				c.Features.SSRMode = "stream"
			},
			wantErr: "requires features.ssrMode=\"csr\"",
		},
		{
			name: "hashMode with csr is valid",
			mutate: func(c *Config) {
				c.Features.HashMode = true
				c.Features.SSRMode = "csr"
			},
		},
		{
			name:    "invalid crossOriginIsolation",
			mutate:  func(c *Config) { c.Security.CrossOriginIsolation = "unsafe" },
			wantErr: "invalid security.crossOriginIsolation",
		},
		{
			name:    "toolexec blocked",
			mutate:  func(c *Config) { c.Build.Flags = []string{"-toolexec=/bin/sh"} },
			wantErr: "forbidden",
		},
		{
			name:    "shell metacharacters blocked",
			mutate:  func(c *Config) { c.Build.Flags = []string{"-tags=prod;rm"} },
			wantErr: "metacharacters",
		},
		{
			name:    "path traversal blocked",
			mutate:  func(c *Config) { c.Build.Flags = []string{"-tags=../evil"} },
			wantErr: "traversal",
		},
		{
			name:   "safe flags allowed",
			mutate: func(c *Config) { c.Build.Flags = []string{"-trimpath", "-tags=production", "-ldflags=-s -w"} },
		},
		{
			name:    "clientPkg flag injection blocked",
			mutate:  func(c *Config) { c.App.ClientPkg = "-toolexec=evil" },
			wantErr: "flag injection blocked",
		},
		{
			name:    "serverPkg flag injection blocked",
			mutate:  func(c *Config) { c.App.ServerPkg = "-ldflags=evil" },
			wantErr: "flag injection blocked",
		},
		{
			name:    "outDir absolute path blocked",
			mutate:  func(c *Config) { c.App.OutDir = "/tmp/outside" },
			wantErr: "must be a relative path",
		},
		{
			name:    "publicDir parent traversal blocked",
			mutate:  func(c *Config) { c.App.PublicDir = "../outside" },
			wantErr: "escapes project root",
		},
		{
			name:   "clientPkg wildcard pattern allowed",
			mutate: func(c *Config) { c.App.ClientPkg = "./..." },
		},
		{
			name:   "empty target paths allowed",
			mutate: func(c *Config) { c.Targets = TargetsConfig{} },
		},
		{
			name:    "targets.routes parent traversal blocked",
			mutate:  func(c *Config) { c.Targets.Routes = "../outside.go" },
			wantErr: "escapes project root",
		},
		{
			name:    "targets.rpc inner dotdot segment blocked",
			mutate:  func(c *Config) { c.Targets.RPC = "shared/../evil.go" },
			wantErr: "forbidden '..'",
		},
		{
			name:    "targets.rpcHandlers absolute path blocked",
			mutate:  func(c *Config) { c.Targets.RPCHandlers = "/etc/passwd" },
			wantErr: "must be a relative path",
		},
		{
			name:    "targets.theme control byte blocked",
			mutate:  func(c *Config) { c.Targets.Theme = "ui/theme\x00.go" },
			wantErr: "control bytes",
		},
		{
			name:    "negative maxWasmRawBytes rejected",
			mutate:  func(c *Config) { c.Budgets.MaxWasmRawBytes = -1 },
			wantErr: "budgets.maxWasmRawBytes must be >= 0",
		},
		{
			name:    "negative maxWasmBrotliBytes rejected",
			mutate:  func(c *Config) { c.Budgets.MaxWasmBrotliBytes = -5 },
			wantErr: "budgets.maxWasmBrotliBytes must be >= 0",
		},
		{
			name:    "negative maxStartupMs rejected",
			mutate:  func(c *Config) { c.Budgets.MaxStartupMs = -10 },
			wantErr: "budgets.maxStartupMs must be >= 0",
		},
		{
			name: "valid routeBudgets allowed",
			mutate: func(c *Config) {
				c.Budgets.RouteBudgets = map[string]int64{
					"admin":            262144,
					"/checkout":        131072,
					"settings/profile": 65536,
					"*":                524288,
				}
			},
		},
		{
			name: "negative routeBudget rejected",
			mutate: func(c *Config) {
				c.Budgets.RouteBudgets = map[string]int64{"admin": -1}
			},
			wantErr: "must be >= 0",
		},
		{
			name: "routeBudget traversal rejected",
			mutate: func(c *Config) {
				c.Budgets.RouteBudgets = map[string]int64{"../outside": 1024}
			},
			wantErr: "forbidden '..'",
		},
		{
			name: "routeBudget flag injection rejected",
			mutate: func(c *Config) {
				c.Budgets.RouteBudgets = map[string]int64{"-flag": 1024}
			},
			wantErr: "cannot start with '-'",
		},
		{
			name: "routeBudget backslash rejected",
			mutate: func(c *Config) {
				c.Budgets.RouteBudgets = map[string]int64{`admin\x`: 1024}
			},
			wantErr: "backslashes",
		},
		{
			name: "routeBudget drive letter rejected",
			mutate: func(c *Config) {
				c.Budgets.RouteBudgets = map[string]int64{"C:/admin": 1024}
			},
			wantErr: "drive letters",
		},
		{
			name: "routeBudget whitespace rejected",
			mutate: func(c *Config) {
				c.Budgets.RouteBudgets = map[string]int64{"ad min": 1024}
			},
			wantErr: "forbidden whitespace",
		},
		{
			name: "routeBudget shell metacharacter rejected",
			mutate: func(c *Config) {
				c.Budgets.RouteBudgets = map[string]int64{"admin;rm": 1024}
			},
			wantErr: "forbidden characters",
		},
		{
			name: "routeBudget control byte rejected",
			mutate: func(c *Config) {
				c.Budgets.RouteBudgets = map[string]int64{"ad\x01min": 1024}
			},
			wantErr: "control bytes",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(&cfg)
			err := Validate(cfg)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestValidatePackagePath(t *testing.T) {
	valid := []string{".", "./cmd/client", "./...", "example.com/app/cmd/client"}
	for _, p := range valid {
		if err := ValidatePackagePath(p); err != nil {
			t.Errorf("ValidatePackagePath(%q) unexpected error: %v", p, err)
		}
	}
	invalid := []string{
		"",
		"-toolexec=/bin/sh",
		"-ldflags=-s",
		"../evil",
		"cmd/../evil",
		"cmd/client;rm",
		"cmd/client evil",
		"cmd/client\nevil",
		"cmd/client\x00",
	}
	for _, p := range invalid {
		if err := ValidatePackagePath(p); err == nil {
			t.Errorf("ValidatePackagePath(%q) succeeded, want error", p)
		}
	}
}

func TestLoadWithEnvAndSave(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "fw.json")
	cfg := Default()
	cfg.Features.SSRMode = "buffered"
	if err := Save(cfgPath, cfg); err != nil {
		t.Fatalf("Save() err = %v", err)
	}

	env := map[string]string{
		"FW_SSR_MODE":               "csr",
		"FW_HASH_MODE":              "true",
		"FW_DEV_DEBOUNCE_MS":        "75",
		"FW_BUILD_COMPRESS":         "br, gz",
		"FW_BUILD_EXPERIMENTAL":     "true",
		"FW_CROSS_ORIGIN_ISOLATION": "credentialless",
	}
	loaded, err := LoadWithEnv(dir, "", func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	})
	if err != nil {
		t.Fatalf("LoadWithEnv() err = %v", err)
	}
	if loaded.Features.SSRMode != "csr" {
		t.Fatalf("SSRMode = %q, want %q", loaded.Features.SSRMode, "csr")
	}
	if !loaded.Features.HashMode {
		t.Fatalf("HashMode = false, want true")
	}
	if !loaded.Build.Experimental {
		t.Fatalf("Build.Experimental = false, want true")
	}
	if loaded.Dev.DebounceMs != 75 {
		t.Fatalf("DebounceMs = %d, want 75", loaded.Dev.DebounceMs)
	}
	if loaded.Security.CrossOriginIsolation != "credentialless" {
		t.Fatalf("CrossOriginIsolation = %q, want credentialless", loaded.Security.CrossOriginIsolation)
	}
}

func TestEmitManifest(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "dist")
	m := Manifest{
		BuildHash: "abc123",
		Features:  Default().Features,
		Security:  Default().Security,
		Assets: ManifestAssets{
			Wasm:     "app.abc123.wasm",
			WasmExec: "wasm_exec.abc123.js",
			Loader:   "loader.abc123.js",
		},
		SRI: map[string]string{
			"app.abc123.wasm": "sha384-deadbeef",
		},
	}
	if err := EmitManifest(outDir, m); err != nil {
		t.Fatalf("EmitManifest() err = %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(outDir, "fw-manifest.json"))
	if err != nil {
		t.Fatalf("ReadFile() err = %v", err)
	}
	var got Manifest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() err = %v", err)
	}
	if got.BuildHash != "abc123" || got.SchemaVersion != SchemaVersionV1 {
		t.Fatalf("got manifest %+v, want buildHash abc123 and schemaVersion 1", got)
	}
}
