package builder

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestBuildPPRShell(t *testing.T) {
	t.Run("extracts_ppr_and_suspense_holes_in_order", func(t *testing.T) {
		input := `<!doctype html><html><body><header>Static</header>` +
			`<!--fw:ppr:hole name="stats"--><div>loading stats...</div><!--/fw:ppr:hole-->` +
			`<main>Static Body</main>` +
			`<!--fw:suspense:start id="feed"--><ul><li>skeleton</li></ul><!--fw:suspense:end-->` +
			`<!-- fw:ppr:hole name="footer-user" --><span>anon</span><!-- /fw:ppr:hole -->` +
			`</body></html>`

		shell, holes := BuildPPRShell(input)
		wantShell := `<!doctype html><html><body><header>Static</header>` +
			`<!--fw:ppr:slot name="stats"-->` +
			`<main>Static Body</main>` +
			`<!--fw:ppr:slot name="feed"-->` +
			`<!--fw:ppr:slot name="footer-user"-->` +
			`</body></html>`

		if shell != wantShell {
			t.Fatalf("shell mismatch:\ngot:  %s\nwant: %s", shell, wantShell)
		}

		wantHoles := []PPRHole{
			{Name: "stats", Kind: "ppr", Fallback: "<div>loading stats...</div>"},
			{Name: "feed", Kind: "suspense", Fallback: "<ul><li>skeleton</li></ul>"},
			{Name: "footer-user", Kind: "ppr", Fallback: "<span>anon</span>"},
		}
		if !reflect.DeepEqual(holes, wantHoles) {
			t.Fatalf("holes mismatch:\ngot:  %+v\nwant: %+v", holes, wantHoles)
		}
	})

	t.Run("zero_hole_passthrough_and_empty", func(t *testing.T) {
		plain := "<!doctype html><html><body><h1>Static Only</h1></body></html>"
		shell, holes := BuildPPRShell(plain)
		if shell != plain || len(holes) != 0 {
			t.Fatalf("expected verbatim passthrough with 0 holes, got shell=%q holes=%+v", shell, holes)
		}
		emptyShell, emptyHoles := BuildPPRShell("")
		if emptyShell != "" || len(emptyHoles) != 0 {
			t.Fatalf("expected empty result, got shell=%q holes=%+v", emptyShell, emptyHoles)
		}
	})

	t.Run("unclosed_hole_preserved_verbatim", func(t *testing.T) {
		unclosed := `<div><!--fw:ppr:hole name="broken"-->partial</div>`
		shell, holes := BuildPPRShell(unclosed)
		if shell != unclosed || len(holes) != 0 {
			t.Fatalf("expected unclosed marker preserved verbatim, got shell=%q holes=%+v", shell, holes)
		}
	})
}

func TestWritePPRExport(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "export")
	routes := map[string]string{
		"/":              `<main>Home <!--fw:ppr:hole name="hero"-->loading<!--/fw:ppr:hole--></main>`,
		"/dashboard":     `<main><!--fw:suspense:start id="kpis"-->...<!--fw:suspense:end--> <!--fw:ppr:hole name="alerts"-->none<!--/fw:ppr:hole--></main>`,
		"/users/profile": `<main>Profile static</main>`,
	}

	manifest, err := WritePPRExport(outDir, routes)
	if err != nil {
		t.Fatalf("WritePPRExport() err = %v", err)
	}
	if manifest.Version != 1 || len(manifest.Routes) != 3 {
		t.Fatalf("unexpected manifest header: %+v", manifest)
	}

	// Verify manifest file on disk matches returned struct and serializes empty holes as [].
	rawManifest, err := os.ReadFile(filepath.Join(outDir, "ppr-manifest.json"))
	if err != nil {
		t.Fatalf("read ppr-manifest.json: %v", err)
	}
	if !strings.Contains(string(rawManifest), `"holes": []`) {
		t.Fatalf("expected empty holes slice serialized as []:\n%s", string(rawManifest))
	}
	var diskManifest PPRManifest
	if err := json.Unmarshal(rawManifest, &diskManifest); err != nil {
		t.Fatalf("unmarshal ppr-manifest.json: %v", err)
	}

	for route, entry := range manifest.Routes {
		diskEntry, ok := diskManifest.Routes[route]
		if !ok {
			t.Fatalf("route %q missing from disk manifest", route)
		}
		shellBytes, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(entry.ShellPath)))
		if err != nil {
			t.Fatalf("missing shell file %q for route %q: %v", entry.ShellPath, route, err)
		}
		sum := sha256.Sum256(shellBytes)
		wantHash := hex.EncodeToString(sum[:])
		if entry.SHA256 != wantHash || diskEntry.SHA256 != wantHash {
			t.Errorf("route %q SHA-256 = %q (disk %q), want %q", route, entry.SHA256, diskEntry.SHA256, wantHash)
		}
		if strings.Contains(string(shellBytes), "fw:ppr:hole") || strings.Contains(string(shellBytes), "fw:suspense:start") {
			t.Errorf("shell %q still contains raw hole markup: %s", entry.ShellPath, string(shellBytes))
		}
	}

	if !reflect.DeepEqual(manifest.Routes["/dashboard"].Holes, []string{"kpis", "alerts"}) {
		t.Fatalf("unexpected dashboard holes: %+v", manifest.Routes["/dashboard"].Holes)
	}
	if manifest.Routes["/"].ShellPath != "_fw/ppr/index.shell.html" {
		t.Fatalf("unexpected index shell path: %q", manifest.Routes["/"].ShellPath)
	}

	// Path traversal route must be rejected.
	if _, err := WritePPRExport(outDir, map[string]string{"../escape": "<p>bad</p>"}); err == nil {
		t.Fatal("expected traversal route to fail")
	}
}

type recordingFlushWriter struct {
	buf    bytes.Buffer
	events []string
}

func (r *recordingFlushWriter) Write(p []byte) (int, error) {
	r.events = append(r.events, "write:"+string(p))
	return r.buf.Write(p)
}

func (r *recordingFlushWriter) Flush() {
	r.events = append(r.events, "flush")
}

type errWriter struct {
	err error
}

func (e errWriter) Write([]byte) (int, error) { return 0, e.err }

func TestStreamPPR(t *testing.T) {
	t.Run("streams_static_prefix_before_resolving_holes", func(t *testing.T) {
		shell := `<head>H</head><body><!--fw:ppr:slot name="stats"-->|<main><!--fw:ppr:slot name="feed"--></main></body>`
		w := &recordingFlushWriter{}
		err := StreamPPR(w, shell, func(name string) string {
			w.events = append(w.events, "resolve:"+name)
			switch name {
			case "stats":
				return "<span>42</span>"
			case "feed":
				return "<ul><li>ok</li></ul>"
			default:
				return ""
			}
		})
		if err != nil {
			t.Fatalf("StreamPPR() err = %v", err)
		}

		want := `<head>H</head><body><span>42</span>|<main><ul><li>ok</li></ul></main></body>`
		if w.buf.String() != want {
			t.Fatalf("output mismatch:\ngot:  %s\nwant: %s", w.buf.String(), want)
		}

		wantEvents := []string{
			"write:<head>H</head><body>",
			"flush",
			"resolve:stats",
			"write:<span>42</span>",
			"flush",
			"write:|<main>",
			"flush",
			"resolve:feed",
			"write:<ul><li>ok</li></ul>",
			"flush",
			"write:</main></body>",
			"flush",
		}
		if !reflect.DeepEqual(w.events, wantEvents) {
			t.Fatalf("streaming event order mismatch:\ngot:  %v\nwant: %v", w.events, wantEvents)
		}
	})

	t.Run("missing_hole_and_nil_resolver", func(t *testing.T) {
		shell := `A<!--fw:ppr:slot name="missing"-->B<!--fw:ppr:slot name="present"-->C`
		var buf bytes.Buffer
		err := StreamPPR(&buf, shell, func(name string) string {
			if name == "present" {
				return "OK"
			}
			return ""
		})
		if err != nil {
			t.Fatalf("StreamPPR() err = %v", err)
		}
		if buf.String() != "ABOKC" {
			t.Fatalf("got %q, want %q", buf.String(), "ABOKC")
		}

		buf.Reset()
		if err := StreamPPR(&buf, shell, nil); err != nil {
			t.Fatalf("StreamPPR(nil resolver) err = %v", err)
		}
		if buf.String() != "ABC" {
			t.Fatalf("got %q, want %q", buf.String(), "ABC")
		}
	})

	t.Run("zero_hole_passthrough_and_errors", func(t *testing.T) {
		var buf bytes.Buffer
		plain := "<html><body>pure static</body></html>"
		if err := StreamPPR(&buf, plain, func(string) string {
			t.Fatal("resolver must not be called for zero-hole shell")
			return ""
		}); err != nil {
			t.Fatalf("StreamPPR() err = %v", err)
		}
		if buf.String() != plain {
			t.Fatalf("got %q, want %q", buf.String(), plain)
		}

		if err := StreamPPR(nil, plain, nil); err == nil {
			t.Fatal("expected error for nil writer")
		}
		sentinel := errors.New("boom")
		if err := StreamPPR(errWriter{err: sentinel}, plain, nil); !errors.Is(err, sentinel) {
			t.Fatalf("expected sentinel write error, got %v", err)
		}
	})
}

func TestCollectExportedHTMLRoutes(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"index.html":               "<h1>home</h1>",
		"about.html":               "<h1>about</h1>",
		"docs/intro/index.html":    "<h1>intro</h1>",
		"_fw/ppr/index.shell.html": "ignored",
		"_fw/assets/app.html":      "ignored",
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	routes, err := CollectExportedHTMLRoutes(dir)
	if err != nil {
		t.Fatalf("CollectExportedHTMLRoutes() err = %v", err)
	}
	want := map[string]string{
		"/":           "<h1>home</h1>",
		"/about":      "<h1>about</h1>",
		"/docs/intro": "<h1>intro</h1>",
	}
	if !reflect.DeepEqual(routes, want) {
		t.Fatalf("routes mismatch:\ngot:  %+v\nwant: %+v", routes, want)
	}
}

func TestExportPPRCLIFlag(t *testing.T) {
	cmdFWDir := filepath.Clean(filepath.Join("..", ".."))
	binPath := filepath.Join(t.TempDir(), "fw-test.exe")
	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	buildCmd.Dir = cmdFWDir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build cmd/fw failed: %v\n%s", err, string(out))
	}

	projDir := t.TempDir()
	distDir := filepath.Join(projDir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"app.abc.wasm":     "wasm",
		"wasm_exec.def.js": "exec",
		"loader.123.js":    "loader",
	} {
		if err := os.WriteFile(filepath.Join(distDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.EmitManifest(distDir, config.Manifest{
		SchemaVersion: config.SchemaVersionV1,
		BuildHash:     "abc",
		Assets: config.ManifestAssets{
			Wasm:     "app.abc.wasm",
			WasmExec: "wasm_exec.def.js",
			Loader:   "loader.123.js",
		},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	cfgBytes, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "fw.json"), cfgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// Pre-seed an extra exported route HTML containing a PPR hole.
	outDir := filepath.Join(projDir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(outDir, "dashboard.html"),
		[]byte(`<!doctype html><html><body><h1>Dash</h1><!--fw:ppr:hole name="stats"-->loading<!--/fw:ppr:hole--></body></html>`),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	runCmd := exec.Command(binPath, "--json", "export", "--out", outDir, "--target", "cloudflare", "--ppr")
	runCmd.Dir = projDir
	out, err := runCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fw export --ppr failed: %v\n%s", err, string(out))
	}

	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Files []string `json:"files"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatalf("unmarshal CLI JSON: %v\nraw=%s", err, string(out))
	}
	if !env.OK {
		t.Fatalf("expected ok=true, got %s", string(out))
	}

	manifestRaw, err := os.ReadFile(filepath.Join(outDir, "ppr-manifest.json"))
	if err != nil {
		t.Fatalf("expected ppr-manifest.json: %v", err)
	}
	var pprManifest PPRManifest
	if err := json.Unmarshal(manifestRaw, &pprManifest); err != nil {
		t.Fatalf("unmarshal ppr-manifest.json: %v", err)
	}
	dash, ok := pprManifest.Routes["/dashboard"]
	if !ok {
		t.Fatalf("expected /dashboard in ppr-manifest.json: %+v", pprManifest)
	}
	if !reflect.DeepEqual(dash.Holes, []string{"stats"}) {
		t.Fatalf("expected dashboard holes=[stats], got %+v", dash.Holes)
	}
	if _, ok := pprManifest.Routes["/"]; !ok {
		t.Fatalf("expected / (index.html) in ppr-manifest.json: %+v", pprManifest)
	}
}
