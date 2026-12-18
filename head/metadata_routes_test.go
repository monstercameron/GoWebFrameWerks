//go:build !js || !wasm

package head_test

import (
	"bytes"
	"encoding/xml"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/head"
)

func TestSitemapHandlerValidXMLAndURLSafety(t *testing.T) {
	handler := head.SitemapHandler(func(_ *http.Request) []head.SitemapEntry {
		return []head.SitemapEntry{
			{
				URL:        "https://example.com/posts?a=1&b=<2>",
				LastMod:    "2026-12-18",
				ChangeFreq: "weekly",
				Priority:   0.8,
			},
			{
				URL:      "javascript:alert(1)",
				Priority: 1.0,
			},
			{
				URL: "ftp://example.com/file",
			},
			{
				URL: "/relative/only",
			},
			{
				URL:      "http://example.com/docs",
				Priority: 0.5,
			},
		}
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/xml; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want application/xml; charset=utf-8", ct)
	}

	body := rec.Body.String()
	if !strings.HasPrefix(body, `<?xml version="1.0" encoding="UTF-8"?>`) {
		t.Fatalf("missing XML declaration: %s", body)
	}
	if !strings.Contains(body, `xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"`) {
		t.Fatalf("missing sitemap xmlns: %s", body)
	}
	if strings.Contains(body, "javascript:") || strings.Contains(body, "ftp://") || strings.Contains(body, "/relative/only") {
		t.Fatalf("unsafe URL leaked into sitemap: %s", body)
	}
	if !strings.Contains(body, "&amp;b=&lt;2&gt;") {
		t.Fatalf("expected XML-escaped query string, got: %s", body)
	}

	var parsed struct {
		XMLName xml.Name `xml:"urlset"`
		URLs    []struct {
			Loc        string `xml:"loc"`
			LastMod    string `xml:"lastmod"`
			ChangeFreq string `xml:"changefreq"`
			Priority   string `xml:"priority"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid XML sitemap: %v\n%s", err, body)
	}
	if len(parsed.URLs) != 2 {
		t.Fatalf("got %d sitemap URLs, want 2: %+v", len(parsed.URLs), parsed.URLs)
	}
	if parsed.URLs[0].Loc != "https://example.com/posts?a=1&b=<2>" || parsed.URLs[0].Priority != "0.8" {
		t.Fatalf("unexpected first entry: %+v", parsed.URLs[0])
	}
	if parsed.URLs[1].Loc != "http://example.com/docs" || parsed.URLs[1].Priority != "0.5" {
		t.Fatalf("unexpected second entry: %+v", parsed.URLs[1])
	}
}

func TestRobotsTxtHandlerSanitizesCRLF(t *testing.T) {
	handler := head.RobotsTxtHandler([]head.RobotsRule{
		{
			UserAgent:  "*\r\nDisallow: /injected",
			Allow:      []string{"/public\nDisallow: /secret"},
			Disallow:   []string{"/admin/\r\nAllow: /"},
			CrawlDelay: 5,
		},
		{
			UserAgent: "\r\n", // becomes empty, skipped
		},
	}, "https://example.com/sitemap.xml\r\nUser-agent: evil")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/plain; charset=utf-8", ct)
	}

	body := rec.Body.String()
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if len(lines) != 6 {
		t.Fatalf("expected 6 lines (no injected directives), got %d:\n%s", len(lines), body)
	}
	if strings.Contains(body, "\r") {
		t.Fatalf("CR leaked into robots.txt: %q", body)
	}
	if !strings.Contains(body, "Crawl-delay: 5\n") {
		t.Fatalf("missing Crawl-delay: %s", body)
	}
	if !strings.HasPrefix(lines[0], "User-agent: ") || !strings.HasPrefix(lines[5], "Sitemap: https://example.com/sitemap.xml") {
		t.Fatalf("unexpected robots.txt lines: %q", lines)
	}
}

func TestRenderOGImagePNGAndHandler(t *testing.T) {
	data, err := head.RenderOGImagePNG(head.OGImageSpec{
		Title:       "GoWebFrameWerks Next Assets",
		Subtitle:    "Pure stdlib OG cards with zero external dependencies",
		Badge:       "V1 RELEASE",
		BgStart:     color.RGBA{R: 15, G: 23, B: 42, A: 255},
		BgEnd:       color.RGBA{R: 37, G: 99, B: 235, A: 255},
		TextColor:   color.RGBA{R: 255, G: 255, B: 255, A: 255},
		AccentColor: color.RGBA{R: 34, G: 211, B: 238, A: 255},
	})
	if err != nil {
		t.Fatalf("RenderOGImagePNG failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	if got := img.Bounds().Dx(); got != 1200 {
		t.Fatalf("width = %d, want 1200", got)
	}
	if got := img.Bounds().Dy(); got != 630 {
		t.Fatalf("height = %d, want 630", got)
	}

	handler := head.OGImageHandler(func(r *http.Request) head.OGImageSpec {
		return head.OGImageSpec{
			Title:    r.URL.Query().Get("title"),
			Subtitle: "Generated on the fly",
			Badge:    "BLOG",
			Width:    600,
			Height:   315,
		}
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/og.png?title=Hello+World", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
		t.Fatalf("Cache-Control = %q, want public, max-age=3600", cc)
	}
	etag := rec.Header().Get("ETag")
	if !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("expected strong quoted ETag, got %q", etag)
	}
	customImg, err := png.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("handler png.Decode failed: %v", err)
	}
	if customImg.Bounds().Dx() != 600 || customImg.Bounds().Dy() != 315 {
		t.Fatalf("custom size = %dx%d, want 600x315", customImg.Bounds().Dx(), customImg.Bounds().Dy())
	}

	// Conditional ETag request returns 304 Not Modified.
	req304 := httptest.NewRequest(http.MethodGet, "/og.png?title=Hello+World", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d, want 304", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Fatalf("expected empty body on 304, got %d bytes", rec304.Body.Len())
	}
}
