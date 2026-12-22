//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

var errCompressClientGone = errors.New("client gone")

// compressGunzip returns the decoded body of a gzip stream, failing the test on
// a malformed one.
func compressGunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return string(out)
}

// compressBigHTML is a document body large enough to pass the size threshold.
func compressBigHTML() string {
	return "<!DOCTYPE html><html><body>" + strings.Repeat("<p>compressible document text</p>", 200) + "</body></html>"
}

func TestCompressResponsesRepresentation(t *testing.T) {
	big := compressBigHTML()
	type tc struct {
		name    string
		method  string
		path    string
		accept  []string
		status  int
		body    string
		setup   func(h http.Header)
		wantEnc string
		wantVar bool
		wantTag string
	}
	cases := []tc{
		{name: "buffered_html_gzip", accept: []string{"gzip"}, body: big, wantEnc: "gzip", wantVar: true},
		{name: "json_gzip", accept: []string{"gzip, deflate"}, body: strings.Repeat(`{"k":"v"},`, 100), setup: func(h http.Header) {
			h.Set("Content-Type", "application/json")
		}, wantEnc: "gzip", wantVar: true},
		{name: "small_body_identity", accept: []string{"gzip"}, body: "tiny", wantVar: true},
		{name: "q0_declines", accept: []string{"gzip;q=0"}, body: big, wantVar: true},
		{name: "identity_q0_allows_gzip", accept: []string{"identity;q=0, gzip"}, body: big, wantEnc: "gzip", wantVar: true},
		{name: "wildcard_allows", accept: []string{"*"}, body: big, wantEnc: "gzip", wantVar: true},
		{name: "identity_preferred_declines", accept: []string{"gzip;q=0.5, identity;q=1"}, body: big, wantVar: true},
		{name: "later_q0_overrides", accept: []string{"gzip;q=1", "gzip;q=0"}, body: big, wantVar: true},
		{name: "no_accept_encoding", body: big, wantVar: true},
		{name: "br_only_declines", accept: []string{"br"}, body: big, wantVar: true},
		{name: "head_identity", method: http.MethodHead, accept: []string{"gzip"}, body: big, wantVar: true},
		{name: "range_identity", accept: []string{"gzip"}, status: http.StatusPartialContent, body: big, setup: func(h http.Header) {
			h.Set("Content-Range", "bytes 0-9/"+fmt.Sprint(len(big)))
		}, wantVar: true},
		{name: "not_modified_identity", accept: []string{"gzip"}, status: http.StatusNotModified, body: "", wantVar: true},
		{name: "no_content_identity", accept: []string{"gzip"}, status: http.StatusNoContent, body: "", wantVar: true},
		{name: "already_encoded_kept", accept: []string{"gzip"}, body: big, setup: func(h http.Header) {
			h.Set("Content-Encoding", "br")
		}, wantEnc: "br", wantVar: true},
		{name: "image_identity", accept: []string{"gzip"}, body: big, setup: func(h http.Header) {
			h.Set("Content-Type", "image/png")
		}, wantVar: true},
		{name: "svg_gzip", accept: []string{"gzip"}, body: big, setup: func(h http.Header) {
			h.Set("Content-Type", "image/svg+xml")
		}, wantEnc: "gzip", wantVar: true},
		{name: "event_stream_identity", accept: []string{"gzip"}, body: "data: 1\n\n", setup: func(h http.Header) {
			h.Set("Content-Type", "text/event-stream")
		}, wantVar: true},
		{name: "set_cookie_identity", accept: []string{"gzip"}, body: big, setup: func(h http.Header) {
			h.Add("Set-Cookie", "sid=1; Path=/")
		}, wantVar: true},
		{name: "no_transform_identity", accept: []string{"gzip"}, body: big, setup: func(h http.Header) {
			h.Set("Cache-Control", "public, no-transform")
		}, wantVar: true},
		{name: "strong_etag_gets_coding_tag", accept: []string{"gzip"}, body: big, setup: func(h http.Header) {
			h.Set("ETag", `"v1"`)
		}, wantEnc: "gzip", wantVar: true, wantTag: `"v1-gzip"`},
		{name: "weak_etag_unchanged", accept: []string{"gzip"}, body: big, setup: func(h http.Header) {
			h.Set("ETag", `W/"v1"`)
		}, wantEnc: "gzip", wantVar: true, wantTag: `W/"v1"`},
		{name: "fw_prefix_untouched", accept: []string{"gzip"}, path: "/_fw/rpc/x", body: big, wantVar: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			path := tc.path
			if path == "" {
				path = "/page"
			}
			status := tc.status
			if status == 0 {
				status = http.StatusOK
			}
			hnd := compressResponses(gzip.DefaultCompression)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.setup != nil {
					tc.setup(w.Header())
				}
				if tc.setup == nil || w.Header().Get("Content-Type") == "" {
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
				}
				w.WriteHeader(status)
				if tc.body != "" {
					_, _ = io.WriteString(w, tc.body)
				}
			}))
			req := httptest.NewRequest(method, path, nil)
			for _, v := range tc.accept {
				req.Header.Add("Accept-Encoding", v)
			}
			if tc.name == "range_identity" {
				req.Header.Set("Range", "bytes=0-9")
			}
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, req)

			if rec.Code != status {
				t.Fatalf("status got %d, want %d", rec.Code, status)
			}
			if got := rec.Header().Get("Content-Encoding"); got != tc.wantEnc {
				t.Fatalf("Content-Encoding got %q, want %q", got, tc.wantEnc)
			}
			hasVary := false
			for _, v := range rec.Header().Values("Vary") {
				if strings.Contains(strings.ToLower(v), "accept-encoding") {
					hasVary = true
				}
			}
			if hasVary != tc.wantVar {
				t.Fatalf("Vary Accept-Encoding present=%v, want %v", hasVary, tc.wantVar)
			}
			if tc.wantTag != "" {
				if got := rec.Header().Get("ETag"); got != tc.wantTag {
					t.Fatalf("ETag got %q, want %q", got, tc.wantTag)
				}
			}
			switch {
			case tc.wantEnc == "gzip" && method == http.MethodGet && tc.status == 0:
				if rec.Header().Get("Content-Length") != "" {
					t.Fatalf("compressed response kept Content-Length")
				}
				if got := compressGunzip(t, rec.Body.Bytes()); got != tc.body {
					t.Fatalf("decoded body mismatch: got %d bytes, want %d", len(got), len(tc.body))
				}
			default:
				if rec.Body.String() != tc.body && method != http.MethodHead {
					t.Fatalf("identity body mismatch: got %d bytes, want %d", rec.Body.Len(), len(tc.body))
				}
			}
		})
	}
}

func TestCompressResponsesContentLengthOnIdentity(t *testing.T) {
	hnd := compressResponses(gzip.DefaultCompression)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Length", "4")
		_, _ = io.WriteString(w, "tiny")
	}))
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, req)
	if got := rec.Header().Get("Content-Length"); got != "4" {
		t.Fatalf("identity Content-Length got %q, want 4", got)
	}
	if rec.Body.String() != "tiny" {
		t.Fatalf("body got %q, want tiny", rec.Body.String())
	}
}

func TestCompressWriterFlushStartsStream(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	cw := newCompressWriter(rec, req, gzip.DefaultCompression)
	cw.Header().Set("Content-Type", "text/html; charset=utf-8")
	cw.WriteHeader(http.StatusOK)

	// The first chunk is smaller than the size threshold. A flush still starts
	// compression, and the chunk must be readable before the response ends.
	first := "<html><body>first suspense shell"
	if _, err := io.WriteString(cw, first); err != nil {
		t.Fatalf("write: %v", err)
	}
	cw.Flush()
	if !rec.Flushed {
		t.Fatalf("Flush did not reach the recorder")
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding after flush got %q, want gzip", got)
	}
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip header after flush: %v", err)
	}
	partial, err := io.ReadAll(zr)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("partial read err got %v, want unexpected EOF", err)
	}
	if string(partial) != first {
		t.Fatalf("flushed chunk got %q, want %q", partial, first)
	}

	second := strings.Repeat("<p>later chunk</p>", 40)
	_, _ = io.WriteString(cw, second)
	cw.close()
	if got := compressGunzip(t, rec.Body.Bytes()); got != first+second {
		t.Fatalf("full stream mismatch: got %d bytes, want %d", len(got), len(first)+len(second))
	}
}

func TestCompressWriterEventStreamNotBuffered(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/events", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	cw := newCompressWriter(rec, req, gzip.DefaultCompression)
	cw.Header().Set("Content-Type", "text/event-stream")
	cw.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(cw, "data: 1\n\n")
	cw.Flush()
	if got := rec.Body.String(); got != "data: 1\n\n" {
		t.Fatalf("event delivered as %q, want the raw event at once", got)
	}
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("event stream was encoded")
	}
	cw.close()
}

func TestCompressWriterUnwrapAndResponseController(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	cw := newCompressWriter(rec, req, gzip.DefaultCompression)
	if cw.Unwrap() != http.ResponseWriter(rec) {
		t.Fatalf("Unwrap did not return the underlying writer")
	}
	if err := http.NewResponseController(cw).Flush(); err != nil {
		t.Fatalf("ResponseController.Flush: %v", err)
	}
	if !rec.Flushed {
		t.Fatalf("ResponseController flush did not reach the recorder")
	}
	cw.close()
}

// compressBufWriter keeps every byte and status it is given. It is used where
// httptest.ResponseRecorder would fold a 1xx into the final status.
type compressBufWriter struct {
	h    http.Header
	code []int
	body bytes.Buffer
}

func (b *compressBufWriter) Header() http.Header { return b.h }

func (b *compressBufWriter) WriteHeader(code int) { b.code = append(b.code, code) }

func (b *compressBufWriter) Write(p []byte) (int, error) { return b.body.Write(p) }

func TestCompressWriterInformationalPassesThrough(t *testing.T) {
	bw := &compressBufWriter{h: make(http.Header)}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	cw := newCompressWriter(bw, req, gzip.DefaultCompression)
	cw.Header().Set("Content-Type", "text/html")
	cw.WriteHeader(http.StatusEarlyHints)
	cw.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(cw, compressBigHTML())
	cw.close()
	if len(bw.code) != 2 || bw.code[0] != http.StatusEarlyHints || bw.code[1] != http.StatusOK {
		t.Fatalf("status sequence got %v, want [103 200]", bw.code)
	}
	if bw.h.Get("Content-Encoding") != "gzip" {
		t.Fatalf("response after 1xx was not compressed")
	}
	if got := compressGunzip(t, bw.body.Bytes()); got != compressBigHTML() {
		t.Fatalf("body after 1xx mismatch")
	}
}

type compressFailingWriter struct {
	h     http.Header
	code  int
	n     int
	limit int
}

func (f *compressFailingWriter) Header() http.Header { return f.h }

func (f *compressFailingWriter) WriteHeader(code int) { f.code = code }

func (f *compressFailingWriter) Write(p []byte) (int, error) {
	if f.n >= f.limit {
		return 0, errCompressClientGone
	}
	f.n += len(p)
	return len(p), nil
}

func TestCompressWriterClientDisconnect(t *testing.T) {
	fw := &compressFailingWriter{h: make(http.Header), limit: 64}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	cw := newCompressWriter(fw, req, gzip.DefaultCompression)
	cw.Header().Set("Content-Type", "text/html")
	var got error
	chunk := strings.Repeat("streamed text ", 16)
	for i := 0; i < 1000 && got == nil; i++ {
		_, got = io.WriteString(cw, chunk)
		if got == nil {
			cw.Flush()
		}
	}
	if !errors.Is(got, errCompressClientGone) {
		t.Fatalf("write error got %v, want the client's error", got)
	}
	cw.close()
}

func TestCompressWriterConcurrentPooled(t *testing.T) {
	body := compressBigHTML()
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hnd := compressResponses(gzip.BestSpeed)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = io.WriteString(w, body)
			}))
			req := httptest.NewRequest(http.MethodGet, "/p", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, req)
			zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
			if err != nil {
				errs <- err
				return
			}
			out, err := io.ReadAll(zr)
			if err != nil || string(out) != body {
				errs <- fmt.Errorf("pooled round trip: err=%v len=%d", err, len(out))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestNormalizeGzipLevel(t *testing.T) {
	for _, tc := range []struct{ in, want int }{
		{-3, -1}, {-2, -2}, {-1, -1}, {0, 0}, {1, 1}, {9, 9}, {10, -1},
	} {
		if got := normalizeGzipLevel(tc.in); got != tc.want {
			t.Errorf("normalizeGzipLevel(%d) got %d, want %d", tc.in, got, tc.want)
		}
	}
}

// compressTestApp serves one document with a body large enough to compress.
func compressTestApp(opts ...HandlerOption) http.Handler {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(h.ID("doc"), h.T(strings.Repeat("document text ", 120)))
	})
	return New(mux).Handler(opts...)
}

func TestHandlerCompressesSSRDocuments(t *testing.T) {
	for _, mode := range []struct {
		name string
		opt  HandlerOption
	}{
		{"buffered", WithSSRMode(SSRBuffered)},
		{"streamed", WithSSRMode(SSRStream)},
	} {
		t.Run(mode.name, func(t *testing.T) {
			hnd := compressTestApp(mode.opt)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, req)
			if rec.Header().Get("Content-Encoding") != "gzip" {
				t.Fatalf("document Content-Encoding got %q, want gzip", rec.Header().Get("Content-Encoding"))
			}
			doc := compressGunzip(t, rec.Body.Bytes())
			if !strings.Contains(doc, "<!DOCTYPE html") || !strings.Contains(doc, "document text") {
				t.Fatalf("decoded document is not the SSR page")
			}

			plain := httptest.NewRequest(http.MethodGet, "/", nil)
			plainRec := httptest.NewRecorder()
			hnd.ServeHTTP(plainRec, plain)
			if plainRec.Header().Get("Content-Encoding") != "" {
				t.Fatalf("identity client got Content-Encoding %q", plainRec.Header().Get("Content-Encoding"))
			}
			if !strings.Contains(plainRec.Body.String(), "document text") {
				t.Fatalf("identity client did not get the document")
			}
		})
	}
}

func TestHandlerCompressionOptions(t *testing.T) {
	gzipReq := func(method string) *http.Request {
		req := httptest.NewRequest(method, "/", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		return req
	}
	t.Run("head_is_identity", func(t *testing.T) {
		rec := httptest.NewRecorder()
		compressTestApp().ServeHTTP(rec, gzipReq(http.MethodHead))
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("HEAD Content-Encoding got %q, want none", rec.Header().Get("Content-Encoding"))
		}
	})
	t.Run("default_on", func(t *testing.T) {
		rec := httptest.NewRecorder()
		compressTestApp().ServeHTTP(rec, gzipReq(http.MethodGet))
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("default Content-Encoding got %q, want gzip", rec.Header().Get("Content-Encoding"))
		}
	})
	t.Run("without_compression", func(t *testing.T) {
		rec := httptest.NewRecorder()
		compressTestApp(WithoutCompression()).ServeHTTP(rec, gzipReq(http.MethodGet))
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("WithoutCompression Content-Encoding got %q, want none", rec.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(rec.Body.String(), "document text") {
			t.Fatalf("uncompressed body missing")
		}
	})
	t.Run("with_compression_level", func(t *testing.T) {
		rec := httptest.NewRecorder()
		compressTestApp(WithCompression(gzip.BestCompression)).ServeHTTP(rec, gzipReq(http.MethodGet))
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("WithCompression Content-Encoding got %q, want gzip", rec.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(compressGunzip(t, rec.Body.Bytes()), "document text") {
			t.Fatalf("decoded body missing")
		}
	})
	t.Run("last_option_wins", func(t *testing.T) {
		rec := httptest.NewRecorder()
		compressTestApp(WithoutCompression(), WithCompression(gzip.DefaultCompression)).ServeHTTP(rec, gzipReq(http.MethodGet))
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("WithCompression after WithoutCompression got %q, want gzip", rec.Header().Get("Content-Encoding"))
		}
	})
}

func TestHandlerPublicTextFiles(t *testing.T) {
	text := strings.Repeat("User-agent: *\nAllow: /\n", 60)
	svg := `<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat("<rect/>", 300) + `</svg>`
	gzBody := func(s string) []byte {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write([]byte(s))
		_ = zw.Close()
		return buf.Bytes()
	}
	fsys := fstest.MapFS{
		"robots.txt":     {Data: []byte(text)},
		"robots.txt.br":  {Data: []byte("BR-SIBLING")},
		"robots.txt.gz":  {Data: gzBody(text)},
		"favicon.svg":    {Data: []byte(svg)},
		"logo.png":       {Data: bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 1, 2, 3}, 300)},
		"data/feed.json": {Data: []byte(strings.Repeat(`{"n":1},`, 300))},
	}
	get := func(hnd http.Handler, path string, accept ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for _, v := range accept {
			req.Header.Add("Accept-Encoding", v)
		}
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		return rec
	}
	hnd := compressTestApp(WithPublicFiles(fsys))

	t.Run("gzip_sibling_served", func(t *testing.T) {
		rec := get(hnd, "/robots.txt", "gzip")
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("Content-Encoding got %q, want gzip", rec.Header().Get("Content-Encoding"))
		}
		if !bytes.Equal(rec.Body.Bytes(), fsys["robots.txt.gz"].Data) {
			t.Fatalf("body is not the gzip sibling")
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
			t.Fatalf("Content-Type got %q, want text/plain", got)
		}
		if etag := rec.Header().Get("ETag"); !strings.HasSuffix(etag, `-gzip"`) {
			t.Fatalf("ETag got %q, want a gzip-suffixed tag", etag)
		}
	})
	t.Run("br_preferred_on_tie", func(t *testing.T) {
		rec := get(hnd, "/robots.txt", "br, gzip")
		if rec.Header().Get("Content-Encoding") != "br" || rec.Body.String() != "BR-SIBLING" {
			t.Fatalf("got encoding %q body %q, want br sibling", rec.Header().Get("Content-Encoding"), rec.Body.String())
		}
	})
	t.Run("identity_copy_without_coding", func(t *testing.T) {
		rec := get(hnd, "/robots.txt", "identity")
		if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != text {
			t.Fatalf("identity client got encoding %q", rec.Header().Get("Content-Encoding"))
		}
		if strings.Contains(rec.Header().Get("ETag"), "-") {
			t.Fatalf("identity ETag got %q, want no coding suffix", rec.Header().Get("ETag"))
		}
	})
	t.Run("sibling_304_on_match", func(t *testing.T) {
		first := get(hnd, "/robots.txt", "gzip")
		req := httptest.NewRequest(http.MethodGet, "/robots.txt", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("If-None-Match", first.Header().Get("ETag"))
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotModified {
			t.Fatalf("status got %d, want 304", rec.Code)
		}
	})
	t.Run("range_is_identity", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/robots.txt", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("Range", "bytes=0-3")
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if rec.Code != http.StatusPartialContent || rec.Body.String() != "User" {
			t.Fatalf("range got %d %q, want 206 User", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("range response was encoded as %q", rec.Header().Get("Content-Encoding"))
		}
	})
	t.Run("text_without_sibling_compressed", func(t *testing.T) {
		rec := get(hnd, "/favicon.svg", "gzip")
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("svg Content-Encoding got %q, want gzip", rec.Header().Get("Content-Encoding"))
		}
		if compressGunzip(t, rec.Body.Bytes()) != svg {
			t.Fatalf("decoded svg mismatch")
		}
	})
	t.Run("json_nested_text_compressed", func(t *testing.T) {
		rec := get(hnd, "/data/feed.json", "gzip")
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("json Content-Encoding got %q, want gzip", rec.Header().Get("Content-Encoding"))
		}
	})
	t.Run("binary_identity", func(t *testing.T) {
		rec := get(hnd, "/logo.png", "gzip")
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("png Content-Encoding got %q, want none", rec.Header().Get("Content-Encoding"))
		}
	})
	t.Run("without_compression_serves_identity", func(t *testing.T) {
		off := compressTestApp(WithPublicFiles(fsys), WithoutCompression())
		rec := get(off, "/robots.txt", "gzip")
		if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != text {
			t.Fatalf("WithoutCompression sent encoding %q", rec.Header().Get("Content-Encoding"))
		}
	})
}

// compressCSPNonce returns the script nonce in a Content-Security-Policy header.
func compressCSPNonce(csp string) string {
	i := strings.Index(csp, "'nonce-")
	if i < 0 {
		return ""
	}
	rest := csp[i+len("'nonce-"):]
	if j := strings.IndexByte(rest, '\''); j >= 0 {
		return rest[:j]
	}
	return rest
}

func TestRouteCacheStoresIdentityAndServesCompressed(t *testing.T) {
	cache := NewRouteCache(RouteCacheConfig{})
	hnd := cache.Middleware(compressTestApp(WithSSRMode(SSRBuffered)))
	get := func(accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if accept != "" {
			req.Header.Set("Accept-Encoding", accept)
		}
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		return rec
	}

	miss := get("gzip")
	if miss.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("first request X-FW-Cache got %q, want MISS", miss.Header().Get("X-FW-Cache"))
	}
	if miss.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("MISS Content-Encoding got %q, want gzip", miss.Header().Get("Content-Encoding"))
	}
	missDoc := compressGunzip(t, miss.Body.Bytes())

	hit := get("gzip")
	if hit.Header().Get("X-FW-Cache") != "HIT" {
		t.Fatalf("second request X-FW-Cache got %q, want HIT (stats %+v)", hit.Header().Get("X-FW-Cache"), cache.Stats())
	}
	if hit.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("HIT Content-Encoding got %q, want gzip", hit.Header().Get("Content-Encoding"))
	}
	if hitDoc := compressGunzip(t, hit.Body.Bytes()); !strings.Contains(hitDoc, "document text") || !strings.Contains(missDoc, "document text") {
		t.Fatalf("compressed HIT or MISS document is missing its body")
	}
	// The cache replaces the nonce on every hit, so the response is not a copy
	// of the stored one.
	if n1, n2 := compressCSPNonce(miss.Header().Get("Content-Security-Policy")), compressCSPNonce(hit.Header().Get("Content-Security-Policy")); n1 == "" || n1 == n2 {
		t.Fatalf("CSP nonce on HIT got %q, MISS %q; want a fresh nonce on each response", n2, n1)
	}

	// Vary: Accept-Encoding keys one entry per encoding, so the first identity
	// request is a MISS of its own; the second one is served from that entry.
	if first := get(""); first.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("first identity X-FW-Cache got %q, want MISS", first.Header().Get("X-FW-Cache"))
	}
	ident := get("")
	if ident.Header().Get("X-FW-Cache") != "HIT" {
		t.Fatalf("identity client X-FW-Cache got %q, want HIT", ident.Header().Get("X-FW-Cache"))
	}
	if ident.Header().Get("Content-Encoding") != "" {
		t.Fatalf("identity HIT got Content-Encoding %q", ident.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(ident.Body.String(), "document text") {
		t.Fatalf("identity HIT body missing")
	}
	if st := cache.Stats(); st.Hits < 2 {
		t.Fatalf("cache hits got %d, want at least 2", st.Hits)
	}
}
