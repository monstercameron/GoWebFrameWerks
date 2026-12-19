//go:build !js || !wasm

package fuzzssr

import (
	"bytes"
	"context"
	"encoding/json"
	stdhtml "html"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func seedCorpus() [][]byte {
	return [][]byte{
		{},
		{0},
		{1, 2, 3, 4, 5, 6, 7, 8},
		[]byte("</script><script>alert(1)</script>"),
		[]byte("</style><img src=x onerror=1>"),
		[]byte(`"'` + "`<>&\x00"),
		[]byte("\xff\xfe\xc0\xaf\xed\xa0\x80\u2028\u2029"),
		[]byte("javascript:alert(1) onclick=1 srcdoc=1"),
		[]byte{0x0d, 0x0e, 0x0f, 0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18},
		[]byte{0x09, 0x0a, 0x0b, 0x0c, 0x05, 0x07, 0x08, 0x09, 0x02, 0x03, 0x04, 0x01},
		[]byte{0x0b, 0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a},
		[]byte{0xff, 0x00, 0xff, 0x00, 0xfe, 0x01, 0xfd, 0x02, 0xfc, 0x03, 0xfb, 0x04},
	}
}

func assertNoUnescapedStyleBreakout(t *testing.T, cssText string) {
	t.Helper()
	if hasRAWTEXTBreakout(cssText, "style") {
		t.Fatalf("CSS output contains unescaped </style breakout: %q", cssText)
	}
}

func renderPublicOnce(ctx context.Context, build func() h.Node) (htmlOut, cssOut, headOut string) {
	rctx, owner := rx.NewRootContext(ctx)
	defer owner.Dispose()
	sink := css.NewSink()
	hc := head.NewCollector()
	portals := make(map[string]*strings.Builder)
	htmlOut = app.RenderNodeSSR(rctx, build(), sink, hc, portals)
	cssOut = sink.Render()
	headOut = hc.RenderHTML()
	return htmlOut, cssOut, headOut
}

func FuzzRenderNodeSSRPublic(f *testing.F) {
	for _, seed := range seedCorpus() {
		f.Add(seed)
	}

	opts := parseOptions{
		checkHydration:    true,
		forbidStyleAttr:   true,
		forbidDuplicate:   true,
		checkSVGAnimAttrs: true,
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		build := func() h.Node {
			return buildPublicTree(newFuzzReader(data), 4, &treeBudget{remaining: 40})
		}

		html1, css1, head1 := renderPublicOnce(context.Background(), build)
		html2, css2, head2 := renderPublicOnce(context.Background(), build)

		if html1 != html2 {
			t.Fatalf("non-deterministic SSR HTML:\nrun1=%q\nrun2=%q", html1, html2)
		}
		if css1 != css2 {
			t.Fatalf("non-deterministic SSR CSS:\nrun1=%q\nrun2=%q", css1, css2)
		}
		if head1 != head2 {
			t.Fatalf("non-deterministic SSR head HTML:\nrun1=%q\nrun2=%q", head1, head2)
		}

		if _, err := parseStrictHTML(html1, opts); err != nil {
			t.Fatalf("strict HTML parse failed for SSR output: %v\nhtml=%q", err, html1)
		}
		assertNoUnescapedStyleBreakout(t, css1)
		if head1 != "" {
			headOpts := parseOptions{forbidStyleAttr: true, forbidDuplicate: true}
			if _, err := parseStrictHTML(head1, headOpts); err != nil {
				t.Fatalf("strict HTML parse failed for head output: %v\nhead=%q", err, head1)
			}
		}
	})
}

func FuzzRenderNodeSSRRawAST(f *testing.F) {
	for _, seed := range seedCorpus() {
		f.Add(seed)
	}

	// Known raw-AST gaps (duplicate case-insensitive attrs, style attr, SVG anim
	// attrs, and nested RAWTEXT/RCDATA elements) are pinned as skipped regression
	// subtests in ssr_property_test.go so this fuzzer keeps searching for new bugs.
	opts := parseOptions{
		checkHydration: true,
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		build := func() h.Node {
			return buildRawViewTree(newFuzzReader(data), 4, &treeBudget{remaining: 40})
		}

		html1, css1, _ := renderPublicOnce(context.Background(), build)
		html2, css2, _ := renderPublicOnce(context.Background(), build)

		if html1 != html2 {
			t.Fatalf("non-deterministic raw-AST SSR HTML:\nrun1=%q\nrun2=%q", html1, html2)
		}
		if css1 != css2 {
			t.Fatalf("non-deterministic raw-AST SSR CSS:\nrun1=%q\nrun2=%q", css1, css2)
		}

		if _, err := parseStrictHTML(html1, opts); err != nil {
			t.Fatalf("strict HTML parse failed for raw-AST SSR output: %v\nhtml=%q", err, html1)
		}
		assertNoUnescapedStyleBreakout(t, css1)
	})
}

func FuzzRenderToStringDocument(f *testing.F) {
	for _, seed := range seedCorpus() {
		f.Add(seed)
	}

	docOpts := parseOptions{
		allowDoctype:      true,
		forbidStyleAttr:   true,
		forbidDuplicate:   true,
		checkSVGAnimAttrs: true,
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		mux := router.New()
		mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
			return buildPublicTree(newFuzzReader(data), 4, &treeBudget{remaining: 32})
		})
		a := app.New(mux)

		req1 := httptest.NewRequest(http.MethodGet, "/", nil)
		req2 := httptest.NewRequest(http.MethodGet, "/", nil)

		res1, err := a.RenderToString(context.Background(), req1)
		if err != nil {
			t.Fatalf("RenderToString run1 failed: %v", err)
		}
		res2, err := a.RenderToString(context.Background(), req2)
		if err != nil {
			t.Fatalf("RenderToString run2 failed: %v", err)
		}

		if res1.HTML != res2.HTML {
			t.Fatalf("non-deterministic RenderToString HTML:\nrun1=%q\nrun2=%q", res1.HTML, res2.HTML)
		}
		if res1.CSS != res2.CSS {
			t.Fatalf("non-deterministic RenderToString CSS:\nrun1=%q\nrun2=%q", res1.CSS, res2.CSS)
		}
		if !bytes.Equal(res1.BootJSON, res2.BootJSON) {
			t.Fatalf("non-deterministic RenderToString BootJSON:\nrun1=%q\nrun2=%q", res1.BootJSON, res2.BootJSON)
		}

		doc, err := parseStrictHTML(res1.HTML, docOpts)
		if err != nil {
			t.Fatalf("strict HTML parse failed for full document: %v\nhtml=%q", err, res1.HTML)
		}
		if !doc.sawDoctype {
			t.Fatalf("full document missing <!DOCTYPE html> prefix")
		}
		assertNoUnescapedStyleBreakout(t, res1.CSS)

		bootRaw, ok := doc.scriptByID["__fw_boot"]
		if !ok {
			t.Fatalf("full document missing <script id=\"__fw_boot\">")
		}
		if strings.ContainsAny(bootRaw, "<>&") || strings.Contains(bootRaw, "\u2028") || strings.Contains(bootRaw, "\u2029") {
			t.Fatalf("__fw_boot script contains unescaped dangerous character: %q", bootRaw)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(bootRaw), &parsed); err != nil {
			t.Fatalf("__fw_boot script is not valid JSON: %v\nboot=%q", err, bootRaw)
		}
	})
}

func FuzzRenderNodeSSRTextRoundTrip(f *testing.F) {
	for _, seed := range seedCorpus() {
		f.Add(seed)
	}

	opts := parseOptions{
		checkHydration:    true,
		forbidStyleAttr:   true,
		forbidDuplicate:   true,
		checkSVGAnimAttrs: true,
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		var wantParts []string
		tree := buildTextRoundTripTree(newFuzzReader(data), 4, &treeBudget{remaining: 24}, &wantParts)

		htmlOut, _, _ := renderPublicOnce(context.Background(), func() h.Node { return tree })
		doc, err := parseStrictHTML(htmlOut, opts)
		if err != nil {
			t.Fatalf("strict HTML parse failed: %v\nhtml=%q", err, htmlOut)
		}

		var gotDecoded strings.Builder
		for _, part := range doc.textParts {
			gotDecoded.WriteString(stdhtml.UnescapeString(part))
		}
		wantJoined := strings.Join(wantParts, "")
		if gotDecoded.String() != wantJoined {
			t.Fatalf("text round-trip mismatch:\ngot  %q\nwant %q\nhtml %q", gotDecoded.String(), wantJoined, htmlOut)
		}
	})
}

func FuzzRenderNodeSSRConcurrent(f *testing.F) {
	for _, seed := range seedCorpus() {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		const workers = 6
		type result struct {
			html string
			css  string
			head string
		}
		beforeGoroutines := runtime.NumGoroutine()
		leakBefore := goroutineLeakCount()

		results := make([]result, workers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(workers)
		for i := range workers {
			go func(idx int) {
				defer wg.Done()
				<-start
				hOut, cOut, hdOut := renderPublicOnce(context.Background(), func() h.Node {
					return buildPublicTree(newFuzzReader(data), 3, &treeBudget{remaining: 24})
				})
				results[idx] = result{html: hOut, css: cOut, head: hdOut}
			}(i)
		}
		close(start)
		wg.Wait()

		want := results[0]
		for i := 1; i < workers; i++ {
			if results[i].html != want.html {
				t.Fatalf("concurrent HTML mismatch worker %d:\ngot  %q\nwant %q", i, results[i].html, want.html)
			}
			if results[i].css != want.css {
				t.Fatalf("concurrent CSS mismatch worker %d:\ngot  %q\nwant %q", i, results[i].css, want.css)
			}
			if results[i].head != want.head {
				t.Fatalf("concurrent head mismatch worker %d:\ngot  %q\nwant %q", i, results[i].head, want.head)
			}
		}

		// Ensure owners disposed cleanly and no goroutines leaked.
		if leakBefore >= 0 {
			if leakAfter := goroutineLeakCount(); leakAfter > leakBefore {
				t.Fatalf("goroutine leak detected: got %d, want <= %d", leakAfter, leakBefore)
			}
		} else if after := runtime.NumGoroutine(); after > beforeGoroutines+2 {
			t.Fatalf("goroutine count grew unexpectedly: got %d, before %d", after, beforeGoroutines)
		}
	})
}

func goroutineLeakCount() int {
	p := pprof.Lookup("goroutineleak")
	if p == nil {
		return -1
	}
	return p.Count()
}
