// Package tools implements the fw CLI subcommands: new, doctor, size,
// buildreport, reprobuild, import, doclint, vet, test, and check.
package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// ScaffoldResult lists files created by `fw new <name>`.
type ScaffoldResult struct {
	ProjectDir string   `json:"projectDir"`
	ModuleName string   `json:"moduleName"`
	Files      []string `json:"files"`
}

// Scaffold is an alias for ScaffoldProject.
func Scaffold(baseDir, name string) (ScaffoldResult, error) {
	return ScaffoldProject(baseDir, name)
}

// ScaffoldProject creates a canonical GoWebFrameWerks starter project.
func ScaffoldProject(baseDir, name string) (ScaffoldResult, error) {
	if name == "" || strings.ContainsAny(name, `/\:*?"<>|`) || strings.Contains(name, "..") {
		return ScaffoldResult{}, fmt.Errorf("invalid project name %q", name)
	}
	projectDir := filepath.Join(baseDir, name)
	if _, err := os.Stat(projectDir); err == nil {
		return ScaffoldResult{}, fmt.Errorf("target directory %q already exists", projectDir)
	}

	modName := strings.ToLower(strings.ReplaceAll(name, " ", "-"))
	cfg := config.Default()

	files := map[string]string{
		"go.mod": fmt.Sprintf("module %s\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.1.0\n", modName),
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

	"%s/shared"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func HomePage(_ context.Context, _ *router.Context) h.Node {
	count := rx.NewSignal(0)
	return h.Main(
		h.H1(h.Text("GoWebFrameWerks")),
		h.P(h.BindText(func(t *rx.Track) string {
			return "Count: " + strconv.Itoa(count.Get(t))
		})),
		h.Button(
			h.Type("button"),
			h.OnClick(func(h.Event) { count.Update(func(v int) int { return v + 1 }) }),
			h.Text("Increment"),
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

	assets "%s"
	"%s/shared"
	"%s/ui"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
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
		ReadHeaderTimeout: 5 * time.Second,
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

	res := ScaffoldResult{
		ProjectDir: projectDir,
		ModuleName: modName,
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
