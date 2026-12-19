//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type bugfixNonSeekFS struct {
	files map[string]bugfixNonSeekFileSpec
}

type bugfixNonSeekFileSpec struct {
	data    []byte
	modTime time.Time
}

func (f *bugfixNonSeekFS) Open(name string) (fs.File, error) {
	spec, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return &bugfixNonSeekFile{
		name:    name,
		r:       bytes.NewReader(spec.data),
		size:    int64(len(spec.data)),
		modTime: spec.modTime,
	}, nil
}

type bugfixNonSeekFile struct {
	name    string
	r       *bytes.Reader
	size    int64
	modTime time.Time
}

func (f *bugfixNonSeekFile) Stat() (fs.FileInfo, error) {
	return countingFileInfo{name: f.name, size: f.size, modTime: f.modTime}, nil
}
func (f *bugfixNonSeekFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *bugfixNonSeekFile) Close() error               { return nil }

func bugfixGzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatalf("gzip write failed: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close failed: %v", err)
	}
	return buf.Bytes()
}

func bugfixFlateBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter failed: %v", err)
	}
	if _, err := fw.Write(raw); err != nil {
		t.Fatalf("flate write failed: %v", err)
	}
	if err := fw.Close(); err != nil {
		t.Fatalf("flate close failed: %v", err)
	}
	return buf.Bytes()
}

func TestBugfix_IfNoneMatchRFC9110(t *testing.T) {
	mod := time.Unix(1700000123, 0).UTC()
	nsFS := &bugfixNonSeekFS{
		files: map[string]bugfixNonSeekFileSpec{
			"app.js":   {data: []byte("console.log('v1')"), modTime: mod},
			"fresh.js": {data: []byte("console.log('fresh')"), modTime: mod},
		},
	}

	// Uncached first request with If-None-Match: * must return 304 (tests line 726 path).
	reqWildcardUncached := httptest.NewRequest(http.MethodGet, "/_fw/assets/fresh.js", nil)
	reqWildcardUncached.Header.Set("If-None-Match", "*")
	recWildcardUncached := httptest.NewRecorder()
	serveAsset(recWildcardUncached, reqWildcardUncached, nsFS, "fresh.js")
	if recWildcardUncached.Code != http.StatusNotModified {
		t.Fatalf("uncached If-None-Match: * status got %v, want %v", recWildcardUncached.Code, http.StatusNotModified)
	}

	// Prime ETag cache for app.js.
	primeRec := httptest.NewRecorder()
	serveAsset(primeRec, httptest.NewRequest(http.MethodGet, "/_fw/assets/app.js", nil), nsFS, "app.js")
	if primeRec.Code != http.StatusOK {
		t.Fatalf("prime GET status got %v, want %v", primeRec.Code, http.StatusOK)
	}
	etag := primeRec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected non-empty ETag")
	}

	tests := []struct {
		name       string
		method     string
		inmHeaders []string
		wantStatus int
	}{
		{name: "exact_strong_match", method: http.MethodGet, inmHeaders: []string{etag}, wantStatus: http.StatusNotModified},
		{name: "wildcard_star", method: http.MethodGet, inmHeaders: []string{"*"}, wantStatus: http.StatusNotModified},
		{name: "wildcard_star_ows", method: http.MethodHead, inmHeaders: []string{" \t*\t "}, wantStatus: http.StatusNotModified},
		{name: "weak_validator_matches_strong", method: http.MethodGet, inmHeaders: []string{"W/" + etag}, wantStatus: http.StatusNotModified},
		{name: "lowercase_w_rejected", method: http.MethodGet, inmHeaders: []string{"w/" + etag}, wantStatus: http.StatusOK},
		{name: "list_with_empty_elements_and_weak", method: http.MethodGet, inmHeaders: []string{`"other", , W/` + etag + `, "z"`}, wantStatus: http.StatusNotModified},
		{name: "multiple_header_lines_match", method: http.MethodGet, inmHeaders: []string{`"nope"`, etag}, wantStatus: http.StatusNotModified},
		{name: "multiple_header_lines_wildcard", method: http.MethodGet, inmHeaders: []string{`"nope"`, "*"}, wantStatus: http.StatusNotModified},
		{name: "substring_trailing_garbage_no_match", method: http.MethodGet, inmHeaders: []string{etag + "extra"}, wantStatus: http.StatusOK},
		{name: "substring_inside_other_tag_no_match", method: http.MethodGet, inmHeaders: []string{`"prefix` + etag + `suffix"`}, wantStatus: http.StatusOK},
		{name: "unquoted_opaque_no_match", method: http.MethodGet, inmHeaders: []string{strings.Trim(etag, `"`)}, wantStatus: http.StatusOK},
		{name: "different_encoding_suffix_no_match", method: http.MethodGet, inmHeaders: []string{strings.TrimSuffix(etag, `"`) + `-gz"`}, wantStatus: http.StatusOK},
		{name: "post_matching_returns_412", method: http.MethodPost, inmHeaders: []string{"*"}, wantStatus: http.StatusPreconditionFailed},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/_fw/assets/app.js", nil)
			for _, h := range tc.inmHeaders {
				req.Header.Add("If-None-Match", h)
			}
			rec := httptest.NewRecorder()
			serveAsset(rec, req, nsFS, "app.js")
			if rec.Code != tc.wantStatus {
				t.Errorf("status got %v, want %v (inm=%v, etag=%q)", rec.Code, tc.wantStatus, tc.inmHeaders, etag)
			}
		})
	}

	// Direct unit coverage for weak server ETag comparison per RFC 9110 §8.8.3.2.
	if !ifNoneMatchMatches([]string{`"abc"`}, `W/"abc"`) {
		t.Error("expected strong candidate to weakly match weak server ETag")
	}
	if !ifNoneMatchMatches([]string{`W/"abc"`}, `W/"abc"`) {
		t.Error("expected weak candidate to weakly match weak server ETag")
	}
	if ifNoneMatchMatches([]string{`"abc"`}, `invalid-etag`) {
		t.Error("expected malformed server ETag not to match non-wildcard header")
	}
}

func TestBugfix_NegotiateEncodingQValues(t *testing.T) {
	mfs := fstest.MapFS{
		"a.wasm":     {Data: []byte("raw")},
		"a.wasm.gz":  {Data: []byte("gz")},
		"a.wasm.br":  {Data: []byte("br")},
		"a.wasm.zst": {Data: []byte("zst")},
	}

	tests := []struct {
		name     string
		accept   string
		wantEnc  string
		wantPath string
	}{
		{name: "br_higher_q_beats_zstd", accept: "zstd;q=0.1, br;q=1.0", wantEnc: "br", wantPath: "a.wasm.br"},
		{name: "gzip_higher_q_beats_zstd_and_br", accept: "zstd;q=0.2, br;q=0.3, gzip;q=0.9", wantEnc: "gzip", wantPath: "a.wasm.gz"},
		{name: "equal_q_breaks_tie_by_server_order", accept: "gzip;q=0.5, br;q=0.5, zstd;q=0.5", wantEnc: "zstd", wantPath: "a.wasm.zst"},
		{name: "explicit_identity_higher_q_wins", accept: "gzip;q=0.5, identity;q=1.0", wantEnc: "", wantPath: "a.wasm"},
		{name: "explicit_identity_tie_prefers_compressed", accept: "gzip;q=1.0, identity;q=1.0", wantEnc: "gzip", wantPath: "a.wasm.gz"},
		{name: "wildcard_lower_than_explicit_gzip", accept: "*;q=0.5, gzip;q=0.8", wantEnc: "gzip", wantPath: "a.wasm.gz"},
		{name: "wildcard_higher_than_explicit_zstd", accept: "*;q=0.8, zstd;q=0.2", wantEnc: "br", wantPath: "a.wasm.br"},
		{name: "wildcard_q0_with_explicit_gzip", accept: "*;q=0, gzip;q=0.5", wantEnc: "gzip", wantPath: "a.wasm.gz"},
		{name: "wildcard_q0_with_explicit_identity", accept: "*;q=0, identity;q=0.5", wantEnc: "", wantPath: "a.wasm"},
		{name: "negative_identity_q_rejected", accept: "identity;q=-0.5", wantEnc: "", wantPath: ""},
		{name: "spaces_around_q_equals", accept: "zstd ; q = 0.2 , br ; q = 0.9", wantEnc: "br", wantPath: "a.wasm.br"},
		{name: "nan_q_ignored_keeps_1", accept: "gzip;q=NaN, br;q=0.5", wantEnc: "gzip", wantPath: "a.wasm.gz"},
		{name: "over_1_clamped_tie_breaks_server_order", accept: "gzip;q=5.0, br;q=1.0", wantEnc: "br", wantPath: "a.wasm.br"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			enc, p := negotiateEncoding(tc.accept, mfs, "a.wasm")
			if enc != tc.wantEnc || p != tc.wantPath {
				t.Errorf("negotiateEncoding(%q) got (%q, %q), want (%q, %q)", tc.accept, enc, p, tc.wantEnc, tc.wantPath)
			}
		})
	}

	t.Run("multiple_accept_encoding_headers_in_serveAsset", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/_fw/assets/a.wasm", nil)
		req.Header.Add("Accept-Encoding", "zstd")
		req.Header.Add("Accept-Encoding", "zstd;q=0, gzip;q=0.8")
		rec := httptest.NewRecorder()
		serveAsset(rec, req, mfs, "a.wasm")
		if rec.Code != http.StatusOK {
			t.Fatalf("status got %v, want %v", rec.Code, http.StatusOK)
		}
		if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
			t.Errorf("Content-Encoding got %q, want %q", got, "gzip")
		}
	})
}

func TestBugfix_AcceptsGzipQValuesAndOverrides(t *testing.T) {
	tests := []struct {
		name string
		vals []string
		want bool
	}{
		{name: "duplicate_q0_override_single_header", vals: []string{"gzip;q=1, gzip;q=0"}, want: false},
		{name: "duplicate_q0_override_multi_header", vals: []string{"gzip", "gzip;q=0"}, want: false},
		{name: "duplicate_q0_then_positive", vals: []string{"gzip;q=0, gzip;q=0.5"}, want: true},
		{name: "wildcard_allows_gzip", vals: []string{"*"}, want: true},
		{name: "wildcard_q0_disallows_gzip", vals: []string{"*;q=0"}, want: false},
		{name: "wildcard_with_gzip_q0_override", vals: []string{"*, gzip;q=0"}, want: false},
		{name: "wildcard_q0_with_gzip_positive", vals: []string{"*;q=0, gzip;q=0.4"}, want: true},
		{name: "identity_strictly_preferred_over_gzip", vals: []string{"gzip;q=0.5, identity;q=1.0"}, want: false},
		{name: "identity_tie_still_allows_gzip", vals: []string{"gzip;q=1.0, identity;q=1.0"}, want: true},
		{name: "negative_q_disallowed", vals: []string{"gzip;q=-0.1"}, want: false},
		{name: "nan_q_defaults_to_1", vals: []string{"gzip;q=NaN"}, want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := acceptsGzip(tc.vals); got != tc.want {
				t.Errorf("acceptsGzip(%v) got %v, want %v", tc.vals, got, tc.want)
			}
		})
	}

	t.Run("gzip_middleware_honors_later_q0_override", func(t *testing.T) {
		mw := NewGzipMiddleware(64)
		body := strings.Repeat("compressible-content-", 20)
		hnd := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(body))
		}))
		req := httptest.NewRequest(http.MethodGet, "/data", nil)
		req.Header.Add("Accept-Encoding", "gzip;q=1")
		req.Header.Add("Accept-Encoding", "gzip;q=0")
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if got := rec.Header().Get("Content-Encoding"); got != "" {
			t.Errorf("Content-Encoding got %q, want empty", got)
		}
		if rec.Body.String() != body {
			t.Errorf("body mismatch: got len %v, want %v", rec.Body.Len(), len(body))
		}
	})

	t.Run("gzip_middleware_skips_when_second_content_encoding_set", func(t *testing.T) {
		mw := NewGzipMiddleware(16)
		raw := strings.Repeat("already-encoded-", 10)
		hnd := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Content-Encoding"] = []string{"", "br"}
			_, _ = w.Write([]byte(raw))
		}))
		req := httptest.NewRequest(http.MethodGet, "/pre", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if rec.Body.String() != raw {
			t.Errorf("pre-encoded response was re-compressed")
		}
	})
}

func TestBugfix_CachePoisoningAndCrossUserLeakMatrix(t *testing.T) {
	t.Run("MicroCache_VaryPoisoningMatrix", func(t *testing.T) {
		t.Run("uncovered_vary_not_cached_no_poisoning", func(t *testing.T) {
			c := NewMicroCache(MicroCacheConfig{TTL: time.Minute})
			hnd := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Vary", "Accept-Language")
				_, _ = w.Write([]byte("lang=" + r.Header.Get("Accept-Language")))
			}))

			reqFR := httptest.NewRequest(http.MethodGet, "/greet", nil)
			reqFR.Header.Set("Accept-Language", "fr")
			recFR := httptest.NewRecorder()
			hnd.ServeHTTP(recFR, reqFR)
			if recFR.Body.String() != "lang=fr" {
				t.Fatalf("FR body got %q, want lang=fr", recFR.Body.String())
			}

			reqEN := httptest.NewRequest(http.MethodGet, "/greet", nil)
			reqEN.Header.Set("Accept-Language", "en")
			recEN := httptest.NewRecorder()
			hnd.ServeHTTP(recEN, reqEN)
			if recEN.Body.String() != "lang=en" {
				t.Errorf("EN body got %q, want lang=en (poisoned)", recEN.Body.String())
			}
			if got := recEN.Header().Get(headerFWCache); got != "MISS" {
				t.Errorf("EN X-FW-Cache got %q, want MISS", got)
			}
		})

		t.Run("partially_covered_vary_not_cached", func(t *testing.T) {
			c := NewMicroCache(MicroCacheConfig{
				TTL:         time.Minute,
				VaryHeaders: []string{"Accept-Language"},
			})
			hnd := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Vary", "Accept-Language, X-Region")
				_, _ = w.Write([]byte(r.Header.Get("Accept-Language") + ":" + r.Header.Get("X-Region")))
			}))

			reqUS := httptest.NewRequest(http.MethodGet, "/store", nil)
			reqUS.Header.Set("Accept-Language", "en")
			reqUS.Header.Set("X-Region", "us")
			hnd.ServeHTTP(httptest.NewRecorder(), reqUS)

			reqEU := httptest.NewRequest(http.MethodGet, "/store", nil)
			reqEU.Header.Set("Accept-Language", "en")
			reqEU.Header.Set("X-Region", "eu")
			recEU := httptest.NewRecorder()
			hnd.ServeHTTP(recEU, reqEU)
			if recEU.Body.String() != "en:eu" {
				t.Errorf("EU body got %q, want en:eu (poisoned via uncovered X-Region)", recEU.Body.String())
			}
		})

		t.Run("covered_vary_caches_each_variant_separately", func(t *testing.T) {
			c := NewMicroCache(MicroCacheConfig{
				TTL:         time.Minute,
				VaryHeaders: []string{"accept-language"},
			})
			var calls atomic.Int32
			hnd := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Vary", "accept-language")
				_, _ = w.Write([]byte("lang=" + r.Header.Get("Accept-Language")))
			}))

			for _, lang := range []string{"fr", "en", "fr", "en"} {
				req := httptest.NewRequest(http.MethodGet, "/i18n", nil)
				req.Header.Set("Accept-Language", lang)
				rec := httptest.NewRecorder()
				hnd.ServeHTTP(rec, req)
				if rec.Body.String() != "lang="+lang {
					t.Errorf("lang=%s body got %q, want lang=%s", lang, rec.Body.String(), lang)
				}
			}
			if got := calls.Load(); got != 2 {
				t.Errorf("handler calls got %v, want 2", got)
			}
		})

		t.Run("vary_star_never_cached_even_if_configured", func(t *testing.T) {
			c := NewMicroCache(MicroCacheConfig{
				TTL:         time.Minute,
				VaryHeaders: []string{"*"},
			})
			var calls atomic.Int32
			hnd := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Vary", "*")
				_, _ = w.Write([]byte("uncacheable"))
			}))
			for i := 0; i < 2; i++ {
				rec := httptest.NewRecorder()
				hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/star", nil))
				if got := rec.Header().Get(headerFWCache); got != "MISS" {
					t.Errorf("attempt %d X-FW-Cache got %q, want MISS", i+1, got)
				}
			}
			if got := calls.Load(); got != 2 {
				t.Errorf("calls got %v, want 2", got)
			}
		})

		t.Run("absent_vs_empty_and_delimiter_smuggling_key_isolation", func(t *testing.T) {
			c := NewMicroCache(MicroCacheConfig{
				TTL:         time.Minute,
				VaryHeaders: []string{"X-Variant"},
			})
			reqAbsent := httptest.NewRequest(http.MethodGet, "/v", nil)
			reqEmpty := httptest.NewRequest(http.MethodGet, "/v", nil)
			reqEmpty.Header.Set("X-Variant", "")
			reqComma := httptest.NewRequest(http.MethodGet, "/v", nil)
			reqComma.Header.Set("X-Variant", "a,b")
			reqMulti := httptest.NewRequest(http.MethodGet, "/v", nil)
			reqMulti.Header.Add("X-Variant", "a")
			reqMulti.Header.Add("X-Variant", "b")

			keys := map[string]string{
				"absent": c.cacheKey(reqAbsent),
				"empty":  c.cacheKey(reqEmpty),
				"comma":  c.cacheKey(reqComma),
				"multi":  c.cacheKey(reqMulti),
			}
			seen := make(map[string]string, len(keys))
			for name, k := range keys {
				if prev, dup := seen[k]; dup {
					t.Errorf("MicroCache key collision between %s and %s: %q", prev, name, k)
				}
				seen[k] = name
			}
		})

		t.Run("cross_user_auth_bypass_and_malformed_query_isolation", func(t *testing.T) {
			c := NewMicroCache(MicroCacheConfig{TTL: time.Minute})
			hnd := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("uri=" + r.URL.RequestURI() + "|auth=" + r.Header.Get("Authorization") + "|cookie=" + r.Header.Get("Cookie")))
			}))

			// Prime anonymous /
			hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

			// Malformed query must not hit /
			recBad := httptest.NewRecorder()
			hnd.ServeHTTP(recBad, httptest.NewRequest(http.MethodGet, "/?%zz=1", nil))
			if recBad.Header().Get(headerFWCache) != "MISS" || !strings.Contains(recBad.Body.String(), "uri=/?%zz=1") {
				t.Errorf("malformed query got cache=%q body=%q", recBad.Header().Get(headerFWCache), recBad.Body.String())
			}

			// Authenticated requests with Cookie or Authorization must never receive anonymous cached response.
			for _, hdr := range [][2]string{
				{"Cookie", "sid=alice"},
				{"Authorization", "Bearer secret"},
			} {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.Header.Set(hdr[0], hdr[1])
				rec := httptest.NewRecorder()
				hnd.ServeHTTP(rec, req)
				if rec.Header().Get(headerFWCache) == "HIT" {
					t.Errorf("%s request hit anonymous MicroCache", hdr[0])
				}
				if !strings.Contains(rec.Body.String(), hdr[1]) {
					t.Errorf("%s request got wrong body %q", hdr[0], rec.Body.String())
				}
			}
		})
	})

	t.Run("RouteCache_MalformedQueryMatrix", func(t *testing.T) {
		pairs := []struct {
			name string
			a    string
			b    string
			same bool
		}{
			{name: "clean_vs_invalid_percent", a: "/", b: "/?%zz=1", same: false},
			{name: "valid_query_vs_trailing_invalid_percent", a: "/?a=1", b: "/?a=1&%zz=2", same: false},
			{name: "clean_vs_semicolon_query", a: "/", b: "/?a=1;b=2", same: false},
			{name: "clean_vs_bare_ampersand", a: "/", b: "/?&", same: false},
			{name: "reordered_valid_query_still_matches", a: "/items?b=2&a=1", b: "/items?a=1&b=2", same: true},
		}
		for _, tc := range pairs {
			t.Run(tc.name, func(t *testing.T) {
				ka := canonicalRouteURI(httptest.NewRequest(http.MethodGet, tc.a, nil))
				kb := canonicalRouteURI(httptest.NewRequest(http.MethodGet, tc.b, nil))
				if gotSame := (ka == kb); gotSame != tc.same {
					t.Errorf("canonicalRouteURI(%q)=%q vs (%q)=%q: same got %v, want %v", tc.a, ka, tc.b, kb, gotSame, tc.same)
				}
			})
		}

		// End-to-end RouteCache must not allow /?%zz=1 to poison /.
		rc := NewRouteCache(RouteCacheConfig{DefaultTTL: time.Minute})
		hnd := rc.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>" + r.URL.RawQuery + "</p>"))
		}))
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/?%zz=1", nil))
		recClean := httptest.NewRecorder()
		hnd.ServeHTTP(recClean, httptest.NewRequest(http.MethodGet, "/", nil))
		if recClean.Header().Get(headerFWCache) != "MISS" || recClean.Body.String() != "<p></p>" {
			t.Errorf("clean / was poisoned by /?%%zz=1: cache=%q body=%q", recClean.Header().Get(headerFWCache), recClean.Body.String())
		}
	})

	t.Run("RouteCache_CrossUserAuthAndHostLeakMatrix", func(t *testing.T) {
		rc := NewRouteCache(RouteCacheConfig{
			AllowAuthenticated: true,
			DefaultTTL:         time.Minute,
		})
		hnd := rc.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>host=" + r.Host + "|cookie=" + strings.Join(r.Header.Values("Cookie"), ";") + "|auth=" + strings.Join(r.Header.Values("Authorization"), ";") + "</p>"))
		}))

		type actor struct {
			name    string
			host    string
			cookies []string
			auths   []string
			want    string
		}
		actors := []actor{
			{name: "anon", host: "app.example", want: "<p>host=app.example|cookie=|auth=</p>"},
			{name: "alice_cookie", host: "app.example", cookies: []string{"sid=alice"}, want: "<p>host=app.example|cookie=sid=alice|auth=</p>"},
			{name: "bob_cookie", host: "app.example", cookies: []string{"sid=bob"}, want: "<p>host=app.example|cookie=sid=bob|auth=</p>"},
			{name: "alice_bearer", host: "app.example", auths: []string{"Bearer alice-tok"}, want: "<p>host=app.example|cookie=|auth=Bearer alice-tok</p>"},
			{name: "bob_bearer", host: "app.example", auths: []string{"Bearer bob-tok"}, want: "<p>host=app.example|cookie=|auth=Bearer bob-tok</p>"},
			{name: "alice_cookie_and_bearer", host: "app.example", cookies: []string{"sid=alice"}, auths: []string{"Bearer alice-tok"}, want: "<p>host=app.example|cookie=sid=alice|auth=Bearer alice-tok</p>"},
			{name: "multi_cookie_headers", host: "app.example", cookies: []string{"a=1", "b=2"}, want: "<p>host=app.example|cookie=a=1;b=2|auth=</p>"},
			{name: "other_host_alice", host: "other.example", cookies: []string{"sid=alice"}, want: "<p>host=other.example|cookie=sid=alice|auth=</p>"},
		}

		makeReq := func(a actor) *http.Request {
			req := httptest.NewRequest(http.MethodGet, "/me", nil)
			req.Host = a.host
			for _, c := range a.cookies {
				req.Header.Add("Cookie", c)
			}
			for _, auth := range a.auths {
				req.Header.Add("Authorization", auth)
			}
			return req
		}

		// First pass: every distinct actor must MISS and receive only its own response.
		for _, a := range actors {
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, makeReq(a))
			if got := rec.Header().Get(headerFWCache); got != "MISS" {
				t.Errorf("%s first request X-FW-Cache got %q, want MISS", a.name, got)
			}
			if rec.Body.String() != a.want {
				t.Errorf("%s first request body got %q, want %q", a.name, rec.Body.String(), a.want)
			}
		}

		// Verify raw credentials are never stored in plaintext inside cache keys.
		rc.mu.Lock()
		for k := range rc.entries {
			for _, secret := range []string{"sid=alice", "sid=bob", "alice-tok", "bob-tok"} {
				if strings.Contains(k, secret) {
					t.Errorf("cache key leaked raw credential %q: %q", secret, k)
				}
			}
		}
		rc.mu.Unlock()

		// Second pass: every actor must HIT its own isolated entry.
		for _, a := range actors {
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, makeReq(a))
			if got := rec.Header().Get(headerFWCache); got != "HIT" {
				t.Errorf("%s second request X-FW-Cache got %q, want HIT", a.name, got)
			}
			if rec.Body.String() != a.want {
				t.Errorf("%s second request body got %q, want %q (cross-user leak!)", a.name, rec.Body.String(), a.want)
			}
		}

		// InvalidatePath("/me") clears all users' cached entries for /me.
		if !rc.InvalidatePath("/me") {
			t.Fatal("InvalidatePath(/me) got false, want true")
		}
		if got := rc.Stats().Entries; got != 0 {
			t.Errorf("Entries after InvalidatePath(/me) got %v, want 0", got)
		}
	})

	t.Run("RouteCache_VaryAwarenessAndSWRMatrix", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		rc := NewRouteCache(RouteCacheConfig{
			DefaultTTL:           10 * time.Second,
			StaleWhileRevalidate: 30 * time.Second,
			Now:                  func() time.Time { return now },
		})

		hnd := rc.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if r.URL.Path == "/star" {
				w.Header().Set("Vary", "*")
				_, _ = w.Write([]byte("<p>star</p>"))
				return
			}
			w.Header().Set("Vary", "Accept-Language, X-FW-Boost")
			_, _ = w.Write([]byte("<p>lang=" + r.Header.Get("Accept-Language") + "|boost=" + r.Header.Get("X-FW-Boost") + "</p>"))
		}))

		// 1. Prime FR non-boost.
		reqFR := httptest.NewRequest(http.MethodGet, "/greet", nil)
		reqFR.Header.Set("Accept-Language", "fr")
		recFR1 := httptest.NewRecorder()
		hnd.ServeHTTP(recFR1, reqFR)
		if recFR1.Header().Get(headerFWCache) != "MISS" || recFR1.Body.String() != "<p>lang=fr|boost=</p>" {
			t.Fatalf("FR1 got cache=%q body=%q", recFR1.Header().Get(headerFWCache), recFR1.Body.String())
		}

		// 2. Identical FR request HITs.
		recFR2 := httptest.NewRecorder()
		hnd.ServeHTTP(recFR2, reqFR)
		if recFR2.Header().Get(headerFWCache) != "HIT" || recFR2.Body.String() != "<p>lang=fr|boost=</p>" {
			t.Fatalf("FR2 got cache=%q body=%q, want HIT", recFR2.Header().Get(headerFWCache), recFR2.Body.String())
		}

		// 3. Different Accept-Language (en) must MISS and never receive FR.
		reqEN := httptest.NewRequest(http.MethodGet, "/greet", nil)
		reqEN.Header.Set("Accept-Language", "en")
		recEN := httptest.NewRecorder()
		hnd.ServeHTTP(recEN, reqEN)
		if recEN.Header().Get(headerFWCache) != "MISS" || recEN.Body.String() != "<p>lang=en|boost=</p>" {
			t.Errorf("EN got cache=%q body=%q, want MISS <p>lang=en|boost=</p>", recEN.Header().Get(headerFWCache), recEN.Body.String())
		}

		// 4. Absent Accept-Language vs present empty Accept-Language must MISS.
		reqEmpty := httptest.NewRequest(http.MethodGet, "/greet", nil)
		reqEmpty.Header.Set("Accept-Language", "")
		recEmpty := httptest.NewRecorder()
		hnd.ServeHTTP(recEmpty, reqEmpty)
		if recEmpty.Header().Get(headerFWCache) != "MISS" {
			t.Errorf("empty Accept-Language got %q, want MISS", recEmpty.Header().Get(headerFWCache))
		}
		reqAbsent := httptest.NewRequest(http.MethodGet, "/greet", nil)
		recAbsent := httptest.NewRecorder()
		hnd.ServeHTTP(recAbsent, reqAbsent)
		if recAbsent.Header().Get(headerFWCache) != "MISS" {
			t.Errorf("absent Accept-Language got %q, want MISS (must not match present empty header)", recAbsent.Header().Get(headerFWCache))
		}

		// 5. In SWR stale window, a mismatched Vary header (X-FW-Boost: 1) must MISS, not return STALE full page.
		now = now.Add(15 * time.Second)
		reqBoost := httptest.NewRequest(http.MethodGet, "/greet", nil)
		reqBoost.Header.Set("X-FW-Boost", "1")
		recBoost := httptest.NewRecorder()
		hnd.ServeHTTP(recBoost, reqBoost)
		if recBoost.Header().Get(headerFWCache) != "MISS" || recBoost.Body.String() != "<p>lang=|boost=1</p>" {
			t.Errorf("SWR boost mismatch got cache=%q body=%q, want MISS boost=1", recBoost.Header().Get(headerFWCache), recBoost.Body.String())
		}

		// 6. Vary: * is never cached.
		for i := 0; i < 2; i++ {
			recStar := httptest.NewRecorder()
			hnd.ServeHTTP(recStar, httptest.NewRequest(http.MethodGet, "/star", nil))
			if recStar.Header().Get(headerFWCache) != "MISS" {
				t.Errorf("Vary: * attempt %d got %q, want MISS", i+1, recStar.Header().Get(headerFWCache))
			}
		}

		// 7. Multi-header Content-Encoding with leading empty value blocks CSP nonce caching.
		hdr := http.Header{
			"Content-Security-Policy": {"script-src 'nonce-abc123'"},
			"Content-Encoding":        {"", "gzip"},
		}
		if _, _, ok := prepareCacheableCSPNonces(hdr, []byte(`<script nonce="abc123"></script>`)); ok {
			t.Error("prepareCacheableCSPNonces should reject multi-header Content-Encoding containing gzip")
		}
	})
}

func TestBugfix_PayloadMiddlewareMultiContentEncoding(t *testing.T) {
	echo := PayloadMiddleware(PayloadConfig{
		MaxDecompressedBytes: 512,
		MaxCompressedBytes:   512,
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("Content-Encoding")) != 0 {
			t.Errorf("Content-Encoding header not stripped: %v", r.Header.Values("Content-Encoding"))
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body failed: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
	}))

	t.Run("identity_then_gzip_separate_headers", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(bugfixGzipBytes(t, []byte("plain"))))
		req.Header.Add("Content-Encoding", "identity")
		req.Header.Add("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()
		echo.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "plain" {
			t.Errorf("got code=%v body=%q, want 200 plain", rec.Code, rec.Body.String())
		}
	})

	t.Run("identity_comma_gzip_single_header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(bugfixGzipBytes(t, []byte("comma-plain"))))
		req.Header.Set("Content-Encoding", "identity, gzip")
		rec := httptest.NewRecorder()
		echo.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "comma-plain" {
			t.Errorf("got code=%v body=%q, want 200 comma-plain", rec.Code, rec.Body.String())
		}
	})

	t.Run("smuggled_zip_bomb_after_identity_rejected_413", func(t *testing.T) {
		bomb := bugfixGzipBytes(t, make([]byte, 64<<10))
		req := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(bomb))
		req.Header.Add("Content-Encoding", "identity")
		req.Header.Add("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()
		echo.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status got %v, want %v", rec.Code, http.StatusRequestEntityTooLarge)
		}
		var env struct {
			Code errcode.Code `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal coded error failed: %v", err)
		}
		if env.Code != errcode.RPCTooLarge {
			t.Errorf("code got %q, want %q", env.Code, errcode.RPCTooLarge)
		}
	})

	t.Run("stacked_deflate_then_gzip_decoded_reverse_order", func(t *testing.T) {
		// Apply deflate first (inner), then gzip (outer): Content-Encoding: deflate, gzip.
		inner := bugfixFlateBytes(t, []byte("nested-ok"))
		outer := bugfixGzipBytes(t, inner)
		req := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(outer))
		req.Header.Set("Content-Encoding", "deflate, gzip")
		rec := httptest.NewRecorder()
		echo.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "nested-ok" {
			t.Errorf("got code=%v body=%q, want 200 nested-ok", rec.Code, rec.Body.String())
		}
	})

	t.Run("second_header_unsupported_encoding_rejected_415", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("raw"))
		req.Header.Add("Content-Encoding", "identity")
		req.Header.Add("Content-Encoding", "br")
		rec := httptest.NewRecorder()
		echo.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("status got %v, want %v", rec.Code, http.StatusUnsupportedMediaType)
		}
	})

	t.Run("excessive_encoding_layers_rejected_415", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("raw"))
		req.Header.Set("Content-Encoding", "gzip, gzip, gzip, gzip, gzip")
		rec := httptest.NewRecorder()
		echo.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("status got %v, want %v", rec.Code, http.StatusUnsupportedMediaType)
		}
	})
}

func TestBugfix_SiblingHeaderAndNilFixes(t *testing.T) {
	t.Run("IsExtendedConnect_multi_connection_headers", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/ws", nil)
		req.Header.Add("Connection", "keep-alive")
		req.Header.Add("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		if !IsExtendedConnect(req, "websocket") {
			t.Error("IsExtendedConnect got false, want true for multi-header Connection: Upgrade")
		}
	})

	t.Run("applyPriorityHint_multi_accept_headers", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/_fw/assets/events", nil)
		req.Header.Add("Accept", "application/json")
		req.Header.Add("Accept", "text/event-stream")
		hdr := http.Header{}
		applyPriorityHint(hdr, req)
		if got := hdr.Get("Priority"); got != "u=0, i" {
			t.Errorf("Priority got %q, want %q", got, "u=0, i")
		}
	})

	t.Run("acceptsHTML_nil_url_and_q0_and_multi_header", func(t *testing.T) {
		if acceptsHTML(&http.Request{}) {
			t.Error("acceptsHTML(&http.Request{}) got true, want false")
		}
		reqQ0 := httptest.NewRequest(http.MethodGet, "/", nil)
		reqQ0.Header.Set("Accept", "text/html;q=0, application/json")
		if acceptsHTML(reqQ0) {
			t.Error("acceptsHTML(text/html;q=0) got true, want false")
		}
		reqMulti := httptest.NewRequest(http.MethodGet, "/", nil)
		reqMulti.Header.Add("Accept", "application/json")
		reqMulti.Header.Add("Accept", "text/html;q=0.9")
		if !acceptsHTML(reqMulti) {
			t.Error("acceptsHTML(multi-header text/html) got false, want true")
		}
	})

	t.Run("appendTrustedTypesCSP_preserves_multiple_policies", func(t *testing.T) {
		hdr := http.Header{}
		hdr.Add("Content-Security-Policy", "default-src 'self'")
		hdr.Add("Content-Security-Policy", "frame-ancestors 'none'")
		appendTrustedTypesCSP(hdr)
		vals := hdr.Values("Content-Security-Policy")
		if len(vals) != 2 {
			t.Fatalf("CSP header count got %v, want 2 (%v)", len(vals), vals)
		}
		if !strings.Contains(vals[0], "require-trusted-types-for 'script'") || !strings.Contains(vals[0], "trusted-types fw") {
			t.Errorf("first CSP missing trusted-types directives: %q", vals[0])
		}
		if vals[1] != "frame-ancestors 'none'" {
			t.Errorf("second CSP altered: got %q, want %q", vals[1], "frame-ancestors 'none'")
		}
	})
}
