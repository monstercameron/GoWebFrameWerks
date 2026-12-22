package devserver

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/andybalholm/brotli"
)

// issue204Doc is a prerendered page, the kind a site serves precompressed.
var issue204Doc = `<!doctype html><html><head><title>Home</title></head><body><h1>Hello</h1>` +
	strings.Repeat("<p>Prerendered paragraph, repeated so the compressed body is genuinely compressed.</p>", 40) +
	`</body></html>`

const issue204Tags = `<meta name="fw-dev" content="1"><meta name="fw-dev-session" content="tok"><meta name="fw-dev-state-snapshot" content="0">`

func issue204Gzip(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func issue204Brotli(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	bw := brotli.NewWriter(&buf)
	if _, err := bw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := bw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// issue204Front runs the dev proxy in front of upstream and returns its URL.
func issue204Front(t *testing.T, upstream http.HandlerFunc) string {
	t.Helper()
	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	front := httptest.NewServer(newAppProxyHandler(func() string { return up.URL }, nil, "", "", "", "tok", "localhost", false, false, ""))
	t.Cleanup(front.Close)
	return front.URL
}

// issue204Fetch sends one request through the proxy without the client
// decoding anything, so the bytes the browser would see are the bytes checked.
func issue204Fetch(t *testing.T, base, method, path string, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	t.Cleanup(client.CloseIdleConnections)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

// TestDevProxyInjectsIntoCompressedDocument covers issue #204: an upstream that
// serves a precompressed page, whether or not it was asked for identity, must
// reach the browser decodable, with the dev tags inside the head.
func TestDevProxyInjectsIntoCompressedDocument(t *testing.T) {
	tests := []struct {
		name       string
		upstream   func(t *testing.T, w http.ResponseWriter, r *http.Request)
		wantAE     string // what the upstream should have been asked for
		wantEncode string // Content-Encoding the browser should see
	}{
		{
			name: "gzip ignores identity",
			upstream: func(t *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("ETag", `"v1"`)
				w.Header().Set("Content-Length", strconv.Itoa(len(issue204Gzip(t, issue204Doc))))
				_, _ = w.Write(issue204Gzip(t, issue204Doc))
			},
			wantAE: "identity",
		},
		{
			name: "br ignores identity",
			upstream: func(t *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Content-Encoding", "br")
				w.Header().Set("ETag", `"v1"`)
				_, _ = w.Write(issue204Brotli(t, issue204Doc))
			},
			wantAE: "identity",
		},
		{
			name: "identity upstream",
			upstream: func(t *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("ETag", `"v1"`)
				_, _ = io.WriteString(w, issue204Doc)
			},
			wantAE: "identity",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotAE string
			base := issue204Front(t, func(w http.ResponseWriter, r *http.Request) {
				gotAE = r.Header.Get("Accept-Encoding")
				tc.upstream(t, w, r)
			})
			resp, body := issue204Fetch(t, base, http.MethodGet, "/", map[string]string{
				"Accept":          "text/html",
				"Accept-Encoding": "gzip, br",
			})
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status got %d, want 200", resp.StatusCode)
			}
			if gotAE != tc.wantAE {
				t.Errorf("upstream Accept-Encoding got %q, want %q", gotAE, tc.wantAE)
			}
			if ce := resp.Header.Get("Content-Encoding"); ce != "" {
				t.Errorf("Content-Encoding got %q, want none (body is decoded)", ce)
			}
			want := strings.Replace(issue204Doc, "</head>", issue204Tags+"</head>", 1)
			if string(body) != want {
				t.Fatalf("body got %q, want %q", body, want)
			}
			if cl := resp.Header.Get("Content-Length"); cl != "" && cl != strconv.Itoa(len(body)) {
				t.Errorf("Content-Length got %s, want %d or absent", cl, len(body))
			}
			if etag := resp.Header.Get("ETag"); etag != "" {
				t.Errorf("ETag got %q, want none for a rewritten body", etag)
			}
			if !strings.Contains(resp.Header.Get("Vary"), "Accept-Encoding") {
				t.Errorf("Vary got %q, want Accept-Encoding", resp.Header.Get("Vary"))
			}
		})
	}
}

// TestDevProxyLeavesUndecodableEncodingAlone checks that a document in a coding
// the dev proxy cannot read is passed through byte for byte, not injected into.
func TestDevProxyLeavesUndecodableEncodingAlone(t *testing.T) {
	raw := []byte("opaque-zstd-frame-bytes")
	base := issue204Front(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Encoding", "zstd")
		_, _ = w.Write(raw)
	})
	resp, body := issue204Fetch(t, base, http.MethodGet, "/", map[string]string{"Accept": "text/html"})
	if string(body) != string(raw) {
		t.Errorf("body got %q, want the upstream bytes unchanged", body)
	}
	if ce := resp.Header.Get("Content-Encoding"); ce != "zstd" {
		t.Errorf("Content-Encoding got %q, want zstd", ce)
	}
	if strings.Contains(string(body), "fw-dev") {
		t.Error("dev tags were injected into an undecodable body")
	}
}

// TestDevProxyCorruptGzipIsBadGateway checks that a document whose gzip header
// is invalid answers 502 without the dropped-upstream retry path.
func TestDevProxyCorruptGzipIsBadGateway(t *testing.T) {
	base := issue204Front(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = io.WriteString(w, "not gzip at all")
	})
	resp, _ := issue204Fetch(t, base, http.MethodGet, "/", map[string]string{"Accept": "text/html"})
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status got %d, want 502", resp.StatusCode)
	}
}

// TestDevProxyResponseKinds checks the responses that have no whole document to
// rewrite: HEAD, 204, 304 and a 206 range keep their semantics.
func TestDevProxyResponseKinds(t *testing.T) {
	t.Run("head", func(t *testing.T) {
		base := issue204Front(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Content-Length", "20")
			if r.Method == http.MethodGet {
				_, _ = w.Write(issue204Gzip(t, issue204Doc))
			}
		})
		resp, body := issue204Fetch(t, base, http.MethodHead, "/", map[string]string{"Accept": "text/html"})
		if len(body) != 0 {
			t.Errorf("HEAD body got %d bytes, want 0", len(body))
		}
		if cl := resp.Header.Get("Content-Length"); cl != "" {
			t.Errorf("Content-Length got %s, want absent (the GET body changes)", cl)
		}
		if ce := resp.Header.Get("Content-Encoding"); ce != "" {
			t.Errorf("Content-Encoding got %q, want none", ce)
		}
	})
	t.Run("no content", func(t *testing.T) {
		base := issue204Front(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNoContent)
		})
		resp, body := issue204Fetch(t, base, http.MethodGet, "/", map[string]string{"Accept": "text/html"})
		if resp.StatusCode != http.StatusNoContent || len(body) != 0 {
			t.Errorf("got %d with %d body bytes, want an empty 204", resp.StatusCode, len(body))
		}
	})
	t.Run("not modified", func(t *testing.T) {
		base := issue204Front(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("ETag", `"v1"`)
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_, _ = io.WriteString(w, issue204Doc)
		})
		resp, body := issue204Fetch(t, base, http.MethodGet, "/", map[string]string{
			"Accept":        "text/html",
			"If-None-Match": `"v1"`,
		})
		if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
			t.Errorf("got %d with %d body bytes, want an empty 304", resp.StatusCode, len(body))
		}
		if etag := resp.Header.Get("ETag"); etag != `"v1"` {
			t.Errorf("ETag got %q, want the validator kept on 304", etag)
		}
	})
	t.Run("range", func(t *testing.T) {
		base := issue204Front(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Range", "bytes 0-9/"+strconv.Itoa(len(issue204Doc)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, issue204Doc[:10])
		})
		resp, body := issue204Fetch(t, base, http.MethodGet, "/", map[string]string{
			"Accept": "text/html",
			"Range":  "bytes=0-9",
		})
		if resp.StatusCode != http.StatusPartialContent {
			t.Errorf("status got %d, want 206", resp.StatusCode)
		}
		if string(body) != issue204Doc[:10] {
			t.Errorf("range body got %q, want %q (an inserted tag would shift the range)", body, issue204Doc[:10])
		}
	})
}

// TestDevHTMLInjectorStreams checks that the dev tags go in as soon as the head
// closes, while the rest of the document is still being produced upstream.
func TestDevHTMLInjectorStreams(t *testing.T) {
	pr, pw := io.Pipe()
	release := make(chan struct{})
	go func() {
		_, _ = pw.Write([]byte(`<html><head></head><body>first`))
		<-release
		_, _ = pw.Write([]byte(` second</body></html>`))
		_ = pw.Close()
	}()
	in := newDevHTMLInjector(pr, pr, issue204Tags)
	buf := make([]byte, 4096)
	n, err := in.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	// The first read returns before the upstream writes its second part, so
	// the document is not held until the end.
	if got, want := string(buf[:n]), `<html><head>`+issue204Tags+`</head><body>first`; got != want {
		t.Fatalf("first read got %q, want %q", got, want)
	}
	close(release)
	rest, err := io.ReadAll(in)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(rest), ` second</body></html>`; got != want {
		t.Errorf("rest got %q, want %q", got, want)
	}
}

// TestDevHTMLInjectorMatchesInsertIntoHead checks that streaming insertion gives
// the same bytes as insertIntoHead, however the upstream splits the document.
func TestDevHTMLInjectorMatchesInsertIntoHead(t *testing.T) {
	long := "<html><head>" + strings.Repeat("x", devHTMLHoldLimit+1000) + "</body></html>"
	tests := []struct {
		name string
		doc  string
	}{
		{name: "normal", doc: issue204Doc},
		{name: "upper case", doc: "<HTML><HEAD><TITLE>x</TITLE></HEAD><BODY></BODY></HTML>"},
		{name: "bare head tag", doc: "<html><head><title>x</title><body>no close</body>"},
		{name: "no head at all", doc: "<p>fragment</p>"},
		{name: "empty", doc: ""},
		{name: "head past the hold limit", doc: long},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			want := string(insertIntoHead([]byte(tc.doc), issue204Tags))
			readers := map[string]io.Reader{
				"whole":    strings.NewReader(tc.doc),
				"one byte": iotest.OneByteReader(strings.NewReader(tc.doc)),
			}
			for mode, src := range readers {
				got, err := io.ReadAll(newDevHTMLInjector(src, io.NopCloser(strings.NewReader("")), issue204Tags))
				if err != nil {
					t.Fatalf("%s: %v", mode, err)
				}
				if string(got) != want {
					t.Errorf("%s: got %d bytes, want %d", mode, len(got), len(want))
				}
			}
		})
	}
}

// TestDevProxyNoSessionPassesThrough checks that a preview listener with no
// dev session passes HTML through, decoded or not, with no injection.
func TestDevProxyNoSessionPassesThrough(t *testing.T) {
	gz := issue204Gzip(t, issue204Doc)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(gz)
	}))
	t.Cleanup(up.Close)
	front := httptest.NewServer(newAppProxyHandler(func() string { return up.URL }, nil, "", "", "", "", "localhost", false, false, ""))
	t.Cleanup(front.Close)
	resp, body := issue204Fetch(t, front.URL, http.MethodGet, "/", map[string]string{"Accept": "text/html", "Accept-Encoding": "gzip"})
	if resp.Header.Get("Content-Encoding") != "gzip" || !bytes.Equal(body, gz) {
		t.Errorf("without a session the upstream body must pass through unchanged")
	}
}
