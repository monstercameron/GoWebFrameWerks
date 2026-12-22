// Package tools implements the fw CLI subcommands: new, doctor, size,
// buildreport, reprobuild, import, doclint, vet, test, and check.
package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

const (
	// FrameworkModuleVersion is the pinned GoWebFrameWerks module version
	// written into scaffolded project go.mod files.
	FrameworkModuleVersion = "v1.20.0"
	// TemplateDefault scaffolds the minimal SSR + Wasm counter starter project.
	TemplateDefault = "default"
	// TemplateLocalFirst scaffolds a zero-dependency local-first CRUD app using
	// rx.KeyedList, idb.OpenWithFallback, storage.LocalSignal, a11y.NewDialog,
	// css/tw, and testkit tests.
	TemplateLocalFirst = "local-first"
	// TemplateCRUD scaffolds a full-stack + local-first typed CRUD app driven by
	// a single Go struct in shared/model.go.
	TemplateCRUD = "crud"
	// TemplateFeed scaffolds a shared-contract feed using Werks, Widgets, and Wire.
	TemplateFeed = "feed"
)

// ScaffoldOptions configures project scaffolding via ScaffoldProjectWithOptions.
type ScaffoldOptions struct {
	Template string `json:"template,omitempty"`
	Table    string `json:"table,omitempty"`
	// Experimental scaffolds a Go 1.27 project: the go directive is raised and
	// build.experimental is set so fw adds the fwexp build tag.
	Experimental bool `json:"experimental,omitempty"`
}

// PinnedFrameworkVersion returns the framework version that `fw new` pins. A
// fw binary installed with `go install .../cmd/fw@vX` reports its own tag in
// build info, so the pin cannot drift from the binary; local builds without a
// tagged module version fall back to FrameworkModuleVersion.
func PinnedFrameworkVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		const cliModule = "github.com/monstercameron/GoWebFrameWerks/cmd/fw"
		if info.Main.Path == cliModule && isReleaseVersion(info.Main.Version) {
			return info.Main.Version
		}
		for _, dep := range info.Deps {
			if dep.Path == "github.com/monstercameron/GoWebFrameWerks" && isReleaseVersion(dep.Version) {
				return dep.Version
			}
		}
	}
	return FrameworkModuleVersion
}

// isReleaseVersion reports whether a build-info module version names a
// released tag. The "(devel)" placeholder of a source-tree build, a "+dirty"
// stamp, and a pseudo-version (a commit no release names) are not releases;
// a project pinned to one would require a version that does not exist on the
// module proxy, so the caller falls back to FrameworkModuleVersion.
func isReleaseVersion(v string) bool {
	return v != "" && v != "(devel)" && !strings.Contains(v, "+dirty") && !isPseudoVersion(v)
}

// isPseudoVersion reports whether v has the vX.Y.Z-[pre.]yyyymmddhhmmss-abcdef
// shape Go uses for untagged commits.
func isPseudoVersion(v string) bool {
	base, _, _ := strings.Cut(v, "+")
	parts := strings.Split(base, "-")
	if len(parts) < 3 {
		return false
	}
	rev := parts[len(parts)-1]
	stamp := parts[len(parts)-2]
	if len(rev) != 12 || len(stamp) < 14 {
		return false
	}
	for _, c := range stamp[len(stamp)-14:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	for _, c := range rev {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// ScaffoldResult lists files created by `fw new <name>`.
type ScaffoldResult struct {
	ProjectDir string   `json:"projectDir"`
	ModuleName string   `json:"moduleName"`
	Template   string   `json:"template,omitempty"`
	Table      string   `json:"table,omitempty"`
	Files      []string `json:"files"`
}

// Scaffold is an alias for ScaffoldProject.
func Scaffold(baseDir, name string) (ScaffoldResult, error) {
	return ScaffoldProject(baseDir, name)
}

// ScaffoldProject creates a canonical GoWebFrameWerks starter project using the
// default template.
func ScaffoldProject(baseDir, name string) (ScaffoldResult, error) {
	return ScaffoldProjectWithOptions(baseDir, name, ScaffoldOptions{})
}

// scaffoldWasmRawBudget and scaffoldWasmBrotliBudget are the 01-counter hard
// ceilings enforced by scripts/ci (4.20 MiB raw, 1.16 MiB gzip; the gzip
// ceiling is reused for brotli). New projects inherit them so they are
// size-gated from the first build instead of the looser config default.
const (
	scaffoldWasmRawBudget    int64 = 420 * (1 << 20) / 100
	scaffoldWasmBrotliBudget int64 = 116 * (1 << 20) / 100
)

// ScaffoldProjectWithOptions creates a GoWebFrameWerks starter project using
// the template configured in opts (default, local-first, or crud).
func ScaffoldProjectWithOptions(baseDir, name string, opts ScaffoldOptions) (ScaffoldResult, error) {
	if name == "" || strings.ContainsAny(name, `/\:*?"<>|`) || strings.Contains(name, "..") {
		return ScaffoldResult{}, fmt.Errorf("invalid project name %q", name)
	}
	projectDir := filepath.Join(baseDir, name)
	if _, err := os.Stat(projectDir); err == nil {
		return ScaffoldResult{}, fmt.Errorf("target directory %q already exists", projectDir)
	}

	modName := strings.ToLower(strings.ReplaceAll(name, " ", "-"))
	cfg := config.Default()
	cfg.Build.Experimental = opts.Experimental
	cfg.Budgets.MaxWasmRawBytes = scaffoldWasmRawBudget
	cfg.Budgets.MaxWasmBrotliBytes = scaffoldWasmBrotliBudget

	var (
		templateName string
		tableName    string
		files        map[string]string
	)
	switch strings.ToLower(strings.TrimSpace(opts.Template)) {
	case "", TemplateDefault:
		templateName = TemplateDefault
		files = defaultTemplateFiles(modName)
	case TemplateLocalFirst, "local-first-crud":
		templateName = TemplateLocalFirst
		files = localFirstTemplateFiles(modName)
	case TemplateCRUD:
		rawTable := strings.TrimSpace(opts.Table)
		if rawTable == "" {
			rawTable = "items"
		}
		spec, err := ParseCRUDTableSpec(rawTable)
		if err != nil {
			return ScaffoldResult{}, err
		}
		templateName = TemplateCRUD
		tableName = spec.Table
		cfg.Targets.Routes = "shared/ui.go"
		cfg.Targets.RPC = "shared/model.go"
		files = crudTemplateFiles(modName, spec)
	case TemplateFeed:
		templateName = TemplateFeed
		files = feedTemplateFiles(modName)
	default:
		return ScaffoldResult{}, fmt.Errorf("unknown scaffold template %q (supported: %s, %s, %s, %s)", opts.Template, TemplateDefault, TemplateLocalFirst, TemplateCRUD, TemplateFeed)
	}
	if opts.Experimental {
		// fwexp APIs need the Go 1.27 toolchain; fw.json build.experimental adds the
		// fwexp tag to every fw build, test and release command for this project.
		files["go.mod"] = strings.Replace(files["go.mod"], "\ngo 1.25.0\n", "\ngo 1.27.0\n", 1)
	}

	res := ScaffoldResult{
		ProjectDir: projectDir,
		ModuleName: modName,
		Template:   templateName,
		Table:      tableName,
	}
	if err := config.Save(filepath.Join(projectDir, "fw.json"), cfg); err != nil {
		return res, err
	}
	res.Files = append(res.Files, "fw.json")

	for rel, content := range files {
		full := filepath.Join(projectDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return res, err
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return res, err
		}
		res.Files = append(res.Files, rel)
	}
	return res, nil
}

func defaultTemplateFiles(modName string) map[string]string {
	return map[string]string{
		"go.mod": fmt.Sprintf("module %s\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks %s\n", modName, PinnedFrameworkVersion()),
		"assets.go": `package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distEmbed embed.FS

// Dist returns the embedded client asset filesystem rooted at dist.
func Dist() fs.FS {
	sub, err := fs.Sub(distEmbed, "dist")
	if err != nil {
		return distEmbed
	}
	return sub
}
`,
		"shared/rpc.go": `package shared

import "github.com/monstercameron/GoWebFrameWerks/rpc"

type Greeting struct {
	Message string ` + "`json:\"message\"`" + `
}

var Registry = rpc.NewRegistry()

var Hello = rpc.Query[struct{}, Greeting](Registry, "hello")
`,
		"ui/app.go": fmt.Sprintf(`package ui

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"%s/shared"
)

func HomePage(_ context.Context, _ *router.Context) h.Node {
	count := rx.New(0).DevKey("count")
	return h.Main(
		h.H1(h.T("GoWebFrameWerks")),
		h.P(h.Text(func(t *rx.Track) string {
			return "Count: " + strconv.Itoa(count.Get(t))
		})),
		h.Button(
			h.Type("button"),
			h.Click(func() { count.Update(func(v int) int { return v + 1 }) }),
			h.T("Increment"),
		),
	)
}

func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(HomePage)
	return app.New(mux, app.WithRPC(shared.Registry))
}
`, modName),
		"cmd/client/main.go": fmt.Sprintf(`//go:build js && wasm

package main

import (
	"%s/ui"
)

func main() {
	a := ui.NewApp()
	_ = a.Mount("#app")
}
`, modName),
		"cmd/server/main.go": fmt.Sprintf(`//go:build !js || !wasm

package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"

	assets "%s"
	"%s/shared"
	"%s/ui"
)

func main() {
	a := ui.NewApp()
	rpc.Handle(a, shared.Hello, func(ctx context.Context, _ struct{}) (shared.Greeting, error) {
		return shared.Greeting{Message: "Hello from GoWebFrameWerks"}, nil
	})

	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           a.Handler(app.WithAssets(assets.Dist()), app.WithHealthChecks("/healthz", "/readyz")),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
`, modName, modName, modName),
		"dist/.gitkeep": "",
	}
}
