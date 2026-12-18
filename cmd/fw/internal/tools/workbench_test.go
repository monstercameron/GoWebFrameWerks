package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDiscoverStories(t *testing.T) {
	dir := t.TempDir()

	writeTempGoFile(t, dir, "components/button_story.go", `package components

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// StoryButton previews the primary button <script>safe</script> states.
func StoryButton(ctx context.Context) h.Node {
	return h.Button(h.T("Save"))
}

// StoryPrimaryCard previews a card component.
func StoryPrimaryCard() h.Node {
	return h.Div(h.T("Card"))
}

func helperNotAStory() {}
func Story() {}
type widget struct{}
func (widget) StoryMethod() {}
`)
	writeTempGoFile(t, dir, "components/helper.go", `package components

func StoryIgnoredInNonStoryFile() {}
`)
	writeTempGoFile(t, dir, "dist/ignored_story.go", `package dist

func StoryInDistIgnored() {}
`)

	cat, err := DiscoverStories(dir)
	if err != nil {
		t.Fatalf("DiscoverStories err = %v", err)
	}
	if cat.FilesScanned != 1 {
		t.Fatalf("FilesScanned = %d, want 1", cat.FilesScanned)
	}
	if cat.StoryCount != 2 || len(cat.Stories) != 2 {
		t.Fatalf("StoryCount = %d len=%d, want 2: %+v", cat.StoryCount, len(cat.Stories), cat.Stories)
	}

	s0 := cat.Stories[0]
	if s0.Name != "StoryButton" || s0.Title != "Button" || s0.Package != "components" || s0.File != "components/button_story.go" {
		t.Fatalf("unexpected first story: %+v", s0)
	}
	if !strings.Contains(s0.Signature, "func StoryButton(ctx context.Context) h.Node") {
		t.Fatalf("unexpected signature: %q", s0.Signature)
	}
	if !strings.Contains(s0.Source, `h.Button(h.T("Save"))`) {
		t.Fatalf("unexpected source snippet: %q", s0.Source)
	}

	s1 := cat.Stories[1]
	if s1.Name != "StoryPrimaryCard" || s1.Title != "Primary Card" {
		t.Fatalf("unexpected second story: %+v", s1)
	}
}

func TestWorkbenchHTTPServerAndStrictCSP(t *testing.T) {
	dir := t.TempDir()
	writeTempGoFile(t, dir, "ui/badge_story.go", `package ui

import "context"

// StoryStatusBadge shows <script>alert(1)</script> badge variants.
func StoryStatusBadge(ctx context.Context) string {
	return "ok"
}
`)

	handler, cat, err := NewWorkbenchHandler(dir)
	if err != nil {
		t.Fatalf("NewWorkbenchHandler err = %v", err)
	}
	if cat.StoryCount != 1 {
		t.Fatalf("StoryCount = %d, want 1", cat.StoryCount)
	}
	storyID := cat.Stories[0].ID

	srv := httptest.NewServer(handler)
	defer srv.Close()

	// 1. Index HTML + Strict-CSP headers + viewport presets + dark-mode toggle.
	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET / err = %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	body := string(bodyBytes)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	for _, required := range []string{"default-src 'self'", "script-src 'self'", "style-src 'self'", "object-src 'none'"} {
		if !strings.Contains(csp, required) {
			t.Fatalf("CSP header missing %q: %q", required, csp)
		}
	}
	if strings.Contains(csp, "'unsafe-inline'") || strings.Contains(csp, "'unsafe-eval'") {
		t.Fatalf("Strict CSP violation in header: %q", csp)
	}
	for _, forbidden := range []string{"<style", "style=", "onclick=", "onchange="} {
		if strings.Contains(strings.ToLower(body), forbidden) {
			t.Fatalf("Strict CSP violation in HTML body (%q):\n%s", forbidden, body)
		}
	}
	for _, want := range []string{
		`/workbench.css`,
		`/workbench.js`,
		`id="story-list"`,
		`data-story-id="` + storyID + `"`,
		`data-viewport="mobile" data-width="375"`,
		`data-viewport="tablet" data-width="768"`,
		`data-viewport="desktop" data-width="1280"`,
		`id="theme-toggle"`,
		`id="story-frame"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("workbench index missing %q:\n%s", want, body)
		}
	}

	// 2. External CSS + JS assets.
	cssResp, err := http.Get(srv.URL + "/workbench.css")
	if err != nil {
		t.Fatalf("GET /workbench.css err = %v", err)
	}
	cssBytes, _ := io.ReadAll(cssResp.Body)
	cssResp.Body.Close()
	cssText := string(cssBytes)
	if !strings.Contains(cssResp.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("unexpected css content-type: %q", cssResp.Header.Get("Content-Type"))
	}
	for _, want := range []string{"375px", "768px", "1280px", `[data-theme="dark"]`} {
		if !strings.Contains(cssText, want) {
			t.Fatalf("workbench.css missing %q", want)
		}
	}

	jsResp, err := http.Get(srv.URL + "/workbench.js")
	if err != nil {
		t.Fatalf("GET /workbench.js err = %v", err)
	}
	jsBytes, _ := io.ReadAll(jsResp.Body)
	jsResp.Body.Close()
	jsText := string(jsBytes)
	if strings.Contains(jsText, "innerHTML") || strings.Contains(jsText, "eval(") {
		t.Fatalf("workbench.js violates Strict CSP:\n%s", jsText)
	}

	// 3. JSON story catalog endpoint.
	apiResp, err := http.Get(srv.URL + "/api/stories")
	if err != nil {
		t.Fatalf("GET /api/stories err = %v", err)
	}
	apiBytes, _ := io.ReadAll(apiResp.Body)
	apiResp.Body.Close()
	var decoded WorkbenchCatalog
	if err := json.Unmarshal(apiBytes, &decoded); err != nil {
		t.Fatalf("unmarshal /api/stories: %v", err)
	}
	if decoded.StoryCount != 1 || decoded.Stories[0].ID != storyID {
		t.Fatalf("unexpected /api/stories payload: %+v", decoded)
	}

	// 4. Isolated story preview route with dark mode and HTML escaping.
	storyResp, err := http.Get(srv.URL + "/story/" + storyID + "?theme=dark")
	if err != nil {
		t.Fatalf("GET /story/ err = %v", err)
	}
	storyBytes, _ := io.ReadAll(storyResp.Body)
	storyResp.Body.Close()
	storyHTML := string(storyBytes)
	if storyResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /story/ status = %d, want 200", storyResp.StatusCode)
	}
	if storyResp.Header.Get("Content-Security-Policy") == "" {
		t.Fatal("story preview missing Content-Security-Policy header")
	}
	if !strings.Contains(storyHTML, `data-theme="dark"`) {
		t.Fatalf("expected dark theme attribute in story preview:\n%s", storyHTML)
	}
	if strings.Contains(storyHTML, "<script>alert(1)</script>") {
		t.Fatalf("unescaped script in story preview:\n%s", storyHTML)
	}

	// 5. Missing story returns 404.
	notFoundResp, err := http.Get(srv.URL + "/story/does-not-exist")
	if err != nil {
		t.Fatalf("GET missing story err = %v", err)
	}
	notFoundResp.Body.Close()
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing story status = %d, want 404", notFoundResp.StatusCode)
	}
}

func TestRunWorkbenchServerContextCancel(t *testing.T) {
	dir := t.TempDir()
	writeTempGoFile(t, dir, "ui/btn_story.go", `package ui
func StoryBtn() {}
`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	readyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- RunWorkbenchServer(ctx, WorkbenchOptions{
			RootDir: dir,
			Addr:    "127.0.0.1:0",
			OnReady: func(addr string) {
				readyCh <- addr
			},
		})
	}()

	var boundAddr string
	select {
	case boundAddr = <-readyCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for workbench server to start")
	}

	resp, err := http.Get("http://" + boundAddr + "/api/stories")
	if err != nil {
		t.Fatalf("GET running workbench err = %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case serveErr := <-errCh:
		if serveErr != nil {
			t.Fatalf("RunWorkbenchServer returned err = %v", serveErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for workbench server shutdown")
	}
}
