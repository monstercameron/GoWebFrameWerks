package builder

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// DeployOptions configures `fw deploy --target fly|cloudflare|github-pages|k8s|systemd`.
type DeployOptions struct {
	ProjectDir       string
	DistDir          string
	OutDir           string
	Target           string
	AppName          string
	Branch           string
	DryRun           bool
	AllowCSRFallback bool
	Config           config.Config
}

// DeployResult summarizes generated files and executed (or planned) deploy commands.
type DeployResult struct {
	Target         string     `json:"target"`
	AppName        string     `json:"appName,omitempty"`
	OutDir         string     `json:"outDir,omitempty"`
	Branch         string     `json:"branch,omitempty"`
	DryRun         bool       `json:"dryRun"`
	GeneratedFiles []string   `json:"generatedFiles,omitempty"`
	Commands       [][]string `json:"commands,omitempty"`
	Output         string     `json:"output,omitempty"`
}

// Deploy prepares target-specific deployment artifacts and invokes (or plans, when DryRun is true)
// the deployment command for fly, cloudflare, github-pages, k8s, or systemd.
func Deploy(ctx context.Context, opts DeployOptions) (DeployResult, error) {
	target := strings.ToLower(strings.TrimSpace(opts.Target))
	res := DeployResult{
		Target: target,
		DryRun: opts.DryRun,
	}

	projectDir := opts.ProjectDir
	if projectDir == "" {
		projectDir = "."
	}
	absProjectDir, err := filepath.Abs(projectDir)
	if err != nil {
		return res, fmt.Errorf("resolve project dir: %w", err)
	}
	opts.ProjectDir = absProjectDir

	appName := sanitizeAppName(opts.AppName)
	if appName == "" {
		appName = sanitizeAppName(filepath.Base(absProjectDir))
	}
	if appName == "" {
		appName = "fw-app"
	}
	res.AppName = appName

	switch target {
	case "fly":
		return deployFly(ctx, opts, res)
	case "cloudflare":
		return deployCloudflare(ctx, opts, res)
	case "github-pages":
		return deployGitHubPages(ctx, opts, res)
	case "k8s", "kubernetes":
		res.Target = "k8s"
		return deployK8s(ctx, opts, res)
	case "systemd":
		return deploySystemd(ctx, opts, res)
	default:
		return res, fmt.Errorf("unsupported deploy target %q (want fly, cloudflare, github-pages, k8s, or systemd)", opts.Target)
	}
}

func deployFly(ctx context.Context, opts DeployOptions, res DeployResult) (DeployResult, error) {
	serverPkg := opts.Config.App.ServerPkg
	if serverPkg == "" {
		serverPkg = "./cmd/server"
	}
	if err := config.ValidatePackagePath(serverPkg); err != nil {
		return res, fmt.Errorf("invalid serverPkg: %w", err)
	}

	if err := os.MkdirAll(opts.ProjectDir, 0o755); err != nil {
		return res, fmt.Errorf("create project dir: %w", err)
	}
	root, err := os.OpenRoot(opts.ProjectDir)
	if err != nil {
		return res, fmt.Errorf("open project root: %w", err)
	}
	defer root.Close()

	// Never overwrite existing Dockerfile or fly.toml.
	created, err := writeRootFileIfAbsent(root, "Dockerfile", []byte(DockerfileTemplate(serverPkg)))
	if err != nil {
		return res, fmt.Errorf("ensure Dockerfile: %w", err)
	}
	if created {
		res.GeneratedFiles = append(res.GeneratedFiles, "Dockerfile")
	}

	created, err = writeRootFileIfAbsent(root, "fly.toml", []byte(FlyTomlTemplate(res.AppName)))
	if err != nil {
		return res, fmt.Errorf("ensure fly.toml: %w", err)
	}
	if created {
		res.GeneratedFiles = append(res.GeneratedFiles, "fly.toml")
	}

	cmdArgs := []string{"flyctl", "deploy"}
	res.Commands = append(res.Commands, cmdArgs)

	if opts.DryRun {
		return res, nil
	}

	flyBin, err := exec.LookPath("flyctl")
	if err != nil {
		return res, errors.New(`flyctl not found in PATH; install it from https://fly.io/docs/flyctl/install/ and run "flyctl auth login"`)
	}
	out, err := runDeployCmd(ctx, opts.ProjectDir, flyBin, cmdArgs[1:]...)
	res.Output = out
	if err != nil {
		return res, fmt.Errorf("flyctl deploy failed: %w", err)
	}
	return res, nil
}

// resolvePublicDir anchors a relative app.publicDir at the project directory.
func resolvePublicDir(projectDir, publicDir string) string {
	if publicDir == "" || filepath.IsAbs(publicDir) || projectDir == "" {
		return publicDir
	}
	return filepath.Join(projectDir, publicDir)
}

func deployCloudflare(ctx context.Context, opts DeployOptions, res DeployResult) (DeployResult, error) {
	distDir := resolveDeployDistDir(opts)
	outDir := opts.OutDir
	if outDir == "" {
		outDir = filepath.Join(opts.ProjectDir, "out", "cloudflare")
	}
	res.OutDir = outDir

	expRes, err := Export(ExportOptions{
		DistDir:          distDir,
		PublicDir:        resolvePublicDir(opts.ProjectDir, opts.Config.App.PublicDir),
		OutDir:           outDir,
		Target:           "cloudflare",
		Config:           opts.Config,
		AllowCSRFallback: opts.AllowCSRFallback,
	})
	if err != nil {
		return res, err
	}
	res.GeneratedFiles = append(res.GeneratedFiles, expRes.Files...)

	cmdArgs := []string{"wrangler", "pages", "deploy", outDir, "--project-name", res.AppName}
	res.Commands = append(res.Commands, cmdArgs)

	if opts.DryRun {
		return res, nil
	}

	wranglerBin, err := exec.LookPath("wrangler")
	if err != nil {
		return res, errors.New(`wrangler not found in PATH; install it with "npm install -g wrangler" and run "wrangler login"`)
	}
	out, err := runDeployCmd(ctx, opts.ProjectDir, wranglerBin, cmdArgs[1:]...)
	res.Output = out
	if err != nil {
		return res, fmt.Errorf("wrangler pages deploy failed: %w", err)
	}
	return res, nil
}

func deployGitHubPages(ctx context.Context, opts DeployOptions, res DeployResult) (DeployResult, error) {
	branch := strings.TrimSpace(opts.Branch)
	if branch == "" {
		branch = "gh-pages"
	}
	if err := validateGitBranch(branch); err != nil {
		return res, err
	}
	res.Branch = branch

	distDir := resolveDeployDistDir(opts)
	outDir := opts.OutDir
	if outDir == "" {
		outDir = filepath.Join(opts.ProjectDir, "out", "github-pages")
	}
	res.OutDir = outDir

	expRes, err := Export(ExportOptions{
		DistDir:          distDir,
		PublicDir:        resolvePublicDir(opts.ProjectDir, opts.Config.App.PublicDir),
		OutDir:           outDir,
		Target:           "github-pages",
		Config:           opts.Config,
		AllowCSRFallback: opts.AllowCSRFallback,
	})
	if err != nil {
		return res, err
	}
	res.GeneratedFiles = append(res.GeneratedFiles, expRes.Files...)

	// Double-check .nojekyll and 404.html exist so GitHub Pages serves _fw/assets/ and SPA fallback.
	outRoot, err := os.OpenRoot(outDir)
	if err != nil {
		return res, fmt.Errorf("open github-pages outDir: %w", err)
	}
	defer outRoot.Close()
	if created, err := writeRootFileIfAbsent(outRoot, ".nojekyll", []byte{}); err != nil {
		return res, fmt.Errorf("ensure .nojekyll: %w", err)
	} else if created {
		res.GeneratedFiles = append(res.GeneratedFiles, ".nojekyll")
	}
	if created, err := writeRootFileIfAbsent(outRoot, "404.html", []byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>Redirecting</title></head><body><script>location.replace(\"/\");</script></body></html>\n")); err != nil {
		return res, fmt.Errorf("ensure 404.html: %w", err)
	} else if created {
		res.GeneratedFiles = append(res.GeneratedFiles, "404.html")
	}

	remote := "origin"
	if gitBin, lookErr := exec.LookPath("git"); lookErr == nil {
		if urlOut, urlErr := exec.CommandContext(ctx, gitBin, "-C", opts.ProjectDir, "remote", "get-url", "origin").Output(); urlErr == nil {
			if trimmed := strings.TrimSpace(string(urlOut)); trimmed != "" {
				remote = trimmed
			}
		}
	}

	commands := [][]string{
		{"git", "-C", outDir, "init"},
		{"git", "-C", outDir, "checkout", "-B", branch},
		{"git", "-C", outDir, "add", "-A"},
		{"git", "-C", outDir, "commit", "-m", "Deploy to GitHub Pages"},
		{"git", "-C", outDir, "push", "--force", remote, branch},
	}
	res.Commands = append(res.Commands, commands...)

	if opts.DryRun {
		return res, nil
	}

	gitBin, err := exec.LookPath("git")
	if err != nil {
		return res, errors.New(`git not found in PATH; install git (https://git-scm.com/downloads) to deploy to GitHub Pages`)
	}
	if remote == "origin" {
		return res, errors.New(`no git remote "origin" found in project directory; configure "git remote add origin <repo-url>" before deploying to GitHub Pages`)
	}

	var combined strings.Builder
	for _, argv := range commands {
		out, err := runDeployCmd(ctx, opts.ProjectDir, gitBin, argv[1:]...)
		if out != "" {
			combined.WriteString(out)
			combined.WriteByte('\n')
		}
		if err != nil {
			res.Output = strings.TrimSpace(combined.String())
			return res, fmt.Errorf("%s failed: %w", strings.Join(argv, " "), err)
		}
	}
	res.Output = strings.TrimSpace(combined.String())
	return res, nil
}

func deployK8s(ctx context.Context, opts DeployOptions, res DeployResult) (DeployResult, error) {
	baseDir := opts.ProjectDir
	relPrefix := "deploy/k8s"
	if opts.OutDir != "" {
		baseDir = opts.OutDir
		relPrefix = "."
	}
	if err := os.MkdirAll(filepath.Join(baseDir, filepath.FromSlash(relPrefix)), 0o755); err != nil {
		return res, fmt.Errorf("create k8s deploy dir: %w", err)
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return res, fmt.Errorf("open k8s deploy root: %w", err)
	}
	defer root.Close()

	joinRel := func(name string) string {
		if relPrefix == "." {
			return name
		}
		return relPrefix + "/" + name
	}

	files := []struct {
		rel  string
		body string
	}{
		{joinRel("deployment.yaml"), K8sDeploymentTemplate(res.AppName)},
		{joinRel("service.yaml"), K8sServiceTemplate(res.AppName)},
		{joinRel("hpa.yaml"), K8sHPATemplate(res.AppName)},
	}
	for _, f := range files {
		created, err := writeRootFileIfAbsent(root, f.rel, []byte(f.body))
		if err != nil {
			return res, fmt.Errorf("write %s: %w", f.rel, err)
		}
		if created {
			res.GeneratedFiles = append(res.GeneratedFiles, f.rel)
		}
	}

	applyTarget := joinRel("")
	if relPrefix == "." {
		applyTarget = baseDir
	} else {
		applyTarget = relPrefix + "/"
	}
	cmdArgs := []string{"kubectl", "apply", "-f", applyTarget}
	res.Commands = append(res.Commands, cmdArgs)
	res.OutDir = filepath.Join(baseDir, filepath.FromSlash(relPrefix))

	if opts.DryRun {
		return res, nil
	}

	kubectlBin, err := exec.LookPath("kubectl")
	if err != nil {
		return res, errors.New(`kubectl not found in PATH; install kubectl (https://kubernetes.io/docs/tasks/tools/) to apply deploy/k8s/ manifests`)
	}
	out, err := runDeployCmd(ctx, opts.ProjectDir, kubectlBin, cmdArgs[1:]...)
	res.Output = out
	if err != nil {
		return res, fmt.Errorf("kubectl apply failed: %w", err)
	}
	return res, nil
}

func deploySystemd(ctx context.Context, opts DeployOptions, res DeployResult) (DeployResult, error) {
	baseDir := opts.ProjectDir
	relPrefix := "deploy/systemd"
	if opts.OutDir != "" {
		baseDir = opts.OutDir
		relPrefix = "."
	}
	if err := os.MkdirAll(filepath.Join(baseDir, filepath.FromSlash(relPrefix)), 0o755); err != nil {
		return res, fmt.Errorf("create systemd deploy dir: %w", err)
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return res, fmt.Errorf("open systemd deploy root: %w", err)
	}
	defer root.Close()

	unitName := res.AppName + ".service"
	relPath := unitName
	if relPrefix != "." {
		relPath = relPrefix + "/" + unitName
	}

	created, err := writeRootFileIfAbsent(root, relPath, []byte(SystemdServiceTemplate(res.AppName)))
	if err != nil {
		return res, fmt.Errorf("write %s: %w", relPath, err)
	}
	if created {
		res.GeneratedFiles = append(res.GeneratedFiles, relPath)
	}

	res.OutDir = filepath.Join(baseDir, filepath.FromSlash(relPrefix))
	unitDst := "/etc/systemd/system/" + unitName
	commands := [][]string{
		{"install", "-m", "0644", filepath.Join(res.OutDir, unitName), unitDst},
		{"systemctl", "daemon-reload"},
		{"systemctl", "enable", "--now", unitName},
	}
	res.Commands = append(res.Commands, commands...)

	if opts.DryRun {
		return res, nil
	}

	systemctlBin, err := exec.LookPath("systemctl")
	if err != nil {
		return res, errors.New(`systemctl not found in PATH; install the generated unit file on a systemd Linux host`)
	}
	var combined strings.Builder
	for _, argv := range commands {
		bin := argv[0]
		if bin == "systemctl" {
			bin = systemctlBin
		}
		out, err := runDeployCmd(ctx, opts.ProjectDir, bin, argv[1:]...)
		if out != "" {
			combined.WriteString(out)
			combined.WriteByte('\n')
		}
		if err != nil {
			res.Output = strings.TrimSpace(combined.String())
			return res, fmt.Errorf("%s failed: %w", strings.Join(argv, " "), err)
		}
	}
	res.Output = strings.TrimSpace(combined.String())
	return res, nil
}

// K8sDeploymentTemplate returns a hardened Kubernetes Deployment manifest for GoWebFrameWerks apps.
func K8sDeploymentTemplate(appName string) string {
	appName = sanitizeAppName(appName)
	if appName == "" {
		appName = "fw-app"
	}
	return fmt.Sprintf(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: %s
  labels:
    app: %s
spec:
  replicas: 2
  selector:
    matchLabels:
      app: %s
  template:
    metadata:
      labels:
        app: %s
      annotations:
        prometheus.io/scrape: "true"
        prometheus.io/path: "/_fw/metrics"
        prometheus.io/port: "8080"
    spec:
      securityContext:
        runAsNonRoot: true
        runAsUser: 65534
        runAsGroup: 65534
        fsGroup: 65534
      containers:
        - name: server
          image: %s:latest
          imagePullPolicy: IfNotPresent
          ports:
            - name: http
              containerPort: 8080
              protocol: TCP
          securityContext:
            runAsNonRoot: true
            runAsUser: 65534
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities:
              drop:
                - ALL
          livenessProbe:
            httpGet:
              path: /healthz
              port: http
            initialDelaySeconds: 5
            periodSeconds: 15
            timeoutSeconds: 3
            failureThreshold: 3
          readinessProbe:
            httpGet:
              path: /readyz
              port: http
            initialDelaySeconds: 3
            periodSeconds: 10
            timeoutSeconds: 3
            failureThreshold: 3
          resources:
            requests:
              cpu: 100m
              memory: 64Mi
            limits:
              cpu: 500m
              memory: 256Mi
          volumeMounts:
            - name: tmp
              mountPath: /tmp
      volumes:
        - name: tmp
          emptyDir: {}
`, appName, appName, appName, appName, appName)
}

// K8sServiceTemplate returns a ClusterIP Service manifest for GoWebFrameWerks apps.
func K8sServiceTemplate(appName string) string {
	appName = sanitizeAppName(appName)
	if appName == "" {
		appName = "fw-app"
	}
	return fmt.Sprintf(`apiVersion: v1
kind: Service
metadata:
  name: %s
  labels:
    app: %s
spec:
  type: ClusterIP
  selector:
    app: %s
  ports:
    - name: http
      port: 80
      targetPort: http
      protocol: TCP
`, appName, appName, appName)
}

// K8sHPATemplate returns a HorizontalPodAutoscaler manifest for GoWebFrameWerks apps.
func K8sHPATemplate(appName string) string {
	appName = sanitizeAppName(appName)
	if appName == "" {
		appName = "fw-app"
	}
	return fmt.Sprintf(`apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: %s
  labels:
    app: %s
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: %s
  minReplicas: 2
  maxReplicas: 10
  metrics:
    - type: Resource
      resource:
        name: cpu
        target:
          type: Utilization
          averageUtilization: 70
`, appName, appName, appName)
}

// SystemdServiceTemplate returns a hardened systemd unit file for GoWebFrameWerks apps.
func SystemdServiceTemplate(appName string) string {
	appName = sanitizeAppName(appName)
	if appName == "" {
		appName = "fw-app"
	}
	return fmt.Sprintf(`[Unit]
Description=%s (GoWebFrameWerks)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/%s
Restart=on-failure
RestartSec=3s
DynamicUser=yes
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes
CapabilityBoundingSet=
AmbientCapabilities=

[Install]
WantedBy=multi-user.target
`, appName, appName)
}

// FlyTomlTemplate returns a hardened default fly.toml configuration for GoWebFrameWerks apps.
func FlyTomlTemplate(appName string) string {
	appName = sanitizeAppName(appName)
	if appName == "" {
		appName = "fw-app"
	}
	return fmt.Sprintf(`app = %q

[build]
  dockerfile = "Dockerfile"

[http_service]
  internal_port = 8080
  force_https = true
  auto_stop_machines = "stop"
  auto_start_machines = true
  min_machines_running = 0

  [[http_service.checks]]
    grace_period = "5s"
    interval = "30s"
    method = "GET"
    timeout = "3s"
    path = "/healthz"
`, appName)
}

func resolveDeployDistDir(opts DeployOptions) string {
	if opts.DistDir != "" {
		return opts.DistDir
	}
	if opts.Config.App.OutDir != "" {
		if filepath.IsAbs(opts.Config.App.OutDir) {
			return opts.Config.App.OutDir
		}
		return filepath.Join(opts.ProjectDir, opts.Config.App.OutDir)
	}
	return filepath.Join(opts.ProjectDir, "dist")
}

func writeRootFileIfAbsent(root *os.Root, relPath string, data []byte) (bool, error) {
	f, err := root.OpenFile(relPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	return true, nil
}

func sanitizeAppName(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range raw {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func validateGitBranch(branch string) error {
	if branch == "" {
		return errors.New("git branch cannot be empty")
	}
	if strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid git branch %q: cannot start with '-'", branch)
	}
	if strings.Contains(branch, "..") || strings.ContainsAny(branch, " \t\r\n~^:?*[\\;&|`$()<>'\"") {
		return fmt.Errorf("invalid git branch %q: contains forbidden characters", branch)
	}
	return nil
}

func runDeployCmd(ctx context.Context, dir, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return strings.TrimSpace(buf.String()), err
}
