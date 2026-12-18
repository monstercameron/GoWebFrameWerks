package builder

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func seedDeployDist(t *testing.T, distDir string) {
	t.Helper()
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.abc123.wasm"), []byte("wasm-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "wasm_exec.def456.js"), []byte("wasm-exec"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "loader.789012.js"), []byte("loader"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := config.EmitManifest(distDir, config.Manifest{
		SchemaVersion: config.SchemaVersionV1,
		BuildHash:     "abc123",
		Assets: config.ManifestAssets{
			Wasm:     "app.abc123.wasm",
			WasmExec: "wasm_exec.def456.js",
			Loader:   "loader.789012.js",
		},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDeployFlyDryRunAndNoOverwrite(t *testing.T) {
	projDir := t.TempDir()
	cfg := config.Default()

	res, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: projDir,
		Target:     "fly",
		AppName:    "My Cool App!",
		DryRun:     true,
		Config:     cfg,
	})
	if err != nil {
		t.Fatalf("Deploy(fly, dry-run) err = %v", err)
	}
	if res.Target != "fly" || !res.DryRun || res.AppName != "my-cool-app" {
		t.Fatalf("unexpected deploy result metadata: %+v", res)
	}
	if !reflect.DeepEqual(res.Commands, [][]string{{"flyctl", "deploy"}}) {
		t.Fatalf("unexpected fly commands: %v", res.Commands)
	}

	dfBytes, err := os.ReadFile(filepath.Join(projDir, "Dockerfile"))
	if err != nil {
		t.Fatalf("missing generated Dockerfile: %v", err)
	}
	df := string(dfBytes)
	for _, want := range []string{"FROM scratch", "USER 65534:65534", "HEALTHCHECK", "COPY --from=builder /src/dist /dist"} {
		if !strings.Contains(df, want) {
			t.Fatalf("generated Dockerfile missing %q:\n%s", want, df)
		}
	}

	flyBytes, err := os.ReadFile(filepath.Join(projDir, "fly.toml"))
	if err != nil {
		t.Fatalf("missing generated fly.toml: %v", err)
	}
	flyToml := string(flyBytes)
	for _, want := range []string{
		`app = "my-cool-app"`,
		"[http_service]",
		"internal_port = 8080",
		"force_https = true",
		"[[http_service.checks]]",
		`path = "/healthz"`,
	} {
		if !strings.Contains(flyToml, want) {
			t.Fatalf("generated fly.toml missing %q:\n%s", want, flyToml)
		}
	}

	// Re-running with custom fly.toml and Dockerfile must never overwrite either file.
	customFly := "app = \"custom-existing\"\n"
	customDF := "FROM alpine:3.20\n"
	if err := os.WriteFile(filepath.Join(projDir, "fly.toml"), []byte(customFly), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "Dockerfile"), []byte(customDF), 0o644); err != nil {
		t.Fatal(err)
	}

	res2, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: projDir,
		Target:     "fly",
		AppName:    "other-name",
		DryRun:     true,
		Config:     cfg,
	})
	if err != nil {
		t.Fatalf("second Deploy(fly, dry-run) err = %v", err)
	}
	if len(res2.GeneratedFiles) != 0 {
		t.Fatalf("expected no overwritten/generated files, got %v", res2.GeneratedFiles)
	}
	gotFly, _ := os.ReadFile(filepath.Join(projDir, "fly.toml"))
	if string(gotFly) != customFly {
		t.Fatalf("existing fly.toml was overwritten: %q", string(gotFly))
	}
	gotDF, _ := os.ReadFile(filepath.Join(projDir, "Dockerfile"))
	if string(gotDF) != customDF {
		t.Fatalf("existing Dockerfile was overwritten: %q", string(gotDF))
	}
}

func TestDeployCloudflareDryRun(t *testing.T) {
	projDir := t.TempDir()
	distDir := filepath.Join(projDir, "dist")
	outDir := filepath.Join(projDir, "cf-export")
	seedDeployDist(t, distDir)

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"

	res, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: projDir,
		DistDir:    distDir,
		OutDir:     outDir,
		Target:     "cloudflare",
		AppName:    "fw-cf-demo",
		DryRun:     true,
		Config:     cfg,
	})
	if err != nil {
		t.Fatalf("Deploy(cloudflare, dry-run) err = %v", err)
	}
	if res.Target != "cloudflare" || res.OutDir != outDir || !res.DryRun {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantCmd := [][]string{{"wrangler", "pages", "deploy", outDir, "--project-name", "fw-cf-demo"}}
	if !reflect.DeepEqual(res.Commands, wantCmd) {
		t.Fatalf("commands = %v, want %v", res.Commands, wantCmd)
	}

	headers, err := os.ReadFile(filepath.Join(outDir, "_headers"))
	if err != nil {
		t.Fatalf("missing _headers: %v", err)
	}
	if strings.Contains(string(headers), "Content-Encoding") {
		t.Fatalf("_headers must not set Content-Encoding on raw .wasm")
	}
	for _, rel := range []string{
		"index.html",
		filepath.Join("_fw", "assets", "app.abc123.wasm"),
		filepath.Join("_fw", "assets", "wasm_exec.def456.js"),
		filepath.Join("_fw", "assets", "loader.789012.js"),
	} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); err != nil {
			t.Fatalf("missing exported file %s: %v", rel, err)
		}
	}
}

func TestDeployGitHubPagesDryRun(t *testing.T) {
	projDir := t.TempDir()
	distDir := filepath.Join(projDir, "dist")
	outDir := filepath.Join(projDir, "gh-export")
	seedDeployDist(t, distDir)

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"

	res, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: projDir,
		DistDir:    distDir,
		OutDir:     outDir,
		Target:     "github-pages",
		Branch:     "docs-pages",
		DryRun:     true,
		Config:     cfg,
	})
	if err != nil {
		t.Fatalf("Deploy(github-pages, dry-run) err = %v", err)
	}
	if res.Target != "github-pages" || res.Branch != "docs-pages" || res.OutDir != outDir || !res.DryRun {
		t.Fatalf("unexpected result: %+v", res)
	}
	for _, rel := range []string{
		".nojekyll",
		"404.html",
		"index.html",
		filepath.Join("_fw", "assets", "app.abc123.wasm"),
	} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); err != nil {
			t.Fatalf("missing exported github-pages file %s: %v", rel, err)
		}
	}
	if len(res.Commands) < 4 {
		t.Fatalf("expected multi-step git gh-pages commands, got %v", res.Commands)
	}
	foundBranch := false
	for _, cmd := range res.Commands {
		for _, arg := range cmd {
			if arg == "docs-pages" {
				foundBranch = true
			}
		}
	}
	if !foundBranch {
		t.Fatalf("expected branch docs-pages in commands: %v", res.Commands)
	}

	// Default branch falls back to gh-pages.
	resDefault, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: projDir,
		DistDir:    distDir,
		OutDir:     filepath.Join(projDir, "gh-default"),
		Target:     "github-pages",
		DryRun:     true,
		Config:     cfg,
	})
	if err != nil {
		t.Fatalf("Deploy(github-pages default branch) err = %v", err)
	}
	if resDefault.Branch != "gh-pages" {
		t.Fatalf("expected default branch gh-pages, got %q", resDefault.Branch)
	}
}

func TestDeployRejectsUnknownTargetAndBadBranch(t *testing.T) {
	if _, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: t.TempDir(),
		Target:     "heroku",
		DryRun:     true,
		Config:     config.Default(),
	}); err == nil {
		t.Fatalf("expected error for unsupported target heroku")
	}

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	if _, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: t.TempDir(),
		Target:     "github-pages",
		Branch:     "--upload-pack=evil",
		DryRun:     true,
		Config:     cfg,
	}); err == nil {
		t.Fatalf("expected error for flag-like git branch")
	}
}

func TestDeployK8sDryRunAndNoOverwrite(t *testing.T) {
	projDir := t.TempDir()
	res, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: projDir,
		Target:     "k8s",
		AppName:    "Acme Web",
		DryRun:     true,
		Config:     config.Default(),
	})
	if err != nil {
		t.Fatalf("Deploy(k8s, dry-run) err = %v", err)
	}
	if res.Target != "k8s" || !res.DryRun || res.AppName != "acme-web" {
		t.Fatalf("unexpected k8s deploy result: %+v", res)
	}
	if len(res.GeneratedFiles) != 3 {
		t.Fatalf("expected 3 generated k8s files, got %v", res.GeneratedFiles)
	}
	if len(res.Commands) != 1 || !strings.Contains(strings.Join(res.Commands[0], " "), "kubectl apply") {
		t.Fatalf("expected kubectl apply command plan, got %v", res.Commands)
	}

	depBytes, err := os.ReadFile(filepath.Join(projDir, "deploy", "k8s", "deployment.yaml"))
	if err != nil {
		t.Fatalf("missing deployment.yaml: %v", err)
	}
	dep := string(depBytes)
	for _, want := range []string{
		"runAsUser: 65534",
		"readOnlyRootFilesystem: true",
		"allowPrivilegeEscalation: false",
		"livenessProbe:",
		"path: /healthz",
		"readinessProbe:",
		"path: /readyz",
		`prometheus.io/scrape: "true"`,
		`prometheus.io/path: "/_fw/metrics"`,
		"requests:",
		"limits:",
	} {
		if !strings.Contains(dep, want) {
			t.Fatalf("deployment.yaml missing %q:\n%s", want, dep)
		}
	}

	for _, rel := range []string{"service.yaml", "hpa.yaml"} {
		p := filepath.Join(projDir, "deploy", "k8s", rel)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing %s: %v", rel, err)
		}
	}

	// Re-run must not overwrite existing manifests.
	res2, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: projDir,
		Target:     "k8s",
		AppName:    "acme-web",
		DryRun:     true,
		Config:     config.Default(),
	})
	if err != nil {
		t.Fatalf("second Deploy(k8s) err = %v", err)
	}
	if len(res2.GeneratedFiles) != 0 {
		t.Fatalf("expected 0 overwritten files on second run, got %v", res2.GeneratedFiles)
	}
}

func TestDeploySystemdDryRunAndNoOverwrite(t *testing.T) {
	projDir := t.TempDir()
	res, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: projDir,
		Target:     "systemd",
		AppName:    "Acme_Svc",
		DryRun:     true,
		Config:     config.Default(),
	})
	if err != nil {
		t.Fatalf("Deploy(systemd, dry-run) err = %v", err)
	}
	if res.Target != "systemd" || !res.DryRun || res.AppName != "acme-svc" {
		t.Fatalf("unexpected systemd deploy result: %+v", res)
	}
	unitPath := filepath.Join(projDir, "deploy", "systemd", "acme-svc.service")
	unitBytes, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("missing systemd unit file: %v", err)
	}
	unit := string(unitBytes)
	for _, want := range []string{
		"DynamicUser=yes",
		"NoNewPrivileges=yes",
		"ProtectSystem=strict",
		"PrivateTmp=yes",
		"Restart=on-failure",
		"ExecStart=/usr/local/bin/acme-svc",
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("systemd unit missing %q:\n%s", want, unit)
		}
	}

	res2, err := Deploy(context.Background(), DeployOptions{
		ProjectDir: projDir,
		Target:     "systemd",
		AppName:    "acme-svc",
		DryRun:     true,
		Config:     config.Default(),
	})
	if err != nil {
		t.Fatalf("second Deploy(systemd) err = %v", err)
	}
	if len(res2.GeneratedFiles) != 0 {
		t.Fatalf("expected 0 overwritten files on second run, got %v", res2.GeneratedFiles)
	}
}
