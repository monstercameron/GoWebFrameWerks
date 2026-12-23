//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/routerbridge"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// SSRMode configures how the HTTP handler renders page requests.
type SSRMode uint8

const (
	// SSRStream renders the shell and streams deferred Suspense chunks before </body> (default).
	SSRStream SSRMode = iota
	// SSRBuffered buffers the entire SSR HTML document before writing the response.
	SSRBuffered
	// SSRCSR serves a minimal CSR shell without executing route components on the server.
	SSRCSR
)

// COEPMode configures the Cross-Origin-Embedder-Policy header when
// WithCrossOriginIsolation is enabled.
type COEPMode uint8

const (
	// COEPCredentialless emits Cross-Origin-Embedder-Policy: credentialless (default).
	COEPCredentialless COEPMode = iota
	// COEPRequireCorp emits Cross-Origin-Embedder-Policy: require-corp.
	COEPRequireCorp
)

// RenderResult holds the buffered output of App.RenderToString.
type RenderResult struct {
	Status   int
	Headers  http.Header
	HTML     string
	CSS      string
	BootJSON []byte
	// shell marks the data-free fallback of WithSSRShellFallback.
	shell bool
}

// Observer receives SSR lifecycle callbacks for tracing and metrics.
type Observer interface {
	OnRenderStart(ctx context.Context, path string, streaming bool) context.Context
	OnRenderEnd(ctx context.Context, status int, dur time.Duration, err error)
}

// EscapeBootJSON escapes JSON bytes for safe embedding inside an HTML <script>
// element, neutralizing <, >, &, U+2028, and U+2029 to prevent </script> XSS.
func EscapeBootJSON(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	start := 0
	for i := 0; i < len(raw); {
		c := raw[i]
		var esc string
		step := 1
		switch c {
		case '<':
			esc = `\u003c`
		case '>':
			esc = `\u003e`
		case '&':
			esc = `\u0026`
		case 0xe2:
			if i+2 < len(raw) && raw[i+1] == 0x80 {
				if raw[i+2] == 0xa8 {
					esc = `\u2028`
					step = 3
				} else if raw[i+2] == 0xa9 {
					esc = `\u2029`
					step = 3
				}
			}
		}
		if esc != "" {
			if i > start {
				b.Write(raw[start:i])
			}
			b.WriteString(esc)
			i += step
			start = i
			continue
		}
		i++
	}
	if start < len(raw) {
		b.Write(raw[start:])
	}
	return b.String()
}

type ssrPendingSuspense struct {
	id    int
	scope string
	node  *view.SuspenseNode
	ctx   context.Context
	sink  *css.Sink
	hc    *head.Collector
}

type ssrRenderer struct {
	app                 *App
	sink                *css.Sink
	hc                  *head.Collector
	portalSlots         map[string]*strings.Builder
	scopePrefix         string
	nextChildIdx        int
	whenPriority        int
	nextPortalID        int
	nextAwaitIdx        int
	inRawText           bool
	rawTextTag          string
	streaming           bool
	suspenseMu          *sync.Mutex
	nextSuspense        *int
	pendingChunks       *[]ssrPendingSuspense
	inSuspense          bool
	suspenseHit         *bool
	track               *rx.Track
	chunkErr            error
	rejectDocumentNodes bool
	chunkCSS            *[]cssChunkRule
	chunkCSSSeen        map[string]struct{}

	// inBoundSelect and boundSelectVal describe the <select> whose children are
	// being rendered: the option matching boundSelectVal gets selected.
	inBoundSelect  bool
	boundSelectVal string
}

func newSSRRenderer(
	app *App,
	sink *css.Sink,
	hc *head.Collector,
	portalSlots map[string]*strings.Builder,
	streaming bool,
) *ssrRenderer {
	var mu sync.Mutex
	var susID int
	return &ssrRenderer{
		app:          app,
		sink:         sink,
		hc:           hc,
		portalSlots:  portalSlots,
		streaming:    streaming,
		suspenseMu:   &mu,
		nextSuspense: &susID,
	}
}

func (r *ssrRenderer) fork(scope string) *ssrRenderer {
	return &ssrRenderer{
		app:           r.app,
		sink:          r.sink,
		hc:            r.hc,
		portalSlots:   r.portalSlots,
		scopePrefix:   scope,
		whenPriority:  r.whenPriority,
		inRawText:     r.inRawText,
		rawTextTag:    r.rawTextTag,
		streaming:     r.streaming,
		suspenseMu:    r.suspenseMu,
		nextSuspense:  r.nextSuspense,
		pendingChunks: r.pendingChunks,
		inSuspense:    r.inSuspense,
		suspenseHit:   r.suspenseHit,
		track:         r.track,
		chunkCSS:      r.chunkCSS,
		chunkCSSSeen:  r.chunkCSSSeen,
	}
}

func (r *ssrRenderer) trackOrUntracked() *rx.Track {
	if r.track != nil {
		return r.track
	}
	return rx.Untracked()
}

func (r *ssrRenderer) recordCSS(entries []view.StyleRuleEntry) {
	if r.sink != nil {
		r.sink.AddEntries(entries)
	}
	if r.chunkCSS == nil || len(entries) == 0 {
		return
	}
	for _, e := range entries {
		if e.Hash == "" || e.CSS == "" {
			continue
		}
		if _, exists := r.chunkCSSSeen[e.Hash]; exists {
			continue
		}
		r.chunkCSSSeen[e.Hash] = struct{}{}
		layer := e.Layer
		if layer == "" {
			layer = css.LayerBase.String()
		}
		*r.chunkCSS = append(*r.chunkCSS, cssChunkRule{
			Hash:  e.Hash,
			Layer: layer,
			Rule:  css.EscapeCSS(e.CSS),
		})
	}
}

func (r *ssrRenderer) nextScope() string {
	idx := r.nextChildIdx
	r.nextChildIdx++
	if r.scopePrefix == "" {
		return strconv.Itoa(idx)
	}
	return r.scopePrefix + "." + strconv.Itoa(idx)
}

func (r *ssrRenderer) allocSuspenseID() int {
	r.suspenseMu.Lock()
	defer r.suspenseMu.Unlock()
	*r.nextSuspense++
	return *r.nextSuspense
}

// RenderNodeSSR renders a view.Node tree to HTML while collecting CSS rules into
// sink, <head> directives into hc, and PortalNode output into portalSlots.
// If ctx carries a non-empty *rx.PersistBag, the serialized state is emitted
// at the end of the rendered output as <script type="application/json" id="__fw_persist__">.
//
// RenderNodeSSR exists only in native builds (//go:build !js || !wasm). The
// js/wasm build has a stub with the same signature that panics with
// FW-APP-INVALID-CONFIG, so a package that also builds for Wasm compiles
// unchanged. Any file that calls it needs the same build constraint as its
// callers, for example //go:build !js || !wasm on a test file.
func RenderNodeSSR(
	ctx context.Context,
	node h.Node,
	sink *css.Sink,
	hc *head.Collector,
	portalSlots map[string]*strings.Builder,
) string {
	r := newSSRRenderer(nil, sink, hc, portalSlots, false)
	var b strings.Builder
	r.renderNode(ctx, &b, node)
	appendPersistScript(&b, ctx)
	return b.String()
}

func formatPersistScript(ctx context.Context) string {
	bag, ok := rx.PersistBagFromContext(ctx)
	if !ok || bag.Len() == 0 {
		return ""
	}
	return `<script type="application/json" id="__fw_persist__">` + EscapeBootJSON([]byte(bag.EncodeWire())) + `</script>`
}

func appendPersistScript(b *strings.Builder, ctx context.Context) {
	if s := formatPersistScript(ctx); s != "" {
		b.WriteString(s)
	}
}

func injectPersistScriptAtEnd(html string, ctx context.Context) string {
	s := formatPersistScript(ctx)
	if s == "" {
		return html
	}
	// Place state script at the end of <body> (Qwik 2 style: UI HTML streams/paints first).
	// Use ASCII case-folding on original byte offsets: strings.ToLower changes UTF-8
	// byte lengths for runes like U+0130 and U+212A, which would misplace the script
	// or split a multi-byte UTF-8 sequence.
	idx := lastIndexFoldASCII(html, "</body>")
	if idx >= 0 {
		return html[:idx] + s + html[idx:]
	}
	return html + s
}

func isVoidTag(tag string) bool {
	switch strings.ToLower(tag) {
	case "area", "base", "br", "col", "embed", "hr", "img", "input",
		"link", "meta", "param", "source", "track", "wbr":
		return true
	default:
		return false
	}
}

func isRCDATAOrRAWTEXT(tag string) bool {
	switch strings.ToLower(tag) {
	case "textarea", "title", "option", "style", "script":
		return true
	default:
		return false
	}
}

func rawTextElementTag(tag string) string {
	switch strings.ToLower(tag) {
	case "script":
		return "script"
	case "style":
		return "style"
	default:
		return ""
	}
}

func equalFoldASCII(a, lowerB string) bool {
	if len(a) != len(lowerB) {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerB[i] {
			return false
		}
	}
	return true
}

// writeSafeRAWTEXT writes text inside HTML RAWTEXT elements (<script>, <style>)
// without HTML-entity escaping, neutralizing only closing-tag breakouts
// (</script or </style, ASCII case-insensitive) by inserting a backslash before '/'.
func writeSafeRAWTEXT(b *strings.Builder, s, tag string) {
	if s == "" {
		return
	}
	tlen := len(tag)
	start := 0
	for i := 0; i+2+tlen <= len(s); i++ {
		if s[i] == '<' && s[i+1] == '/' && equalFoldASCII(s[i+2:i+2+tlen], tag) {
			b.WriteString(s[start : i+1])
			b.WriteByte('\\')
			start = i + 1
			i += 1 + tlen
		}
	}
	if start < len(s) {
		b.WriteString(s[start:])
	}
}

func childOwnerCtx(ctx context.Context) (context.Context, *rx.Owner) {
	if ctx == nil {
		ctx = context.Background()
	}
	parent, ok := rx.OwnerFromContext(ctx)
	if !ok || parent == nil {
		return rx.NewRootContext(ctx)
	}
	child := parent.NewChild()
	return rx.WithOwner(ctx, child), child
}

func httpStatusForRenderErr(current int, err error) int {
	if err == nil {
		return current
	}
	var hs interface{ HTTPStatus() int }
	if errors.As(err, &hs) && hs.HTTPStatus() > 0 {
		return hs.HTTPStatus()
	}
	if current == http.StatusOK {
		return http.StatusInternalServerError
	}
	return current
}

// RenderToString executes SSR for r and returns the complete buffered HTML document.
func (a *App) RenderToString(ctx context.Context, r *http.Request) (RenderResult, error) {
	// Guard nil receiver before dereferencing a.buildHash so request paths return
	// a coded FW-CONC-PANIC error instead of crashing with a nil-pointer panic.
	if a == nil {
		return RenderResult{}, errcode.New(errcode.ConcPanic, "app is nil", nil)
	}
	return a.renderToStringWithOpts(ctx, r, "", assetRefs{buildHash: a.buildHash})
}

func (a *App) renderToStringWithOpts(ctx context.Context, r *http.Request, nonce string, assets assetRefs) (RenderResult, error) {
	if a == nil {
		return RenderResult{}, errcode.New(errcode.ConcPanic, "app is nil", nil)
	}
	if a.mux != nil && a.mux.HashMode() {
		return RenderResult{}, errcode.New(errcode.RouterHashWithSSR, "", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	renderStart := time.Now()
	reqCtx, rootOwner := rx.NewRootContext(ctx)
	reqCtx = withRequest(reqCtx, r)
	rxinternal.EnableBootRecording(rootOwner.Runtime())
	defer rootOwner.Dispose()
	rxinternal.DeferEffects(rootOwner.Runtime(), true)
	if _, ok := rx.PersistBagFromContext(reqCtx); !ok {
		reqCtx = rx.WithPersistBag(reqCtx, rx.NewPersistBag())
	}

	locale, dir := a.negotiateLocale(r)
	reqCtx = i18n.WithLocale(reqCtx, locale)
	if a.i18nCfg.Bundle != nil {
		reqCtx = i18n.WithBundle(reqCtx, a.i18nCfg.Bundle)
	}
	if a.flagsProv != nil {
		reqCtx = flags.WithProvider(reqCtx, a.flagsProv)
	}

	hdrBuf := rpc.NewSSRHeaderBuffer()
	host := ""
	if r != nil {
		host = r.Host
	}
	reqCtx = rpc.WithSSRHeaders(reqCtx, hdrBuf, host)
	if a.hasRPCProvider() {
		reqCtx = rpc.WithSSRDispatch(reqCtx, a.RPCRegistry(), r)
	}
	reqCtx = a.applySetup(reqCtx)

	rawURL := "/"
	if r != nil && r.URL != nil {
		rawURL = r.URL.RequestURI()
		if rawURL == "" {
			rawURL = "/"
		}
	}

	if a.mux == nil {
		return RenderResult{}, errcode.New(errcode.ConcPanic, "router mux is nil", nil)
	}
	matchRes, err := a.mux.Resolve(reqCtx, rawURL)
	if err != nil {
		return RenderResult{}, err
	}
	if matchRes.Redirect != nil {
		hdrs := make(http.Header)
		hdrBuf.FlushTo(hdrs)
		hdrs.Set("Location", matchRes.Redirect.Target)
		return RenderResult{
			Status:  matchRes.Redirect.Status,
			Headers: hdrs,
		}, nil
	}

	if matchRes.Context != nil {
		matchRes.Context.SetCodec(jsonCodec{})
		reqCtx = router.WithContext(reqCtx, matchRes.Context)
	}
	var run *ssrRun
	if !matchRes.Denied && !matchRes.NotFound {
		var admitErr error
		preAdmit := reqCtx
		reqCtx, run, admitErr = a.beginSSRRoute(reqCtx, r, matchRes.Location.Pattern, renderStart, false)
		if admitErr != nil {
			var oe *ssrOverloadError
			if errors.As(admitErr, &oe) && oe.shell {
				// The deadline-bound context may already be expired: render the
				// shell from the request context, and never run a loader.
				hdrs := make(http.Header)
				hdrs.Set("Cache-Control", "no-store")
				return RenderResult{
					Status:  http.StatusOK,
					Headers: hdrs,
					HTML:    a.renderCSRShell(preAdmit, r, nonce, assets),
					shell:   true,
				}, nil
			}
			return RenderResult{}, admitErr
		}
		defer run.end()
	}
	loadStart := time.Now()
	routerbridge.EnableLayoutOutlets(matchRes)
	shellNode, renderErr := matchRes.Render(reqCtx)
	run.loaded(loadStart)
	if renderErr != nil && !matchRes.Denied {
		a.reportError(reqCtx, renderErr)
	}

	status := matchRes.Status
	if status == 0 {
		status = http.StatusOK
	}
	status = httpStatusForRenderErr(status, renderErr)

	sink := css.NewSink(a.inlineGlobalCSS()...)
	hc := head.NewCollector()
	portalSlots := make(map[string]*strings.Builder)
	r1 := newSSRRenderer(a, sink, hc, portalSlots, false)
	var shellBuf strings.Builder
	r1.renderNode(reqCtx, &shellBuf, shellNode)
	status = httpStatusForRenderErr(status, r1.chunkErr)

	cssText := sink.Render()
	bootBytes := a.buildBootJSON(reqCtx, matchRes, status, sink.Hashes(), locale, assets.buildHash)

	reqID := RequestIDFromContext(reqCtx)
	if reqID == "" && r != nil {
		reqID = sanitizeRequestIDIfValid(r.Header.Get(HeaderFWRequestID))
		if reqID != "" {
			reqCtx = WithRequestID(reqCtx, reqID)
		}
	}
	slots := a.buildDocumentSlots(locale, dir, nonce, hc, cssText, shellBuf.String(), bootBytes, assets, "", reqID)
	docNode := a.resolveDocumentFunc()(reqCtx, slots)

	r2 := newSSRRenderer(a, nil, nil, portalSlots, false)
	var docBuf strings.Builder
	docBuf.WriteString("<!DOCTYPE html>")
	r2.renderNode(reqCtx, &docBuf, docNode)

	hdrs := make(http.Header)
	hdrBuf.FlushTo(hdrs)

	return RenderResult{
		Status:   status,
		Headers:  hdrs,
		HTML:     injectPersistScriptAtEnd(docBuf.String(), reqCtx),
		CSS:      cssText,
		BootJSON: bootBytes,
	}, nil
}

func (a *App) negotiateLocale(r *http.Request) (locale, dir string) {
	if !a.hasI18n {
		return "en", "ltr"
	}
	var urlPath, cookieVal, acceptLang string
	if r != nil {
		// A locale that outer middleware bound on the request context (for
		// example a per-language route wrapper) is the route's locale, so
		// <html lang> and dir follow it instead of the negotiation below.
		if loc, ok := i18n.BoundLocale(r.Context()); ok {
			return loc, i18n.Dir(loc)
		}
		if r.URL != nil {
			urlPath = r.URL.Path
		}
		acceptLang = r.Header.Get("Accept-Language")
		if a.i18nCfg.CookieName != "" {
			if c, err := r.Cookie(a.i18nCfg.CookieName); err == nil {
				cookieVal = c.Value
			}
		}
	}
	return i18n.Negotiate(urlPath, cookieVal, acceptLang, a.i18nCfg)
}
