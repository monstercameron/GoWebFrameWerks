//go:build !js || !wasm

package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

var publicModTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// publicCacheFS is the public tree the cache tests serve. The font and the text
// file have a modification time, so Last-Modified and If-Modified-Since apply.
func publicCacheFS(text string) fstest.MapFS {
	return fstest.MapFS{
		"fonts/x.woff2": {Data: []byte("0123456789abcdef"), ModTime: publicModTime},
		"notes.txt":     {Data: []byte(strings.Repeat(text, 40)), ModTime: publicModTime},
	}
}

// publicCacheHandler serves the tree through the app handler with the given options.
func publicCacheHandler(t *testing.T, fsys fstest.MapFS, opts ...HandlerOption) http.Handler {
	t.Helper()
	mux := router.New()
	mux.HandleIndex(func(context.Context, *router.Context) h.Node { return h.Div(h.T("page")) })
	return New(mux).Handler(append([]HandlerOption{WithPublicFiles(fsys)}, opts...)...)
}

func publicGet(t *testing.T, hnd http.Handler, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, req)
	return rec
}

// publicETag returns the ETag the handler gives path with no conditional headers.
func publicETag(t *testing.T, hnd http.Handler, path string) string {
	t.Helper()
	rec := publicGet(t, hnd, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", path, rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("GET %s has no ETag", path)
	}
	return etag
}

func TestPublicFilesDefaultCacheAndETag(t *testing.T) {
	hnd := publicCacheHandler(t, publicCacheFS("a"))
	rec := publicGet(t, hnd, http.MethodGet, "/fonts/x.woff2", nil)
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=0, must-revalidate" {
		t.Errorf("default Cache-Control = %q, want the unchanged revalidation policy", got)
	}
	etag := rec.Header().Get("ETag")
	if len(etag) < 4 || etag[0] != '"' || strings.HasPrefix(etag, "W/") {
		t.Errorf("ETag = %q, want a strong quoted tag", etag)
	}
	if got := rec.Header().Get("Last-Modified"); got != publicModTime.Format(http.TimeFormat) {
		t.Errorf("Last-Modified = %q, want %q", got, publicModTime.Format(http.TimeFormat))
	}
}

// TestPublicFilesConditionalRequests covers If-None-Match, If-Modified-Since,
// HEAD and Range, on a single representation.
func TestPublicFilesConditionalRequests(t *testing.T) {
	hnd := publicCacheHandler(t, publicCacheFS("a"))
	etag := publicETag(t, hnd, "/fonts/x.woff2")
	weak := "W/" + etag
	for _, tc := range []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"matching If-None-Match gives 304", map[string]string{"If-None-Match": etag}, http.StatusNotModified},
		{"weak If-None-Match matches", map[string]string{"If-None-Match": weak}, http.StatusNotModified},
		{"a list with a match gives 304", map[string]string{"If-None-Match": `"nope", ` + etag}, http.StatusNotModified},
		{"star gives 304", map[string]string{"If-None-Match": "*"}, http.StatusNotModified},
		{"stale If-None-Match gives 200", map[string]string{"If-None-Match": `"0000"`}, http.StatusOK},
		{"If-Modified-Since at the file time gives 304", map[string]string{"If-Modified-Since": publicModTime.Format(http.TimeFormat)}, http.StatusNotModified},
		{"If-Modified-Since before the file time gives 200", map[string]string{"If-Modified-Since": publicModTime.Add(-time.Hour).Format(http.TimeFormat)}, http.StatusOK},
		{"If-None-Match wins over If-Modified-Since", map[string]string{"If-None-Match": `"0000"`, "If-Modified-Since": publicModTime.Format(http.TimeFormat)}, http.StatusOK},
		{"Range gives 206", map[string]string{"Range": "bytes=0-3"}, http.StatusPartialContent},
		{"If-Range with the tag keeps the range", map[string]string{"Range": "bytes=0-3", "If-Range": etag}, http.StatusPartialContent},
		{"If-Range with a stale tag sends all of it", map[string]string{"Range": "bytes=0-3", "If-Range": `"0000"`}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := publicGet(t, hnd, http.MethodGet, "/fonts/x.woff2", tc.headers)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if tc.want == http.StatusNotModified && rec.Body.Len() != 0 {
				t.Errorf("304 has a body of %d bytes", rec.Body.Len())
			}
			if tc.want == http.StatusPartialContent && rec.Body.String() != "0123" {
				t.Errorf("range body = %q, want 0123", rec.Body.String())
			}
			if tc.want == http.StatusNotModified && rec.Header().Get("ETag") != etag {
				t.Errorf("304 ETag = %q, want %q", rec.Header().Get("ETag"), etag)
			}
		})
	}
}

func TestPublicFilesHEAD(t *testing.T) {
	hnd := publicCacheHandler(t, publicCacheFS("a"))
	etag := publicETag(t, hnd, "/fonts/x.woff2")
	rec := publicGet(t, hnd, http.MethodHead, "/fonts/x.woff2", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d with %d body bytes, want 200 and no body", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("ETag") != etag {
		t.Errorf("HEAD ETag = %q, want %q", rec.Header().Get("ETag"), etag)
	}
	rec = publicGet(t, hnd, http.MethodHead, "/fonts/x.woff2", map[string]string{"If-None-Match": etag})
	if rec.Code != http.StatusNotModified {
		t.Errorf("HEAD with a match = %d, want 304", rec.Code)
	}
}

// TestPublicFilesETagPerCoding checks that the gzip representation has its own
// tag, that its conditional request still gets a 304, and that the identity
// tag still matches a gzip client's request for the same decoded content.
func TestPublicFilesETagPerCoding(t *testing.T) {
	hnd := NewGzipMiddleware(1)(publicCacheHandler(t, publicCacheFS("compress me ")))
	identity := publicETag(t, hnd, "/notes.txt")
	gz := publicGet(t, hnd, http.MethodGet, "/notes.txt", map[string]string{"Accept-Encoding": "gzip"})
	if gz.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", gz.Header().Get("Content-Encoding"))
	}
	gzTag := gz.Header().Get("ETag")
	if gzTag == identity || !strings.HasSuffix(gzTag, `-gzip"`) {
		t.Errorf("gzip ETag = %q, identity = %q, want a distinct -gzip tag", gzTag, identity)
	}
	rec := publicGet(t, hnd, http.MethodGet, "/notes.txt", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": gzTag})
	if rec.Code != http.StatusNotModified {
		t.Errorf("gzip conditional = %d, want 304", rec.Code)
	}
	rec = publicGet(t, hnd, http.MethodGet, "/notes.txt", map[string]string{"If-None-Match": gzTag})
	if rec.Code != http.StatusNotModified {
		t.Errorf("identity request with the gzip tag = %d, want 304 (same decoded content)", rec.Code)
	}
}

// TestPublicFilesETagChangesWithContent checks that a changed file gets a new tag.
func TestPublicFilesETagChangesWithContent(t *testing.T) {
	a := publicETag(t, publicCacheHandler(t, publicCacheFS("a")), "/notes.txt")
	b := publicETag(t, publicCacheHandler(t, publicCacheFS("b")), "/notes.txt")
	if a == b {
		t.Errorf("ETag did not change with the content: %q", a)
	}
}

// TestPublicCachePolicy checks the PublicCache option: the policy sets the
// header per path, an empty answer keeps the default, and the policy does not
// change the conditional behaviour.
func TestPublicCachePolicy(t *testing.T) {
	policy := func(p string) string {
		if strings.HasPrefix(p, "/fonts/") {
			return "public, max-age=604800, stale-while-revalidate=86400"
		}
		return ""
	}
	hnd := publicCacheHandler(t, publicCacheFS("a"), PublicCache(policy))
	rec := publicGet(t, hnd, http.MethodGet, "/fonts/x.woff2", nil)
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=604800, stale-while-revalidate=86400" {
		t.Errorf("font Cache-Control = %q", got)
	}
	rec = publicGet(t, hnd, http.MethodGet, "/notes.txt", nil)
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=0, must-revalidate" {
		t.Errorf("notes Cache-Control = %q, want the default", got)
	}
	etag := rec.Header().Get("ETag")
	rec = publicGet(t, hnd, http.MethodGet, "/notes.txt", map[string]string{"If-None-Match": etag})
	if rec.Code != http.StatusNotModified {
		t.Errorf("conditional with a policy = %d, want 304", rec.Code)
	}
}

// TestPublicFilesRevalidateOverHTTP runs a real round trip: the client stores
// the tag, and the second request is a 304 with no body.
func TestPublicFilesRevalidateOverHTTP(t *testing.T) {
	mux := router.New()
	mux.HandleIndex(func(context.Context, *router.Context) h.Node { return h.Div(h.T("page")) })
	srv := httptest.NewServer(New(mux).Handler(WithPublicFiles(publicCacheFS("a")), PublicCache(func(string) string { return "" })))
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/fonts/x.woff2")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	etag := resp.Header.Get("ETag")
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/fonts/x.woff2", nil)
	req.Header.Set("If-None-Match", etag)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	body, _ := io.ReadAll(resp2.Body)
	if resp2.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Errorf("revalidation over HTTP = %d with %d bytes, want 304 and none", resp2.StatusCode, len(body))
	}
}
