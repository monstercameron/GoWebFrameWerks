//go:build !js || !wasm

package pwa

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"strings"
)

// File is one file that the service worker downloads and checks when it
// installs, and answers from its own store afterwards.
type File struct {
	// URL is the address that pages ask for.
	URL string `json:"url"`
	// From is the address to download, or "" for URL itself. When it ends in
	// ".gz" and URL does not, the file is stored compressed and unpacked each
	// time it is served. The server must send such a file as it is, without a
	// Content-Encoding header, because a browser unpacks an encoded answer.
	From string `json:"from,omitempty"`
	// SHA256 is the SHA-256 of the downloaded bytes in hexadecimal, so for a
	// compressed file that of the .gz file. With "", the answer is only checked
	// for a redirect, for a content type that does not fit the address, and for
	// being gzip data when From is.
	SHA256 string `json:"sha256,omitempty"`
}

// What a file's answer may be when it is HTML.
const (
	htmlNo   = "no"   // HTML is an error or a login page in place of the file
	htmlMay  = "may"  // the address does not say
	htmlMust = "must" // the address is a page
)

type workerFile struct {
	URL    string `json:"url"`
	From   string `json:"from"`
	SHA256 string `json:"sha256,omitempty"`
	Type   string `json:"type,omitempty"` // content type by address, "" when unknown
	HTML   string `json:"html"`
	Gzip   bool   `json:"gzip,omitempty"`
	Own    bool   `json:"own,omitempty"`     // listed in Files: a navigation to it gets it, not Shell
	Bad    string `json:"problem,omitempty"` // fails the installation with this reason
}

type workerConfig struct {
	CacheName   string       `json:"cacheName"`
	CachePrefix string       `json:"cachePrefix"`
	Shell       string       `json:"shell"`
	Network     []string     `json:"network"`
	Files       []workerFile `json:"files"`
}

// workerContentTypes is fixed, so that the worker does not depend on the MIME
// table of the machine that generates it.
var workerContentTypes = map[string]string{
	".avif": "image/avif", ".bin": "application/octet-stream", ".css": "text/css; charset=utf-8",
	".csv": "text/csv; charset=utf-8", ".gif": "image/gif", ".glb": "model/gltf-binary",
	".htm": "text/html; charset=utf-8", ".html": "text/html; charset=utf-8", ".ico": "image/x-icon",
	".jpeg": "image/jpeg", ".jpg": "image/jpeg", ".js": "text/javascript; charset=utf-8",
	".json": "application/json", ".mjs": "text/javascript; charset=utf-8", ".mp3": "audio/mpeg",
	".mp4": "video/mp4", ".ogg": "audio/ogg", ".otf": "font/otf", ".pdf": "application/pdf",
	".png": "image/png", ".svg": "image/svg+xml", ".ttf": "font/ttf", ".txt": "text/plain; charset=utf-8",
	".wasm": "application/wasm", ".wav": "audio/wav", ".webm": "video/webm",
	".webmanifest": "application/manifest+json", ".webp": "image/webp", ".woff": "font/woff",
	".woff2": "font/woff2", ".xml": "application/xml", ".zip": "application/zip",
}

// urlExt returns the lower-case extension of the path of a URL.
func urlExt(raw string) string {
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	return strings.ToLower(path.Ext(raw))
}

func newWorkerFile(f File) workerFile {
	if f.From == "" {
		f.From = f.URL
	}
	ext, fromExt := urlExt(f.URL), urlExt(f.From)
	w := workerFile{
		URL:    f.URL,
		From:   f.From,
		SHA256: strings.ToLower(strings.TrimSpace(f.SHA256)),
		Gzip:   fromExt == ".gz" && ext != ".gz",
	}
	if ext == "" && w.Gzip {
		// "/" from "/index.html.gz".
		ext = urlExt(f.From[:strings.LastIndex(strings.ToLower(f.From), ".gz")])
	}
	w.Type = workerContentTypes[ext]
	switch {
	case strings.HasPrefix(w.Type, "text/html"):
		w.HTML = htmlMust
	case ext == "":
		w.HTML = htmlMay
	default:
		w.HTML = htmlNo
	}
	switch {
	case f.URL == "":
		w.Bad = "a file in Files has no URL"
	case (fromExt == ".br" || fromExt == ".zst") && ext != fromExt:
		w.Bad = f.From + " is compressed in a way the worker cannot unpack; use a .gz file"
	}
	return w
}

// workerFiles lists what the worker stores: Files, then Shell, then
// PrecacheURLs, each address once.
func workerFiles(cfg ServerConfig) []workerFile {
	out := make([]workerFile, 0, len(cfg.Files)+len(cfg.PrecacheURLs)+1)
	seen := make(map[string]int, cap(out))
	add := func(w workerFile) {
		if _, ok := seen[w.URL]; !ok {
			seen[w.URL] = len(out)
			out = append(out, w)
		}
	}
	for _, f := range cfg.Files {
		w := newWorkerFile(f)
		w.Own = true
		add(w)
	}
	if cfg.Shell != "" {
		add(newWorkerFile(File{URL: cfg.Shell}))
		out[seen[cfg.Shell]].HTML = htmlMust
	}
	for _, u := range cfg.PrecacheURLs {
		if u == "" {
			continue
		}
		w := newWorkerFile(File{URL: u})
		if w.Type == "" {
			w.HTML = htmlMay // "/about.php" is a page
		}
		add(w)
	}
	return out
}

// ServiceWorkerJS renders a deterministic, zero-eval /sw.js parameterized solely
// via embedded JSON.
//
// On installation the worker downloads Shell, Files and PrecacheURLs into a
// cache of its own, named CacheName + "fw-precache-" + BuildHash and a digest of
// the worker, so two different workers never share a cache. If one file cannot
// be loaded, checked or stored, the installation fails, nothing is kept, and the
// pages of the app get the reason in Registration.State. The browser installs a
// new worker only when the script changes, so BuildHash (or a SHA256) must
// change with every deploy. A new worker waits until Registration.ApplyUpdate.
//
// With Shell, every navigation is answered with the stored Shell, and every
// stored file from the store, so a page keeps getting the version it started
// with. Exceptions are the prefixes in Network, which the worker never touches,
// addresses listed in Files, and addresses under /_fw/.
//
// Without Shell, navigations go to the network. A stored file is then answered
// from the store first only if its address belongs to one version: its name
// holds a hash (app.0123abcd.wasm) or its answer is marked immutable. Any other
// file is asked from the network first, because the page may be of a newer
// version.
//
// The worker never stores a page because somebody visited it: such a page may be
// personal. HTML is stored only for the addresses that the configuration names,
// and not if the server marks it private or no-store, unless its SHA256 is
// given. Offline, a navigation without a stored page gets a small 503 page.
//
// On activation the worker deletes the caches of the other versions of this app
// and no others.
//
// A press on a notification opens the url in its data, from a push payload or
// from device.NotificationOptions.URL. The worker focuses an open window of the
// app and asks its router to go there. If the page does not answer, the worker
// loads the address in that window. It opens a new window only when there is
// none. Only addresses of the worker's own origin are accepted, and a
// root-relative one is taken as a path under the worker's scope. Without a usable
// url, a press focuses the open window or opens the scope.
func ServiceWorkerJS(cfg ServerConfig) []byte {
	cfg = normalizeServerConfig(cfg)
	w := workerConfig{
		CachePrefix: cfg.CacheName + precacheMark,
		Shell:       cfg.Shell,
		Network:     make([]string, 0, len(cfg.Network)),
		Files:       workerFiles(cfg),
	}
	for _, prefix := range cfg.Network {
		if prefix != "" {
			w.Network = append(w.Network, prefix)
		}
	}
	w.CacheName = w.CachePrefix + cfg.BuildHash
	// A running worker reads its cache while the next one fills another, so any
	// change of the script must change the name, also under the same BuildHash.
	content, _ := json.Marshal(w) // strings and booleans always encode
	sum := sha256.Sum256(append(content, workerStoreJS+workerPushJS...))
	w.CacheName += "-" + hex.EncodeToString(sum[:6])
	content, _ = json.Marshal(w)

	var buf bytes.Buffer
	buf.WriteString("// GoWebFrameWerks Service Worker (zero-eval, deterministic)\n")
	buf.WriteString("const FW_SW_CONFIG = ")
	buf.Write(content)
	buf.WriteString(";\n\n")
	buf.WriteString(workerStoreJS)
	buf.WriteString(workerPushJS)
	return buf.Bytes()
}
