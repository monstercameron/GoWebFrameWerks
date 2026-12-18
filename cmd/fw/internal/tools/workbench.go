package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"html/template"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

const workbenchStrictCSP = "default-src 'self'; script-src 'self'; style-src 'self'; frame-src 'self'; connect-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'self'; form-action 'self'"

// StoryEntry describes a discovered `Story*` function inside a `*_story.go` file.
type StoryEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Title       string `json:"title"`
	Package     string `json:"package"`
	File        string `json:"file"`
	Line        int    `json:"line"`
	Signature   string `json:"signature"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"`
}

// WorkbenchCatalog holds all discovered component stories in a workspace.
type WorkbenchCatalog struct {
	RootDir      string       `json:"rootDir"`
	FilesScanned int          `json:"filesScanned"`
	StoryCount   int          `json:"storyCount"`
	Stories      []StoryEntry `json:"stories"`
}

// WorkbenchOptions configures the HTTP component workbench server.
type WorkbenchOptions struct {
	RootDir string
	Addr    string
	OnReady func(addr string)
}

// DiscoverStories scans rootDir for `*_story.go` files and extracts exported `Story*` functions.
func DiscoverStories(rootDir string) (*WorkbenchCatalog, error) {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "."
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve root dir %q: %w", rootDir, err)
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return nil, fmt.Errorf("stat root dir %q: %w", rootDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("workbench root %q is not a directory", rootDir)
	}

	catalog := &WorkbenchCatalog{
		RootDir: filepath.ToSlash(absRoot),
		Stories: []StoryEntry{},
	}

	fset := token.NewFileSet()
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "dist" || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_story.go") {
			return nil
		}

		f, parseErr := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if parseErr != nil {
			return fmt.Errorf("parse story file %q: %w", path, parseErr)
		}
		catalog.FilesScanned++

		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil {
			rel = path
		}
		relSlash := filepath.ToSlash(rel)

		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name == nil {
				continue
			}
			name := fn.Name.Name
			if !strings.HasPrefix(name, "Story") || len(name) <= len("Story") {
				continue
			}

			pos := fset.Position(fn.Pos())
			sig := formatStorySignature(fset, fn)
			src := formatStorySource(fset, fn)
			desc := ""
			if fn.Doc != nil {
				desc = strings.TrimSpace(fn.Doc.Text())
			}

			catalog.Stories = append(catalog.Stories, StoryEntry{
				ID:          buildStoryID(relSlash, name),
				Name:        name,
				Title:       formatStoryTitle(name),
				Package:     f.Name.Name,
				File:        relSlash,
				Line:        pos.Line,
				Signature:   sig,
				Description: desc,
				Source:      src,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(catalog.Stories, func(i, j int) bool {
		if catalog.Stories[i].File != catalog.Stories[j].File {
			return catalog.Stories[i].File < catalog.Stories[j].File
		}
		if catalog.Stories[i].Line != catalog.Stories[j].Line {
			return catalog.Stories[i].Line < catalog.Stories[j].Line
		}
		return catalog.Stories[i].Name < catalog.Stories[j].Name
	})

	seenIDs := make(map[string]int, len(catalog.Stories))
	for i := range catalog.Stories {
		base := catalog.Stories[i].ID
		seenIDs[base]++
		if seenIDs[base] > 1 {
			catalog.Stories[i].ID = fmt.Sprintf("%s-%d", base, seenIDs[base])
		}
	}
	catalog.StoryCount = len(catalog.Stories)
	return catalog, nil
}

// NewWorkbenchHandler returns a Strict-CSP HTTP handler for the isolated component
// workbench UI along with the initially discovered story catalog.
func NewWorkbenchHandler(rootDir string) (http.Handler, *WorkbenchCatalog, error) {
	initial, err := DiscoverStories(rootDir)
	if err != nil {
		return nil, nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		applyWorkbenchSecurityHeaders(w.Header())
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		cat, err := DiscoverStories(rootDir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(BuildWorkbenchHTML(cat)))
	})

	mux.HandleFunc("/workbench.css", func(w http.ResponseWriter, r *http.Request) {
		applyWorkbenchSecurityHeaders(w.Header())
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write([]byte(workbenchCSS))
	})

	mux.HandleFunc("/workbench.js", func(w http.ResponseWriter, r *http.Request) {
		applyWorkbenchSecurityHeaders(w.Header())
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		_, _ = w.Write([]byte(workbenchJS))
	})

	mux.HandleFunc("/api/stories", func(w http.ResponseWriter, r *http.Request) {
		applyWorkbenchSecurityHeaders(w.Header())
		cat, err := DiscoverStories(rootDir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(cat)
	})

	mux.HandleFunc("/story/", func(w http.ResponseWriter, r *http.Request) {
		applyWorkbenchSecurityHeaders(w.Header())
		idRaw := strings.TrimPrefix(r.URL.Path, "/story/")
		id, err := url.PathUnescape(strings.TrimSpace(idRaw))
		if err != nil || id == "" {
			http.NotFound(w, r)
			return
		}
		cat, err := DiscoverStories(rootDir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var matched *StoryEntry
		for i := range cat.Stories {
			if cat.Stories[i].ID == id {
				matched = &cat.Stories[i]
				break
			}
		}
		if matched == nil {
			http.NotFound(w, r)
			return
		}
		theme := "light"
		if strings.EqualFold(r.URL.Query().Get("theme"), "dark") {
			theme = "dark"
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(buildStoryPreviewHTML(*matched, theme)))
	})

	return mux, initial, nil
}

// RunWorkbenchServer starts the isolated Strict-CSP component workbench HTTP server
// and blocks until ctx is cancelled or the server stops.
func RunWorkbenchServer(ctx context.Context, opts WorkbenchOptions) error {
	addr := strings.TrimSpace(opts.Addr)
	if addr == "" {
		addr = "127.0.0.1:3030"
	}
	handler, _, err := NewWorkbenchHandler(opts.RootDir)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen workbench %q: %w", addr, err)
	}
	if opts.OnReady != nil {
		opts.OnReady(ln.Addr().String())
	}

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case serveErr := <-errCh:
		return serveErr
	}
}

// BuildWorkbenchHTML renders the Strict-CSP isolated workbench index HTML document
// with sidebar story picker, viewport width presets (375px / 768px / 1280px), and dark-mode toggle.
func BuildWorkbenchHTML(catalog *WorkbenchCatalog) string {
	type indexViewData struct {
		Catalog    *WorkbenchCatalog
		FirstStory *StoryEntry
	}
	data := indexViewData{Catalog: catalog}
	if catalog != nil && len(catalog.Stories) > 0 {
		data.FirstStory = &catalog.Stories[0]
	}
	var buf bytes.Buffer
	_ = workbenchIndexTmpl.Execute(&buf, data)
	return buf.String()
}

func buildStoryPreviewHTML(story StoryEntry, theme string) string {
	type previewData struct {
		Story StoryEntry
		Theme string
	}
	var buf bytes.Buffer
	_ = workbenchPreviewTmpl.Execute(&buf, previewData{Story: story, Theme: theme})
	return buf.String()
}

func applyWorkbenchSecurityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", workbenchStrictCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "no-referrer")
}

func formatStorySignature(fset *token.FileSet, fn *ast.FuncDecl) string {
	sigDecl := &ast.FuncDecl{
		Name: fn.Name,
		Type: fn.Type,
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, sigDecl); err != nil {
		return "func " + fn.Name.Name + "(...)"
	}
	return strings.TrimSpace(buf.String())
}

func formatStorySource(fset *token.FileSet, fn *ast.FuncDecl) string {
	clone := *fn
	clone.Doc = nil
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, &clone); err != nil {
		return ""
	}
	return strings.TrimSpace(buf.String())
}

func buildStoryID(relFile, fnName string) string {
	base := strings.TrimSuffix(relFile, "_story.go")
	raw := strings.ToLower(base + "-" + fnName)
	var b strings.Builder
	prevDash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func formatStoryTitle(fnName string) string {
	trimmed := strings.TrimPrefix(fnName, "Story")
	if trimmed == "" {
		return fnName
	}
	runes := []rune(trimmed)
	var b strings.Builder
	for i, r := range runes {
		if i > 0 && unicode.IsUpper(r) {
			prevLower := unicode.IsLower(runes[i-1])
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if prevLower || nextLower {
				b.WriteByte(' ')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

var workbenchIndexTmpl = template.Must(template.New("workbench-index").Parse(`<!DOCTYPE html>
<html lang="en" data-theme="light">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>GoWebFrameWerks Workbench</title>
  <link rel="stylesheet" href="/workbench.css">
  <script src="/workbench.js" defer></script>
</head>
<body class="wb-shell">
  <aside class="wb-sidebar" aria-label="Story picker">
    <div class="wb-brand">
      <strong>fw workbench</strong>
      <span class="wb-count">{{if .Catalog}}{{.Catalog.StoryCount}}{{else}}0{{end}} stories</span>
    </div>
    <ul id="story-list" class="wb-story-list">
      {{if .Catalog}}
        {{range $idx, $s := .Catalog.Stories}}
        <li>
          <button type="button" class="wb-story-btn{{if eq $idx 0}} is-active{{end}}" data-story-id="{{$s.ID}}" data-story-title="{{$s.Title}}" data-story-file="{{$s.File}}:{{$s.Line}}">
            <span class="wb-story-title">{{$s.Title}}</span>
            <span class="wb-story-meta">{{$s.Package}} · {{$s.File}}</span>
          </button>
        </li>
        {{end}}
      {{end}}
    </ul>
  </aside>
  <section class="wb-main">
    <header class="wb-toolbar">
      <div class="wb-active-meta">
        <span id="active-story-title" class="wb-active-title">{{if .FirstStory}}{{.FirstStory.Title}}{{else}}No stories discovered{{end}}</span>
        <span id="active-story-file" class="wb-active-file">{{if .FirstStory}}{{.FirstStory.File}}:{{.FirstStory.Line}}{{else}}Add *_story.go with func Story*(...){{end}}</span>
      </div>
      <div class="wb-controls">
        <div class="wb-presets" role="group" aria-label="Viewport width presets">
          <button type="button" class="wb-btn wb-preset-btn" data-viewport="mobile" data-width="375" aria-pressed="false">Mobile 375px</button>
          <button type="button" class="wb-btn wb-preset-btn" data-viewport="tablet" data-width="768" aria-pressed="false">Tablet 768px</button>
          <button type="button" class="wb-btn wb-preset-btn is-active" data-viewport="desktop" data-width="1280" aria-pressed="true">Desktop 1280px</button>
        </div>
        <button type="button" id="theme-toggle" class="wb-btn" aria-pressed="false">Dark Mode</button>
      </div>
    </header>
    <main class="wb-stage">
      {{if .FirstStory}}
      <iframe id="story-frame" class="wb-frame wb-frame-desktop" title="Isolated Story Preview" src="/story/{{.FirstStory.ID}}?theme=light"></iframe>
      {{else}}
      <div class="wb-empty">
        <h2>No component stories found</h2>
        <p>Create a <code>*_story.go</code> file exporting <code>func StoryButton(ctx context.Context) h.Node</code> to preview it here.</p>
      </div>
      {{end}}
    </main>
  </section>
</body>
</html>
`))

var workbenchPreviewTmpl = template.Must(template.New("workbench-preview").Parse(`<!DOCTYPE html>
<html lang="en" data-theme="{{.Theme}}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{.Story.Title}} — fw workbench</title>
  <link rel="stylesheet" href="/workbench.css">
</head>
<body class="wb-preview-body">
  <article id="story-preview-root" class="wb-preview-card" data-story-id="{{.Story.ID}}">
    <header class="wb-preview-header">
      <h1>{{.Story.Title}}</h1>
      <p class="wb-preview-sub">{{.Story.Package}} · {{.Story.File}}:{{.Story.Line}}</p>
    </header>
    {{if .Story.Description}}
    <p class="wb-preview-desc">{{.Story.Description}}</p>
    {{end}}
    <section class="wb-preview-sig">
      <h2>Signature</h2>
      <pre><code>{{.Story.Signature}}</code></pre>
    </section>
    {{if .Story.Source}}
    <section class="wb-preview-src">
      <h2>Story Source</h2>
      <pre><code>{{.Story.Source}}</code></pre>
    </section>
    {{end}}
  </article>
</body>
</html>
`))

const workbenchCSS = `:root {
  --wb-bg: #f8fafc;
  --wb-surface: #ffffff;
  --wb-border: #e2e8f0;
  --wb-text: #0f172a;
  --wb-muted: #64748b;
  --wb-accent: #2563eb;
  --wb-accent-fg: #ffffff;
  --wb-code-bg: #f1f5f9;
}

[data-theme="dark"] {
  --wb-bg: #0b1120;
  --wb-surface: #111827;
  --wb-border: #1f2937;
  --wb-text: #f8fafc;
  --wb-muted: #94a3b8;
  --wb-accent: #3b82f6;
  --wb-accent-fg: #ffffff;
  --wb-code-bg: #1e293b;
}

* { box-sizing: border-box; }

html, body {
  margin: 0;
  padding: 0;
  background: var(--wb-bg);
  color: var(--wb-text);
  font-family: system-ui, -apple-system, Segoe UI, Roboto, sans-serif;
}

.wb-shell {
  display: flex;
  min-height: 100vh;
}

.wb-sidebar {
  width: 280px;
  flex-shrink: 0;
  background: var(--wb-surface);
  border-right: 1px solid var(--wb-border);
  display: flex;
  flex-direction: column;
}

.wb-brand {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 1rem;
  border-bottom: 1px solid var(--wb-border);
}

.wb-count {
  font-size: 0.75rem;
  color: var(--wb-muted);
}

.wb-story-list {
  list-style: none;
  margin: 0;
  padding: 0.5rem;
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}

.wb-story-btn {
  width: 100%;
  text-align: left;
  background: transparent;
  color: var(--wb-text);
  border: 1px solid transparent;
  border-radius: 0.375rem;
  padding: 0.5rem 0.75rem;
  cursor: pointer;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.wb-story-btn:hover {
  background: var(--wb-code-bg);
}

.wb-story-btn.is-active {
  background: var(--wb-accent);
  color: var(--wb-accent-fg);
}

.wb-story-btn.is-active .wb-story-meta {
  color: var(--wb-accent-fg);
  opacity: 0.9;
}

.wb-story-title {
  font-weight: 600;
  font-size: 0.875rem;
}

.wb-story-meta {
  font-size: 0.75rem;
  color: var(--wb-muted);
}

.wb-main {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.wb-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.75rem 1rem;
  background: var(--wb-surface);
  border-bottom: 1px solid var(--wb-border);
}

.wb-active-meta {
  display: flex;
  flex-direction: column;
}

.wb-active-title {
  font-weight: 600;
  font-size: 0.95rem;
}

.wb-active-file {
  font-size: 0.75rem;
  color: var(--wb-muted);
}

.wb-controls {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
}

.wb-presets {
  display: inline-flex;
  gap: 0.25rem;
}

.wb-btn {
  background: var(--wb-surface);
  color: var(--wb-text);
  border: 1px solid var(--wb-border);
  border-radius: 0.375rem;
  padding: 0.375rem 0.625rem;
  font-size: 0.8rem;
  cursor: pointer;
}

.wb-btn.is-active {
  background: var(--wb-accent);
  color: var(--wb-accent-fg);
  border-color: var(--wb-accent);
}

.wb-stage {
  flex: 1;
  padding: 1.5rem;
  overflow: auto;
  display: flex;
  justify-content: center;
  align-items: flex-start;
}

.wb-frame {
  border: 1px solid var(--wb-border);
  border-radius: 0.5rem;
  background: var(--wb-surface);
  min-height: 520px;
  max-width: 100%;
  transition: width 150ms ease;
}

.wb-frame-mobile { width: 375px; }
.wb-frame-tablet { width: 768px; }
.wb-frame-desktop { width: 1280px; }

.wb-empty, .wb-preview-card {
  background: var(--wb-surface);
  border: 1px solid var(--wb-border);
  border-radius: 0.5rem;
  padding: 1.25rem;
  max-width: 820px;
  width: 100%;
}

.wb-preview-body {
  padding: 1rem;
  background: var(--wb-bg);
}

.wb-preview-header h1 {
  margin: 0 0 0.25rem;
  font-size: 1.25rem;
}

.wb-preview-sub {
  margin: 0 0 0.75rem;
  color: var(--wb-muted);
  font-size: 0.85rem;
}

.wb-preview-desc {
  margin: 0 0 1rem;
}

pre {
  margin: 0.25rem 0 1rem;
  padding: 0.75rem;
  background: var(--wb-code-bg);
  border-radius: 0.375rem;
  overflow-x: auto;
  font-size: 0.82rem;
}
`

const workbenchJS = `document.addEventListener("DOMContentLoaded", function () {
  var root = document.documentElement;
  var frame = document.getElementById("story-frame");
  var titleEl = document.getElementById("active-story-title");
  var fileEl = document.getElementById("active-story-file");
  var themeBtn = document.getElementById("theme-toggle");
  var storyButtons = Array.prototype.slice.call(document.querySelectorAll(".wb-story-btn"));
  var presetButtons = Array.prototype.slice.call(document.querySelectorAll(".wb-preset-btn"));

  var currentTheme = root.getAttribute("data-theme") === "dark" ? "dark" : "light";
  var currentStoryId = storyButtons.length > 0 ? storyButtons[0].getAttribute("data-story-id") : "";

  function updateFrame() {
    if (!frame || !currentStoryId) {
      return;
    }
    frame.setAttribute("src", "/story/" + encodeURIComponent(currentStoryId) + "?theme=" + encodeURIComponent(currentTheme));
  }

  storyButtons.forEach(function (btn) {
    btn.addEventListener("click", function () {
      storyButtons.forEach(function (b) { b.classList.remove("is-active"); });
      btn.classList.add("is-active");
      currentStoryId = btn.getAttribute("data-story-id") || "";
      if (titleEl) {
        titleEl.textContent = btn.getAttribute("data-story-title") || currentStoryId;
      }
      if (fileEl) {
        fileEl.textContent = btn.getAttribute("data-story-file") || "";
      }
      updateFrame();
    });
  });

  presetButtons.forEach(function (btn) {
    btn.addEventListener("click", function () {
      presetButtons.forEach(function (b) {
        b.classList.remove("is-active");
        b.setAttribute("aria-pressed", "false");
      });
      btn.classList.add("is-active");
      btn.setAttribute("aria-pressed", "true");
      if (!frame) {
        return;
      }
      frame.classList.remove("wb-frame-mobile", "wb-frame-tablet", "wb-frame-desktop");
      var vp = btn.getAttribute("data-viewport") || "desktop";
      frame.classList.add("wb-frame-" + vp);
    });
  });

  if (themeBtn) {
    themeBtn.addEventListener("click", function () {
      currentTheme = currentTheme === "dark" ? "light" : "dark";
      root.setAttribute("data-theme", currentTheme);
      themeBtn.setAttribute("aria-pressed", currentTheme === "dark" ? "true" : "false");
      themeBtn.textContent = currentTheme === "dark" ? "Light Mode" : "Dark Mode";
      updateFrame();
    });
  }
});
`
