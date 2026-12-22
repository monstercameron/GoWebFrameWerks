//go:build !js || !wasm

package app

import (
	"net/http"
	"strings"
)

// PreloadHint names a same-origin resource that every document preloads. Pass
// it to WithEarlyHints.
type PreloadHint struct {
	// Href is an absolute path such as "/fonts/x.woff2". A value that is not a
	// plain path, or that holds a space, quote, angle bracket, backslash or
	// control character, is ignored.
	Href string
	// As is the preload destination: script, style, font, image, fetch, audio
	// or video. Any other value is ignored.
	As string
	// CrossOrigin sends crossorigin="anonymous". Fonts and fetches need it.
	CrossOrigin bool
}

// earlyHintOption is the HandlerOption that WithEarlyHints returns. Handler
// reads it from its option list, so the handler config is left unchanged.
type earlyHintOption struct {
	hints []PreloadHint
}

func (earlyHintOption) handlerOption() {}

// WithEarlyHints adds preload hints to GET document responses. The client
// bundle's loader and wasm_exec scripts are always hinted. The Wasm module is
// hinted only when the page preloads it (WithClientLoad is LoadEager), so a
// deferred load mode never downloads the module early. The hints are
// rel=preload Link values, and the response also carries a 103 Early Hints
// informational response before the document when the connection is HTTP/2 or
// HTTP/3. HTTP/1.1 clients get the Link headers on the final response only,
// because 1xx responses are not safe through every proxy.
//
// Hints are sent only with a 200 status: a redirect, an error or a static file
// gets none. Off by default. Invalid PreloadHint values are ignored.
func WithEarlyHints(hints ...PreloadHint) HandlerOption {
	return earlyHintOption{hints: append([]PreloadHint(nil), hints...)}
}

// earlyHintLinksFor returns the Link values for the handler's documents, or nil
// when WithEarlyHints is not among opts.
func earlyHintLinksFor(opts []HandlerOption, refs assetRefs, mode ClientLoad) []string {
	var opt *earlyHintOption
	for _, o := range opts {
		if e, ok := o.(earlyHintOption); ok {
			opt = &e
		}
	}
	if opt == nil {
		return nil
	}
	var links []string
	if refs.loader != "" {
		links = appendPreloadLink(links, "/_fw/assets/"+refs.loader, "script", false, "")
	}
	if refs.wasmExec != "" {
		links = appendPreloadLink(links, "/_fw/assets/"+refs.wasmExec, "script", false, "")
	}
	// Mirrors the preload in the document head: the module is hinted only where
	// the document preloads it, so the hint and the preload always agree.
	if refs.wasm != "" && mode == LoadEager {
		links = appendPreloadLink(links, "/_fw/assets/"+refs.wasm, "fetch", true, "low")
	}
	for _, h := range opt.hints {
		links = appendPreloadLink(links, h.Href, h.As, h.CrossOrigin, "")
	}
	return links
}

// appendPreloadLink appends one Link value when href and as pass validation.
func appendPreloadLink(links []string, href, as string, crossOrigin bool, priority string) []string {
	if !validPreloadHref(href) || !validPreloadAs(as) {
		return links
	}
	var b strings.Builder
	b.WriteString("<")
	b.WriteString(href)
	b.WriteString(">; rel=preload; as=")
	b.WriteString(as)
	if crossOrigin {
		b.WriteString(`; crossorigin="anonymous"`)
	}
	if priority != "" {
		b.WriteString("; fetchpriority=")
		b.WriteString(priority)
	}
	return append(links, b.String())
}

// validPreloadHref accepts a same-origin absolute path made of RFC 3986 path,
// query and fragment characters only. Nothing that could end the Link value or
// start a new header line passes: no space, quote, angle bracket, backslash or
// control character, and no protocol-relative "//" form.
func validPreloadHref(s string) bool {
	if len(s) == 0 || len(s) > 2048 || s[0] != '/' || (len(s) > 1 && s[1] == '/') {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("-._~!$&'()*+,;=:@%/?#[]", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// validPreloadAs accepts the preload destinations a document has a use for.
func validPreloadAs(s string) bool {
	switch s {
	case "script", "style", "font", "image", "fetch", "audio", "video":
		return true
	}
	return false
}

// earlyHintWriter sends the hints when the document's final status is known. It
// sits beneath cacheControlWriter, so the status it sees is the one the page
// commits. A 200 gets the Link headers, and on HTTP/2 and later a 103 that
// carries them. Every other status passes through unchanged.
type earlyHintWriter struct {
	http.ResponseWriter
	links       []string
	hint103     bool
	wroteHeader bool
}

// newEarlyHintWriter wraps w for one GET document request.
func newEarlyHintWriter(w http.ResponseWriter, r *http.Request, links []string) *earlyHintWriter {
	return &earlyHintWriter{ResponseWriter: w, links: links, hint103: r.ProtoMajor >= 2}
}

// WriteHeader adds the hints to a 200 and forwards the status. Informational
// codes are forwarded without taking the final status.
func (w *earlyHintWriter) WriteHeader(code int) {
	if isInformational(code) {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	if code == http.StatusOK && len(w.links) > 0 {
		for _, l := range w.links {
			w.Header().Add("Link", l)
		}
		if w.hint103 {
			w.ResponseWriter.WriteHeader(http.StatusEarlyHints)
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

// Write commits an implicit 200 through WriteHeader first, so a streamed body
// still gets the hints.
func (w *earlyHintWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

// Flush commits the status before flushing, the same as Write.
func (w *earlyHintWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the connection's writer.
func (w *earlyHintWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
