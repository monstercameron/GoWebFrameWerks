package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// ActionTiming represents a single build action timing from `-debug-actiongraph`.
type ActionTiming struct {
	Mode       string  `json:"mode"`
	Package    string  `json:"package"`
	DurationMs float64 `json:"durationMs"`
}

// BuildReport summarizes `fw buildreport` timings.
type BuildReport struct {
	Actions []ActionTiming `json:"actions"`
}

// ReproBuildResult summarizes `fw reprobuild` verification.
type ReproBuildResult struct {
	Reproducible bool   `json:"reproducible"`
	HashA        string `json:"hashA"`
	HashB        string `json:"hashB"`
}

type rawActionGraphNode struct {
	Mode      string  `json:"Mode"`
	Package   string  `json:"Package"`
	TimeReady float64 `json:"TimeReady"`
	TimeStart float64 `json:"TimeStart"`
	TimeDone  float64 `json:"TimeDone"`
}

// RunBuildReport executes `go build -debug-actiongraph` and summarizes package compile times.
func RunBuildReport(ctx context.Context, projectDir string, cfg config.Config) (BuildReport, error) {
	tmpDir, err := os.MkdirTemp("", "fw-actiongraph-*")
	if err != nil {
		return BuildReport{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	graphPath := filepath.Join(tmpDir, "graph.json")
	outBin := filepath.Join(tmpDir, "app.wasm")
	pkg := cfg.App.ClientPkg
	if pkg == "" {
		pkg = "./cmd/client"
	}
	if err := config.ValidatePackagePath(pkg); err != nil {
		return BuildReport{}, fmt.Errorf("invalid clientPkg: %w", err)
	}

	cmd := exec.CommandContext(ctx, "go", "build", "-a", "-debug-actiongraph="+graphPath, "-o", outBin, pkg)
	cmd.Dir = projectDir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		return BuildReport{}, fmt.Errorf("buildreport failed: %w: %s", err, strings.TrimSpace(string(out)))
	}

	raw, err := os.ReadFile(graphPath)
	if err != nil {
		return BuildReport{}, err
	}
	var nodes []rawActionGraphNode
	if err := json.Unmarshal(raw, &nodes); err != nil {
		return BuildReport{}, fmt.Errorf("parse actiongraph: %w", err)
	}
	var actions []ActionTiming
	for _, n := range nodes {
		if n.TimeDone > n.TimeStart {
			actions = append(actions, ActionTiming{
				Mode:       n.Mode,
				Package:    n.Package,
				DurationMs: (n.TimeDone - n.TimeStart) * 1000,
			})
		}
	}
	sort.Slice(actions, func(i, j int) bool { return actions[i].DurationMs > actions[j].DurationMs })
	if len(actions) > 30 {
		actions = actions[:30]
	}
	return BuildReport{Actions: actions}, nil
}

// RunReproBuild builds the client Wasm twice in clean temp directories and
// verifies both builds produce identical SHA-256 hashes.
func RunReproBuild(ctx context.Context, projectDir string, cfg config.Config) (ReproBuildResult, error) {
	if cfg.App.ClientPkg != "" {
		if err := config.ValidatePackagePath(cfg.App.ClientPkg); err != nil {
			return ReproBuildResult{}, fmt.Errorf("invalid clientPkg: %w", err)
		}
	}
	dirA, err := os.MkdirTemp("", "fw-repro-a-*")
	if err != nil {
		return ReproBuildResult{}, err
	}
	defer func() { _ = os.RemoveAll(dirA) }()

	dirB, err := os.MkdirTemp("", "fw-repro-b-*")
	if err != nil {
		return ReproBuildResult{}, err
	}
	defer func() { _ = os.RemoveAll(dirB) }()

	resA, err := builder.BuildWasm(ctx, builder.BuildOptions{
		ProjectDir: projectDir,
		Config:     cfg,
		Profile:    builder.ProfileRelease,
		OutDir:     dirA,
	})
	if err != nil {
		return ReproBuildResult{}, err
	}
	resB, err := builder.BuildWasm(ctx, builder.BuildOptions{
		ProjectDir: projectDir,
		Config:     cfg,
		Profile:    builder.ProfileRelease,
		OutDir:     dirB,
	})
	if err != nil {
		return ReproBuildResult{}, err
	}

	hashA, err := sha256File(filepath.Join(dirA, resA.WasmFile))
	if err != nil {
		return ReproBuildResult{}, err
	}
	hashB, err := sha256File(filepath.Join(dirB, resB.WasmFile))
	if err != nil {
		return ReproBuildResult{}, err
	}
	return ReproBuildResult{
		Reproducible: hashA == hashB,
		HashA:        hashA,
		HashB:        hashB,
	}, nil
}

func sha256File(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
