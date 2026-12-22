package builder

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/proctree"
)

// The protocol below is served by app.Handler when prerenderTokenEnv is set;
// see app/prerender_export_native.go in the framework.
const (
	prerenderTokenEnv     = "FW_PRERENDER"
	prerenderHeader       = "X-FW-Prerender"
	prerenderKindHeader   = "X-FW-Prerender-Kind"
	prerenderSkipHeader   = "X-FW-Prerender-Skip"
	prerenderNoteHeader   = "X-FW-Prerender-Note"
	prerenderLocaleHeader = "X-FW-Prerender-Locale"
	prerenderInfoPath     = "/_fw/prerender"
	prerenderManifestName = "fw-prerender.json"
	prerenderSchema       = 1

	prerenderStartTimeout = 3 * time.Minute
	prerenderPageTimeout  = 2 * time.Minute
)

// replayedHeaders are the response headers of a page that a server or CDN must
// send again. Everything else, such as cookies and request IDs, belongs to one
// request.
var replayedHeaders = []string{
	"Content-Language", "Content-Security-Policy", "Content-Security-Policy-Report-Only",
	"Cross-Origin-Embedder-Policy", "Cross-Origin-Opener-Policy", "Cross-Origin-Resource-Policy",
	"Link", "Location", "Permissions-Policy", "Referrer-Policy", "Reporting-Endpoints",
	"X-Content-Type-Options", "X-Frame-Options", "X-Robots-Tag",
}

var externalCSSRef = regexp.MustCompile(`/_fw/assets/[A-Za-z0-9._-]+\.css`)

type prerenderPage struct {
	Path   string `json:"path"`
	Locale string `json:"locale"`
	File   string `json:"file"`
	Listed bool   `json:"listed"`
}

type prerenderInfo struct {
	Schema   int             `json:"schema"`
	Build    string          `json:"build"`
	Assets   []string        `json:"assets"`
	Pages    []prerenderPage `json:"pages"`
	NotFound []prerenderPage `json:"notFound"`
	Skipped  []struct {
		Path   string `json:"path"`
		Reason string `json:"reason"`
	} `json:"skipped"`
}

type prerenderManifest struct {
	Schema int                         `json:"schema"`
	Build  string                      `json:"build"`
	Assets []string                    `json:"assets"`
	Pages  map[string]prerenderedEntry `json:"pages"`
	Files  map[string]string           `json:"files"`
}

type prerenderedEntry struct {
	File    string            `json:"file,omitempty"`
	Status  int               `json:"status"`
	Locale  string            `json:"locale,omitempty"`
	Headers map[string]string `json:"headers"`
}

// ssrExport collects an export in memory, so nothing is written unless every
// page rendered.
type ssrExport struct {
	opts  ExportOptions
	base  string
	token string
	http  *http.Client
	files map[string][]byte
	pages map[string]prerenderedEntry
	res   ExportResult
}

func exportSSR(ctx context.Context, opts ExportOptions) (ExportResult, error) {
	res := ExportResult{Target: opts.Target, OutDir: opts.OutDir}
	if opts.Target != "static" {
		return res, fmt.Errorf("--ssr exports only --target static (got %q)", opts.Target)
	}
	if opts.BasePath != "" && opts.BasePath != "/" {
		return res, errors.New("--base is not supported with --ssr: server-rendered links are root-relative")
	}
	if opts.APIOrigin != "" {
		return res, errors.New("--api-origin is not supported with --ssr")
	}
	if opts.Config.Features.HashMode {
		return res, errors.New("features.hashMode apps have no server-rendered routes to export")
	}

	tmp, err := os.MkdirTemp("", "fw-prerender-*")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)
	bin, err := buildPrerenderServer(ctx, opts, tmp)
	if err != nil {
		return res, err
	}
	var token [24]byte
	if _, err := rand.Read(token[:]); err != nil {
		return res, err
	}
	e := &ssrExport{
		opts:  opts,
		token: hex.EncodeToString(token[:]),
		http: &http.Client{
			Timeout:       prerenderPageTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		files: map[string][]byte{},
		pages: map[string]prerenderedEntry{},
		res:   res,
	}
	stop, err := e.startServer(ctx, bin)
	if err != nil {
		return e.res, err
	}
	defer stop()
	info, err := e.collect(ctx)
	if err != nil {
		return e.res, err
	}
	if err := e.write(info); err != nil {
		return e.res, err
	}
	return e.res, nil
}

func buildPrerenderServer(ctx context.Context, opts ExportOptions, tmp string) (string, error) {
	pkg := opts.Config.App.ServerPkg
	if pkg == "" {
		pkg = "./cmd/server"
	}
	bin := filepath.Join(tmp, "server")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-tags=production", "-o", bin, pkg)
	cmd.Dir = opts.ProjectDir
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build server %s: %w\n%s", pkg, err, bytes.TrimSpace(out))
	}
	return bin, nil
}

// tailBuffer keeps the last bytes of the server's output for error messages.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - 4096; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// startServer runs the built server on a free loopback port, which it passes as
// ADDR and PORT, the same contract as "fw dev".
func (e *ssrExport) startServer(ctx context.Context, bin string) (func(), error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := l.Addr().String()
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		return nil, err
	}
	e.base = "http://" + addr

	output := &tailBuffer{}
	cmd := exec.Command(bin)
	cmd.Dir = e.opts.ProjectDir
	cmd.Env = append(os.Environ(), "ADDR="+addr, "PORT="+strconv.Itoa(port), prerenderTokenEnv+"="+e.token)
	cmd.Stdout, cmd.Stderr = output, output
	cmd.WaitDelay = 5 * time.Second
	tree, err := proctree.New(cmd)
	if err != nil {
		return nil, err
	}
	if err := tree.Start(); err != nil {
		return nil, fmt.Errorf("start server: %w", err)
	}
	exited := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(exited)
	}()
	stop := func() {
		tree.Close()
		<-exited
	}

	deadline := time.NewTimer(prerenderStartTimeout)
	defer deadline.Stop()
	retry := time.NewTicker(50 * time.Millisecond)
	defer retry.Stop()
	for {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			_ = conn.Close()
			return stop, nil
		}
		select {
		case <-exited:
			stop()
			return nil, fmt.Errorf("server exited before listening: %v\n%s", exitErr, output)
		case <-deadline.C:
			stop()
			return nil, fmt.Errorf("server did not listen on %s within %s; it must read its address from ADDR or PORT\n%s", addr, prerenderStartTimeout, output)
		case <-ctx.Done():
			stop()
			return nil, ctx.Err()
		case <-retry.C:
		}
	}
}

func (e *ssrExport) get(ctx context.Context, urlPath, kind string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base+(&url.URL{Path: urlPath}).EscapedPath(), nil)
	if err != nil {
		return nil, nil, err
	}
	// A fixed host keeps anything derived from it the same on every run.
	req.Host = "localhost"
	req.Header.Set(prerenderHeader, e.token)
	req.Header.Set("Accept", "text/html,*/*")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "fw-export")
	if kind != "" {
		req.Header.Set(prerenderKindHeader, kind)
	}
	resp, err := e.http.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("GET %s: %w", urlPath, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("GET %s: %w", urlPath, err)
	}
	return resp, body, nil
}

func (e *ssrExport) warnf(format string, args ...any) {
	e.res.Warnings = append(e.res.Warnings, fmt.Sprintf(format, args...))
}

// add records an output file. Two sources must not claim one name.
func (e *ssrExport) add(name string, data []byte) error {
	if !fs.ValidPath(name) || name == "." || name == prerenderManifestName || strings.Contains(name, `\`) {
		return fmt.Errorf("cannot export to file %q", name)
	}
	if old, ok := e.files[name]; ok && !bytes.Equal(old, data) {
		return fmt.Errorf("FW-EXPORT-COLLISION: %q is produced twice (a public file and a route with the same path?)", name)
	}
	e.files[name] = data
	return nil
}

// pageFile maps a URL path to its output file.
func pageFile(urlPath string) (string, error) {
	if urlPath == "/" {
		return "index.html", nil
	}
	rel, ok := strings.CutPrefix(urlPath, "/")
	if !ok || !fs.ValidPath(rel) || strings.ContainsAny(rel, "\\?#\x00:") {
		return "", fmt.Errorf("path %q cannot be exported", urlPath)
	}
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasPrefix(seg, ".") || seg == "_fw" {
			return "", fmt.Errorf("path %q cannot be exported", urlPath)
		}
	}
	return rel + "/index.html", nil
}

func replayed(h http.Header) map[string]string {
	out := map[string]string{}
	for _, name := range replayedHeaders {
		if v := h.Values(name); len(v) > 0 {
			out[name] = strings.Join(v, ", ")
		}
	}
	return out
}

func (e *ssrExport) collect(ctx context.Context) (prerenderInfo, error) {
	var info prerenderInfo
	resp, body, err := e.get(ctx, prerenderInfoPath, "")
	if err != nil {
		return info, err
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &info) != nil || info.Schema != prerenderSchema {
		return info, fmt.Errorf("the server did not answer the prerender protocol (status %d): it must serve through app.Handler of a framework version that supports --ssr. %s",
			resp.StatusCode, truncated(body))
	}
	if len(info.Assets) == 0 {
		return info, errors.New("the server serves no client files: run fw build and give app.WithAssets its output")
	}
	for _, s := range info.Skipped {
		e.warnf("skipped %s: %s", s.Path, s.Reason)
	}

	for _, page := range info.Pages {
		if err := e.page(ctx, page); err != nil {
			return info, err
		}
	}
	for _, page := range info.NotFound {
		resp, body, err := e.get(ctx, page.Path, "notfound")
		if err != nil {
			return info, err
		}
		if reason := resp.Header.Get(prerenderSkipHeader); reason != "" {
			e.warnf("skipped %s: %s", page.File, reason)
			continue
		}
		if resp.StatusCode != http.StatusNotFound {
			return info, fmt.Errorf("render %s: status %d: %s", page.File, resp.StatusCode, truncated(body))
		}
		for _, note := range resp.Header.Values(prerenderNoteHeader) {
			e.warnf("%s: %s", page.File, note)
		}
		if err := e.add(page.File, body); err != nil {
			return info, err
		}
		// The entry is keyed by file: no URL path serves it.
		e.pages[page.File] = prerenderedEntry{File: page.File, Status: http.StatusNotFound, Locale: resp.Header.Get(prerenderLocaleHeader), Headers: replayed(resp.Header)}
	}
	if len(e.pages) == 0 {
		return info, errors.New("no page could be exported")
	}

	assets := slices.Clone(info.Assets)
	for _, data := range e.files {
		for _, ref := range externalCSSRef.FindAll(data, -1) {
			if name := path.Base(string(ref)); !slices.Contains(assets, name) {
				assets = append(assets, name)
			}
		}
	}
	for _, name := range assets {
		if isPrivateSymbolFile(name) {
			return info, fmt.Errorf("refusing to export private symbol file %q", name)
		}
		if err := e.fetchFile(ctx, "/_fw/assets/"+name, "_fw/assets/"+name, true); err != nil {
			return info, err
		}
	}
	for urlPath, file := range map[string]string{"/sw.js": "sw.js", "/manifest.webmanifest": "manifest.webmanifest"} {
		if err := e.fetchFile(ctx, urlPath, file, false); err != nil {
			return info, err
		}
	}

	publicWarnings, err := walkPublicAssets(e.opts.PublicDir, e.add)
	if err != nil {
		return info, err
	}
	e.res.Warnings = append(e.res.Warnings, publicWarnings...)
	return info, nil
}

// fetchFile exports one file the server generates or embeds. An optional file
// is one the app may not have: it is exported when it answers 200 and is not an
// HTML page.
func (e *ssrExport) fetchFile(ctx context.Context, urlPath, file string, required bool) error {
	resp, body, err := e.get(ctx, urlPath, "")
	if err != nil {
		return err
	}
	found := resp.StatusCode == http.StatusOK && resp.Header.Get(prerenderSkipHeader) == "" &&
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html")
	switch {
	case found:
		return e.add(file, body)
	case required:
		return fmt.Errorf("GET %s: status %d", urlPath, resp.StatusCode)
	}
	return nil
}

func (e *ssrExport) page(ctx context.Context, page prerenderPage) error {
	file, err := pageFile(page.Path)
	if err != nil {
		if page.Listed {
			return err
		}
		e.warnf("skipped %s: %v", page.Path, err)
		return nil
	}
	resp, body, err := e.get(ctx, page.Path, "")
	if err != nil {
		return err
	}
	if reason := resp.Header.Get(prerenderSkipHeader); reason != "" {
		e.warnf("skipped %s: %s", page.Path, reason)
		return nil
	}
	for _, note := range resp.Header.Values(prerenderNoteHeader) {
		e.warnf("%s: %s", page.Path, note)
	}
	entry := prerenderedEntry{Status: resp.StatusCode, Locale: resp.Header.Get(prerenderLocaleHeader), Headers: replayed(resp.Header)}
	switch {
	case resp.StatusCode == http.StatusOK:
		entry.File = file
		if err := e.add(file, body); err != nil {
			return err
		}
	case resp.StatusCode >= 300 && resp.StatusCode < 400 && entry.Headers["Location"] != "":
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden,
		resp.StatusCode == http.StatusNotFound && !page.Listed:
		e.warnf("skipped %s: it answers %d", page.Path, resp.StatusCode)
		return nil
	default:
		return fmt.Errorf("render %s: status %d: %s", page.Path, resp.StatusCode, truncated(body))
	}
	e.pages[page.Path] = entry
	return nil
}

func truncated(body []byte) string {
	const max = 300
	s := strings.TrimSpace(string(body))
	if len(s) > max {
		return s[:max] + "..."
	}
	return s
}

func compressibleExport(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".js", ".mjs", ".css", ".wasm", ".json", ".svg", ".xml", ".txt", ".ico", ".webmanifest", ".md", ".csv":
		return true
	}
	return false
}

// precompress adds .br and .gz siblings. A public file that already is a
// sibling keeps its own bytes.
func (e *ssrExport) precompress() error {
	names := make([]string, 0, len(e.files))
	for name := range e.files {
		if compressibleExport(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		data := e.files[name]
		var gz bytes.Buffer
		gw, err := gzip.NewWriterLevel(&gz, gzip.BestCompression)
		if err != nil {
			return err
		}
		if _, err := gw.Write(data); err != nil {
			return err
		}
		if err := gw.Close(); err != nil {
			return err
		}
		var br bytes.Buffer
		bw := brotli.NewWriterLevel(&br, brotli.BestCompression)
		if _, err := bw.Write(data); err != nil {
			return err
		}
		if err := bw.Close(); err != nil {
			return err
		}
		// The generated sibling wins over a public one that may be stale.
		e.files[name+".gz"], e.files[name+".br"] = gz.Bytes(), br.Bytes()
	}
	return nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// noSymlinks reports the file info of name, or nil when it does not exist. It
// refuses a path with a symlink in it: os.Root alone follows links that stay
// inside the root.
func noSymlinks(root *os.Root, name string) (fs.FileInfo, error) {
	var info fs.FileInfo
	prefix := ""
	for _, seg := range strings.Split(name, "/") {
		prefix = path.Join(prefix, seg)
		next, err := root.Lstat(prefix)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if next.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("refusing to write through the symlink %q in the output directory", prefix)
		}
		info = next
	}
	return info, nil
}

// replaceFile writes through a new file and a rename, so an existing link to
// the old file never receives the new content.
func replaceFile(root *os.Root, name string, data []byte) error {
	if dir := path.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := name + ".tmp-" + hex.EncodeToString(suffix[:])
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		_ = root.Remove(tmp)
	}
	return err
}

// write checks every destination before it changes any, writes the export and
// its manifest, and then removes files that only an earlier export produced.
func (e *ssrExport) write(info prerenderInfo) error {
	if err := e.precompress(); err != nil {
		return err
	}
	if err := os.MkdirAll(e.opts.OutDir, 0o755); err != nil {
		return fmt.Errorf("create export outDir: %w", err)
	}
	root, err := os.OpenRoot(e.opts.OutDir)
	if err != nil {
		return fmt.Errorf("open export root: %w", err)
	}
	defer root.Close()

	var previous prerenderManifest
	if fi, err := noSymlinks(root, prerenderManifestName); err != nil {
		return err
	} else if fi != nil {
		raw, err := root.ReadFile(prerenderManifestName)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &previous); err != nil {
			return fmt.Errorf("%s in the output directory is not from fw export: %w", prerenderManifestName, err)
		}
	}

	names := make([]string, 0, len(e.files))
	manifest := prerenderManifest{Schema: prerenderSchema, Build: info.Build, Assets: info.Assets, Pages: e.pages, Files: map[string]string{}}
	for name, data := range e.files {
		names = append(names, name)
		manifest.Files[name] = digest(data)
	}
	slices.Sort(names)
	for _, name := range names {
		fi, err := noSymlinks(root, name)
		if err != nil {
			return err
		}
		if fi == nil || previous.Files[name] != "" {
			continue
		}
		old, err := root.ReadFile(name)
		if err != nil {
			return err
		}
		if !bytes.Equal(old, e.files[name]) {
			return fmt.Errorf("refusing to overwrite %q: it was not created by an earlier export; use an empty output directory", name)
		}
	}

	for _, name := range names {
		if err := replaceFile(root, name, e.files[name]); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := replaceFile(root, prerenderManifestName, append(raw, '\n')); err != nil {
		return fmt.Errorf("write %s: %w", prerenderManifestName, err)
	}
	e.res.Files = append(names, prerenderManifestName)
	e.prune(root, previous, manifest)
	return nil
}

func (e *ssrExport) prune(root *os.Root, previous, current prerenderManifest) {
	stale := make([]string, 0, len(previous.Files))
	for name := range previous.Files {
		if current.Files[name] == "" && fs.ValidPath(name) && name != "." {
			stale = append(stale, name)
		}
	}
	slices.Sort(stale)
	for _, name := range stale {
		fi, err := noSymlinks(root, name)
		if err != nil || fi == nil || !fi.Mode().IsRegular() {
			continue
		}
		data, err := root.ReadFile(name)
		if err != nil || digest(data) != previous.Files[name] {
			e.warnf("kept %s: it changed since the export that created it", name)
			continue
		}
		if err := root.Remove(name); err != nil {
			e.warnf("could not remove the stale file %s: %v", name, err)
			continue
		}
		// Remove fails on a directory that still holds something.
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if root.Remove(dir) != nil {
				break
			}
		}
	}
}
