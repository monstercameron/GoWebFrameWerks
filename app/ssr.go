//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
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
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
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

type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error)        { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, dst any) error { return json.Unmarshal(data, dst) }

type bootPayload struct {
	V         int             `json:"v"`
	Build     string          `json:"build"`
	Config    bootConfig      `json:"config"`
	Route     bootRoute       `json:"route"`
	Resources map[string]any  `json:"resources"`
	CSS       []string        `json:"css"`
	Locale    string          `json:"locale"`
	Flags     map[string]bool `json:"flags,omitempty"`
}

type bootConfig struct {
	ViewTransitions bool `json:"viewTransitions"`
	HashMode        bool `json:"hashMode"`
}

type bootRoute struct {
	Pattern string            `json:"pattern"`
	Path    string            `json:"path"`
	Status  int               `json:"status"`
	Params  map[string]string `json:"params,omitempty"`
	Loaders map[string]any    `json:"loaders,omitempty"`
}

type assetRefs struct {
	buildHash string
	wasm      string
	wasmExec  string
	loader    string
	sri       map[string]string
	sizes     map[string]int64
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

func (r *ssrRenderer) renderNode(ctx context.Context, b *strings.Builder, node h.Node) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return

	case view.TextNode:
		if r.rawTextTag != "" {
			writeSafeRAWTEXT(b, n.Content, r.rawTextTag)
		} else {
			writeFastEscapedAttr(b, n.Content)
		}
	case *view.TextNode:
		if n != nil {
			if r.rawTextTag != "" {
				writeSafeRAWTEXT(b, n.Content, r.rawTextTag)
			} else {
				writeFastEscapedAttr(b, n.Content)
			}
		}

	case view.RawHTMLNode:
		b.WriteString(n.HTML)
	case *view.RawHTMLNode:
		if n != nil {
			b.WriteString(n.HTML)
		}

	case *view.BindTextNode:
		if n == nil {
			return
		}
		var val string
		if n.Eval != nil {
			val = n.Eval(rx.Untracked())
		}
		if r.inRawText {
			if r.rawTextTag != "" {
				writeSafeRAWTEXT(b, val, r.rawTextTag)
			} else {
				writeFastEscapedAttr(b, val)
			}
			return
		}
		scope := r.nextScope()
		b.WriteString("<!--$")
		b.WriteString(scope)
		b.WriteString("-->")
		writeFastEscapedAttr(b, val)
		b.WriteString("<!--/")
		b.WriteString(scope)
		b.WriteString("-->")

	case *view.BindIntNode:
		if n == nil {
			return
		}
		var val int
		if n.Eval != nil {
			val = n.Eval(rx.Untracked())
		}
		s := strconv.Itoa(val)
		if r.inRawText {
			b.WriteString(s)
			return
		}
		scope := r.nextScope()
		b.WriteString("<!--$")
		b.WriteString(scope)
		b.WriteString("-->")
		b.WriteString(s)
		b.WriteString("<!--/")
		b.WriteString(scope)
		b.WriteString("-->")

	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				if r.rejectDocumentNodes {
					r.chunkErr = errcode.New(errcode.AppInvalidConfig, "document-only node is unsupported in fragment rendering", nil)
					return
				}
				if r.hc != nil {
					r.hc.Add(hd)
				}
				continue
			}
			if child, ok := item.(view.Node); ok {
				r.renderNode(ctx, b, child)
			}
		}

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return
		}
		r.renderElement(ctx, b, n)

	case *view.CondNode:
		if n == nil {
			return
		}
		scope := r.nextScope()
		if !r.inRawText {
			b.WriteString("<!--$")
			b.WriteString(scope)
			b.WriteString("-->")
		}
		cond := false
		if n.When != nil {
			cond = n.When(r.trackOrUntracked())
		}
		childCtx, childOwner := childOwnerCtx(ctx)
		sub := r.fork(scope)
		if cond && n.Then != nil {
			sub.renderNode(childCtx, b, n.Then(childCtx))
		} else if !cond && n.Otherwise != nil {
			sub.renderNode(childCtx, b, n.Otherwise(childCtx))
		}
		if sub.chunkErr != nil && r.chunkErr == nil {
			r.chunkErr = sub.chunkErr
		}
		if childOwner != nil && !r.inSuspense {
			childOwner.Dispose()
		}
		if !r.inRawText {
			b.WriteString("<!--/")
			b.WriteString(scope)
			b.WriteString("-->")
		}

	case *view.SwitchNode:
		if n == nil {
			return
		}
		scope := r.nextScope()
		if !r.inRawText {
			b.WriteString("<!--$")
			b.WriteString(scope)
			b.WriteString("-->")
		}
		if n.Eval != nil {
			_, renderFn := n.Eval(r.trackOrUntracked())
			if renderFn != nil {
				childCtx, childOwner := childOwnerCtx(ctx)
				sub := r.fork(scope)
				sub.renderNode(childCtx, b, renderFn(childCtx))
				if sub.chunkErr != nil && r.chunkErr == nil {
					r.chunkErr = sub.chunkErr
				}
				if childOwner != nil && !r.inSuspense {
					childOwner.Dispose()
				}
			}
		}
		if !r.inRawText {
			b.WriteString("<!--/")
			b.WriteString(scope)
			b.WriteString("-->")
		}

	case *view.ForNode:
		if n == nil {
			return
		}
		scope := r.nextScope()
		if !r.inRawText {
			b.WriteString("<!--$")
			b.WriteString(scope)
			b.WriteString("-->")
		}
		if n.Rows != nil {
			rows := n.Rows(r.trackOrUntracked())
			for _, row := range rows {
				escKey := url.QueryEscape(row.Key)
				if !r.inRawText {
					b.WriteString("<!--$")
					b.WriteString(scope)
					b.WriteString(":K:")
					b.WriteString(escKey)
					b.WriteString("-->")
				}
				if row.Render != nil {
					rowCtx, rowOwner := childOwnerCtx(ctx)
					sub := r.fork(scope + ":K:" + escKey)
					sub.renderNode(rowCtx, b, row.Render(rowCtx))
					if sub.chunkErr != nil && r.chunkErr == nil {
						r.chunkErr = sub.chunkErr
					}
					if rowOwner != nil && !r.inSuspense {
						rowOwner.Dispose()
					}
				}
				if !r.inRawText {
					b.WriteString("<!--/")
					b.WriteString(scope)
					b.WriteString(":K-->")
				}
			}
		}
		if !r.inRawText {
			b.WriteString("<!--/")
			b.WriteString(scope)
			b.WriteString("-->")
		}

	case *view.ErrorBoundaryNode:
		if n == nil {
			return
		}
		scope := r.nextScope()
		if !r.inRawText {
			b.WriteString("<!--$eb:")
			b.WriteString(scope)
			b.WriteString("-->")
		}
		childCtx, childOwner := childOwnerCtx(ctx)
		var caughtErr error
		if childOwner != nil {
			childOwner.SetErrorHandler(func(err error) bool {
				caughtErr = err
				return true
			})
		}
		var childBuf strings.Builder
		var subChunkErr error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					pe := &PanicError{Value: rec, Stack: captureStack()}
					caughtErr = pe
					if r.app != nil && r.app.onError != nil {
						r.app.onError(ctx, pe)
					}
				}
			}()
			if n.Child != nil {
				sub := r.fork(scope)
				sub.renderNode(childCtx, &childBuf, n.Child(childCtx))
				subChunkErr = sub.chunkErr
			}
		}()
		if caughtErr == nil && subChunkErr != nil {
			caughtErr = subChunkErr
		}
		if childOwner != nil {
			childOwner.SetErrorHandler(nil)
			if !r.inSuspense || caughtErr != nil {
				childOwner.Dispose()
			}
		}
		if caughtErr != nil {
			if n.Fallback != nil {
				sub := r.fork(scope)
				sub.renderNode(ctx, b, n.Fallback(caughtErr, func() {}))
				if sub.chunkErr != nil && r.chunkErr == nil {
					r.chunkErr = sub.chunkErr
				}
			}
		} else {
			b.WriteString(childBuf.String())
		}
		if !r.inRawText {
			b.WriteString("<!--/$eb:")
			b.WriteString(scope)
			b.WriteString("-->")
		}

	case *view.PortalNode:
		if n == nil {
			return
		}
		r.nextPortalID++
		pid := r.nextPortalID
		scope := r.nextScope()
		var pBuf strings.Builder
		if n.Child != nil {
			childCtx, childOwner := childOwnerCtx(ctx)
			sub := r.fork(scope)
			sub.renderNode(childCtx, &pBuf, n.Child(childCtx))
			if sub.chunkErr != nil && r.chunkErr == nil {
				r.chunkErr = sub.chunkErr
			}
			if childOwner != nil {
				childOwner.Dispose()
			}
		}
		if r.portalSlots != nil && n.TargetSelector != "" {
			target := strings.TrimPrefix(n.TargetSelector, "#")
			slot, ok := r.portalSlots[target]
			if !ok {
				slot = &strings.Builder{}
				r.portalSlots[target] = slot
			}
			slot.WriteString("<!--$p:")
			slot.WriteString(scope)
			slot.WriteString("-->")
			slot.WriteString(pBuf.String())
			slot.WriteString("<!--/$p:")
			slot.WriteString(scope)
			slot.WriteString("-->")
		}
		if !r.inRawText {
			b.WriteString("<!--$portal:")
			b.WriteString(strconv.Itoa(pid))
			b.WriteString("-->")
		}

	case *view.PortalSlotNode:
		if n == nil || n.ID == "" {
			return
		}
		b.WriteString(`<div id="`)
		writeFastEscapedAttr(b, n.ID)
		b.WriteString(`" data-fw-portal-slot="`)
		writeFastEscapedAttr(b, n.ID)
		b.WriteString(`">`)
		if r.portalSlots != nil {
			if slot, ok := r.portalSlots[n.ID]; ok && slot != nil {
				b.WriteString(slot.String())
			}
		}
		b.WriteString(`</div>`)

	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return
		}
		awaitID := r.nextAwaitIdx
		r.nextAwaitIdx++
		awKey := "aw:" + r.scopePrefix + ":" + strconv.Itoa(awaitID)
		ready, err, resolved := n.Poll(ctx, r.trackOrUntracked())
		if err != nil {
			if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil && owner.ReportError(err) {
				if r.chunkCSS == nil && r.app != nil && r.app.onError != nil {
					r.app.onError(ctx, err)
				}
				return
			}
			if r.chunkCSS == nil && r.app != nil && r.app.onError != nil {
				r.app.onError(ctx, err)
			}
			if r.chunkErr == nil {
				r.chunkErr = err
			}
			return
		}
		if ready {
			if !r.inRawText {
				b.WriteString("<!--$")
				b.WriteString(awKey)
				b.WriteString("-->")
			}
			r.renderNode(ctx, b, resolved)
			if !r.inRawText {
				b.WriteString("<!--/$")
				b.WriteString(awKey)
				b.WriteString("-->")
			}
			return
		}
		if r.inSuspense && r.suspenseHit != nil {
			*r.suspenseHit = true
		}

	case *view.SuspenseNode:
		if n == nil {
			return
		}
		r.renderSuspense(ctx, b, n)
	}
}

func (r *ssrRenderer) renderSuspense(ctx context.Context, b *strings.Builder, n *view.SuspenseNode) {
	scope := r.nextScope()
	if n.Child == nil {
		return
	}
	if !r.inRawText {
		b.WriteString("<!--$sus:")
		b.WriteString(scope)
		b.WriteString("-->")
		defer func() {
			b.WriteString("<!--/$sus:")
			b.WriteString(scope)
			b.WriteString("-->")
		}()
	}
	var pending bool
	var childBuf strings.Builder
	sub := r.fork(scope)
	sub.inSuspense = true
	sub.suspenseHit = &pending
	childCtx, childOwner := childOwnerCtx(ctx)
	queued := false
	if childOwner != nil {
		defer func() {
			if !queued {
				childOwner.Dispose()
			}
		}()
	}
	childNode := n.Child(childCtx)
	sub.renderNode(childCtx, &childBuf, childNode)

	if sub.chunkErr != nil {
		if r.chunkErr == nil {
			r.chunkErr = sub.chunkErr
		}
		if !r.streaming {
			r.renderNode(ctx, b, n.Fallback)
			return
		}
	}

	if !pending {
		b.WriteString(childBuf.String())
		return
	}

	if r.streaming && r.pendingChunks != nil {
		id := r.allocSuspenseID()
		b.WriteString(`<div data-fw-suspense="`)
		b.WriteString(strconv.Itoa(id))
		b.WriteString(`">`)
		r.renderNode(ctx, b, n.Fallback)
		b.WriteString(`</div>`)
		queued = true
		*r.pendingChunks = append(*r.pendingChunks, ssrPendingSuspense{
			id:    id,
			scope: scope,
			node:  n,
			ctx:   childCtx,
			sink:  r.sink,
			hc:    r.hc,
		})
		return
	}

	// Buffered SSR: wait briefly for pending resources to resolve before falling back.
	if resolvedHTML, syncErr, ok := r.awaitSuspenseSync(childCtx, scope, childNode, 5*time.Second); ok {
		b.WriteString(resolvedHTML)
		return
	} else if syncErr != nil && r.chunkErr == nil {
		r.chunkErr = syncErr
	}
	r.renderNode(ctx, b, n.Fallback)
}

type syncSuspenseOutcome struct {
	html string
	err  error
}

func (r *ssrRenderer) awaitSuspenseSync(ctx context.Context, scope string, childNode h.Node, timeout time.Duration) (string, error, bool) {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	done := make(chan syncSuspenseOutcome, 1)
	var once sync.Once

	rx.WatchSync(waitCtx, func(t *rx.Track) {
		defer func() {
			if rec := recover(); rec != nil {
				pe := &PanicError{Value: rec, Stack: captureStack()}
				if r.app != nil && r.app.onError != nil {
					r.app.onError(waitCtx, pe)
				}
				once.Do(func() {
					done <- syncSuspenseOutcome{err: pe}
				})
			}
		}()
		var pending bool
		var buf strings.Builder
		sub := r.fork(scope)
		sub.inSuspense = true
		sub.suspenseHit = &pending
		chunkErr := sub.renderNodeWithTrack(waitCtx, &buf, childNode, t)
		if chunkErr != nil {
			once.Do(func() {
				done <- syncSuspenseOutcome{err: chunkErr}
			})
			return
		}
		if !pending {
			once.Do(func() {
				done <- syncSuspenseOutcome{html: buf.String()}
			})
		}
	})

	select {
	case out := <-done:
		if out.err != nil {
			return "", out.err, false
		}
		return out.html, nil, true
	case <-waitCtx.Done():
		return "", waitCtx.Err(), false
	}
}

func (r *ssrRenderer) renderNodeWithTrack(ctx context.Context, b *strings.Builder, node h.Node, t *rx.Track) error {
	prevTrack := r.track
	prevErr := r.chunkErr
	r.track = t
	r.chunkErr = nil
	r.renderNode(ctx, b, node)
	err := r.chunkErr
	r.track = prevTrack
	r.chunkErr = prevErr
	return err
}

type renderedAttr struct {
	name    string
	value   string
	isBool  bool
	present bool
}

func isValidHTMLTag(tag string) bool {
	if len(tag) == 0 {
		return false
	}
	c0 := tag[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z')) {
		return false
	}
	for i := 1; i < len(tag); i++ {
		c := tag[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func isValidHTMLAttrName(name string) bool {
	if len(name) == 0 {
		return false
	}
	c0 := name[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || c0 == '_' || c0 == ':') {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == ':' || c == '-') {
			return false
		}
	}
	return true
}

func containsBindTextOrInt(node view.Node) bool {
	switch n := node.(type) {
	case *view.BindTextNode:
		return n != nil
	case *view.BindIntNode:
		return n != nil
	case *view.CondNode:
		return n != nil
	case *view.SwitchNode:
		return n != nil
	case *view.ForNode:
		return n != nil
	case *view.ErrorBoundaryNode:
		return n != nil
	case *view.SuspenseNode:
		return n != nil
	case *view.AwaitNode:
		return n != nil
	case *view.FragmentNode:
		if n == nil {
			return false
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok && containsBindTextOrInt(child) {
				return true
			}
		}
	}
	return false
}

func (r *ssrRenderer) renderElement(ctx context.Context, b *strings.Builder, el *view.ElementNode) {
	if !isValidHTMLTag(el.Tag) {
		return
	}
	// A nested <script>/<style> inside a script or style raw-text element would
	// terminate the outer element at its own end tag, so it is never rendered.
	if r.rawTextTag != "" && rawTextElementTag(el.Tag) != "" {
		return
	}
	var (
		attrs        []renderedAttr
		classes      []string
		staticStyles []view.StyleItem
		dynVars      []struct{ name, val string }
		children     []view.Node
		isDynamic    bool
		bindVal      string
		hasBindVal   bool
		bindSel      string
		hasBindSel   bool
	)

	appendAttr := func(name, val string, isBool, present bool) {
		if !isValidHTMLAttrName(name) {
			return
		}
		// Inline style attributes violate the strict CSP; styling goes through css.
		if strings.EqualFold(name, "style") {
			return
		}
		if strings.EqualFold(name, "class") {
			if val != "" {
				classes = append(classes, val)
			}
			return
		}
		for i := range attrs {
			// HTML attribute names are case-insensitive, so TITLE overrides title.
			if strings.EqualFold(attrs[i].name, name) {
				attrs[i].value = val
				attrs[i].isBool = isBool
				attrs[i].present = present
				return
			}
		}
		attrs = append(attrs, renderedAttr{name: name, value: val, isBool: isBool, present: present})
	}

	elWhenIdx := 0
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if !isValidHTMLAttrName(it.Name) || sanitize.IsBlockedAttr(it.Name) || equalFoldASCII(it.Name, "style") {
				continue
			}
			val := it.Value
			if !it.BypassURLSanitize {
				if strings.EqualFold(it.Name, "srcset") {
					val = sanitize.Srcset(val)
					if val == "" {
						continue
					}
				} else if sanitize.IsURLAttr(it.Name) {
					val, _ = sanitize.URL(val)
				}
			}
			// Animation values are not URL attributes, so BypassURLSanitize never exempts them.
			if isSVGAnimFastAttr(it.Name) {
				val = sanitizeFastSVGAnimValue(it.Name, val)
			}
			appendAttr(it.Name, val, it.Bool, it.Set)

		case view.DynamicAttr:
			isDynamic = true
			if !isValidHTMLAttrName(it.Name) || sanitize.IsBlockedAttr(it.Name) || equalFoldASCII(it.Name, "style") {
				continue
			}
			var val string
			if it.Eval != nil {
				val = it.Eval(rx.Untracked())
			}
			if strings.EqualFold(it.Name, "srcset") {
				val = sanitize.Srcset(val)
				if val == "" {
					continue
				}
			} else if sanitize.IsURLAttr(it.Name) {
				val, _ = sanitize.URL(val)
			} else if isSVGAnimFastAttr(it.Name) {
				val = sanitizeFastSVGAnimValue(it.Name, val)
			}
			appendAttr(it.Name, val, false, it.KeepEmpty || val != "")

		case view.DynamicBoolAttr:
			isDynamic = true
			if !isValidHTMLAttrName(it.Name) || sanitize.IsBlockedAttr(it.Name) || equalFoldASCII(it.Name, "style") {
				continue
			}
			var on bool
			if it.Eval != nil {
				on = it.Eval(rx.Untracked())
			}
			appendAttr(it.Name, "", true, on)

		case view.BindValueItem:
			isDynamic = true
			if it.Peek != nil {
				bindVal = it.Peek()
				hasBindVal = true
				if !strings.EqualFold(el.Tag, "textarea") {
					appendAttr("value", bindVal, false, true)
				}
			}

		case view.BindCheckedItem:
			isDynamic = true
			if it.Peek != nil && it.Peek() {
				appendAttr("checked", "", true, true)
			}

		case view.BindSelectItem:
			isDynamic = true
			if it.Peek != nil {
				bindSel = it.Peek()
				hasBindSel = true
			}

		case view.BindFilesItem, view.EventHandler, view.RefBinding, view.MountHook, view.UnmountHook:
			isDynamic = true

		case view.StyleItem:
			staticStyles = append(staticStyles, it)

		case view.DynamicStyleItem:
			isDynamic = true
			entries := css.WithWhenSublayer(it.Entries, elWhenIdx)
			elWhenIdx++
			r.recordCSS(entries)
			if it.When != nil && it.When(rx.Untracked()) && it.ClassName != "" {
				classes = append(classes, it.ClassName)
			}

		case view.DynamicCSSVarItem:
			isDynamic = true
			var val string
			if it.Eval != nil {
				val = it.Eval(rx.Untracked())
			}
			dynVars = append(dynVars, struct{ name, val string }{name: it.VarName, val: val})

		case view.ExternalClassItem:
			if it.ClassName != "" {
				classes = append(classes, it.ClassName)
			}

		case view.HeadDirective:
			if r.rejectDocumentNodes {
				r.chunkErr = errcode.New(errcode.AppInvalidConfig, "document-only node is unsupported in fragment rendering", nil)
				continue
			}
			if r.hc != nil {
				r.hc.Add(it)
			}

		case view.Node:
			children = append(children, it)
		}
	}

	if len(staticStyles) > 0 {
		cls, entries := css.MergeSheets(staticStyles...)
		r.recordCSS(entries)
		if cls != "" {
			classes = append([]string{cls}, classes...)
		}
	}

	if !isDynamic && isRCDATAOrRAWTEXT(el.Tag) {
		for _, child := range children {
			if containsBindTextOrInt(child) {
				isDynamic = true
				break
			}
		}
	}

	var elScope string
	if isDynamic {
		elScope = r.nextScope()
		if len(dynVars) > 0 {
			for _, dv := range dynVars {
				if r.sink != nil {
					r.sink.AddVarRule(elScope, dv.name, dv.val)
				}
				if r.chunkCSS != nil {
					rule := css.EscapeCSS(`[data-fw="` + elScope + `"]{` + dv.name + `:` + dv.val + `}`)
					key := "var:" + elScope + "|" + dv.name
					if _, exists := r.chunkCSSSeen[key]; !exists {
						r.chunkCSSSeen[key] = struct{}{}
						*r.chunkCSS = append(*r.chunkCSS, cssChunkRule{
							Hash:  key,
							Layer: "",
							Rule:  rule,
						})
					}
				}
			}
		}
	}

	// Only a BindSelect-bound <select> (or a <select> nested in one) selects an
	// option; a plain nested <select> must not inherit the outer binding.
	prevBoundSel, prevBoundSelVal := r.inBoundSelect, r.boundSelectVal
	if strings.EqualFold(el.Tag, "select") {
		r.inBoundSelect, r.boundSelectVal = hasBindSel, bindSel
	} else if r.inBoundSelect && strings.EqualFold(el.Tag, "option") &&
		boundOptionSelected(attrs, children, r.boundSelectVal) {
		appendAttr("selected", "", true, true)
	}

	b.WriteByte('<')
	b.WriteString(el.Tag)
	if len(classes) > 0 {
		b.WriteString(` class="`)
		for i, cls := range classes {
			if i > 0 {
				b.WriteByte(' ')
			}
			writeFastEscapedAttr(b, cls)
		}
		b.WriteByte('"')
	}
	for _, a := range attrs {
		if !a.present {
			continue
		}
		b.WriteByte(' ')
		b.WriteString(a.name)
		if !a.isBool {
			b.WriteString(`="`)
			writeFastEscapedAttr(b, a.value)
			b.WriteByte('"')
		}
	}
	if isDynamic {
		b.WriteString(` data-fw="`)
		b.WriteString(elScope)
		b.WriteByte('"')
	}
	b.WriteByte('>')

	if isVoidTag(el.Tag) {
		return
	}

	prevRaw := r.inRawText
	prevRawTag := r.rawTextTag
	if isRCDATAOrRAWTEXT(el.Tag) {
		r.inRawText = true
	}
	if rt := rawTextElementTag(el.Tag); rt != "" {
		r.rawTextTag = rt
	}
	if isLFDroppedAfterStartTag(el.Tag) {
		// The HTML parser drops one LF right after these start tags. Content
		// is built first so an extra LF can be written when it starts with one,
		// which keeps the parsed text equal to the client path.
		var inner strings.Builder
		r.renderElementContent(ctx, &inner, el.Tag, children, hasBindVal, bindVal)
		if s := inner.String(); s != "" && s[0] == '\n' {
			b.WriteByte('\n')
		}
		b.WriteString(inner.String())
	} else {
		r.renderElementContent(ctx, b, el.Tag, children, hasBindVal, bindVal)
	}
	r.inRawText = prevRaw
	r.rawTextTag = prevRawTag
	r.inBoundSelect, r.boundSelectVal = prevBoundSel, prevBoundSelVal

	b.WriteString("</")
	b.WriteString(el.Tag)
	b.WriteByte('>')
}

// isLFDroppedAfterStartTag reports whether the HTML parser drops a LF that
// directly follows the start tag of tag.
func isLFDroppedAfterStartTag(tag string) bool {
	return strings.EqualFold(tag, "pre") || strings.EqualFold(tag, "listing") || strings.EqualFold(tag, "textarea")
}

// renderElementContent writes the content of an element: its children, then
// the bound value of a childless textarea.
func (r *ssrRenderer) renderElementContent(ctx context.Context, b *strings.Builder, tag string, children []view.Node, hasBindVal bool, bindVal string) {
	if len(children) == 1 && !r.inRawText && r.renderSoleBind(b, children[0]) {
		return
	}
	for _, child := range children {
		r.renderNode(ctx, b, child)
	}
	if hasBindVal && strings.EqualFold(tag, "textarea") && len(children) == 0 {
		writeFastEscapedAttr(b, bindVal)
	}
}

// renderSoleBind writes a bound text or int that is the only child of its
// element, and reports whether node is one. The element's end tag closes the
// slot, so only the opening marker is written: hydration needs it to find the
// slot by scope, and needs no closing marker to tell where the text stops.
func (r *ssrRenderer) renderSoleBind(b *strings.Builder, node view.Node) bool {
	var val string
	switch n := node.(type) {
	case *view.BindTextNode:
		if n == nil {
			return false
		}
		if n.Eval != nil {
			val = n.Eval(rx.Untracked())
		}
	case *view.BindIntNode:
		if n == nil {
			return false
		}
		var v int
		if n.Eval != nil {
			v = n.Eval(rx.Untracked())
		}
		val = strconv.Itoa(v)
	default:
		return false
	}
	b.WriteString("<!--$")
	b.WriteString(r.nextScope())
	b.WriteString("-->")
	writeFastEscapedAttr(b, val)
	return true
}

// boundOptionSelected reports whether an <option> is the one selected by a
// BindSelect value. The option value is its value attribute, or otherwise its
// static text with whitespace collapsed, as the browser computes it. Options
// with dynamic children are left unmarked because their text is not known here.
func boundOptionSelected(attrs []renderedAttr, children []view.Node, bound string) bool {
	for i := range attrs {
		if strings.EqualFold(attrs[i].name, "value") {
			return attrs[i].present && attrs[i].value == bound
		}
	}
	var text strings.Builder
	for _, c := range children {
		switch t := c.(type) {
		case view.TextNode:
			text.WriteString(t.Content)
		case *view.TextNode:
			if t == nil {
				continue
			}
			text.WriteString(t.Content)
		default:
			return false
		}
	}
	return strings.Join(strings.Fields(text.String()), " ") == bound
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

// bootResources drains the keyed Resource payloads that resolved on ctx's
// per-request Runtime so the client replays them instead of refetching.
// Payloads that are not valid JSON are skipped rather than corrupting __fw_boot.
func bootResources(ctx context.Context) map[string]any {
	out := map[string]any{}
	rt, _ := rx.RuntimeFromContext(ctx)
	if rt == nil {
		return out
	}
	for k, raw := range rxinternal.DrainBootRecords(rt) {
		if json.Valid(raw) {
			out[k] = json.RawMessage(raw)
		}
	}
	return out
}

func (a *App) buildBootJSON(
	ctx context.Context,
	matchRes *router.MatchResult,
	status int,
	cssHashes []string,
	locale string,
	buildHash string,
) []byte {
	if buildHash == "" && a != nil {
		buildHash = a.buildHash
	}
	if cssHashes == nil {
		cssHashes = []string{}
	}
	loaders := make(map[string]any)
	if matchRes != nil && matchRes.Context != nil {
		for k, raw := range matchRes.Context.DrainBootData() {
			if json.Valid(raw) {
				loaders[k] = json.RawMessage(raw)
				continue
			}
			a.reportError(ctx, errcode.New(errcode.HydrateBootCorrupt, "invalid loader boot JSON", nil))
		}
	}
	var pattern, path string
	var params map[string]string
	if matchRes != nil {
		pattern = matchRes.Location.Pattern
		path = matchRes.Location.Path
		params = matchRes.Location.Params
	}
	var viewTransitions, hashMode bool
	if a != nil && a.mux != nil {
		viewTransitions = a.mux.ViewTransition()
		hashMode = a.mux.HashMode()
	}
	payload := bootPayload{
		V:     1,
		Build: buildHash,
		Config: bootConfig{
			ViewTransitions: viewTransitions,
			HashMode:        hashMode,
		},
		Route: bootRoute{
			Pattern: pattern,
			Path:    path,
			Status:  status,
			Params:  params,
			Loaders: loaders,
		},
		Resources: bootResources(ctx),
		CSS:       cssHashes,
		Locale:    locale,
		Flags:     flags.Snapshot(ctx),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		a.reportError(ctx, errcode.New(errcode.HydrateBootCorrupt, "marshal boot JSON", err))
		return nil
	}
	return raw
}

// documentGlobalCSS returns the global CSS rules of an SSR document: the app's
// own rules, plus the @view-transition rule when WithViewTransition is set, so
// a full page load animates like a client navigation.
func (a *App) documentGlobalCSS() []css.GlobalRule {
	if a.mux == nil || !a.mux.ViewTransition() {
		return a.globalCSS
	}
	rules := make([]css.GlobalRule, 0, len(a.globalCSS)+1)
	rules = append(rules, a.globalCSS...)
	return append(rules, css.ViewTransition(css.ViewTransitionNavigationAuto))
}

// documentMountNode returns the client mount node. It is marked data-fw-root only when
// the server rendered content into it; an empty shell must be a client render,
// or the client would hydrate an empty tree and report a mismatch.
func documentMountNode(shellHTML string) h.Node {
	if shellHTML == "" {
		return h.Div(h.ID("app"), h.RawHTML(sanitize.TrustedHTML(shellHTML)))
	}
	return h.Div(h.ID("app"), h.Data("fw-root", "app"), h.RawHTML(sanitize.TrustedHTML(shellHTML)))
}

func (a *App) buildDocumentSlots(
	locale, dir, nonce string,
	hc *head.Collector,
	cssText, shellHTML string,
	bootBytes []byte,
	assets assetRefs,
	extraScript string,
	requestID string,
) DocumentSlots {
	buildHash := assets.buildHash
	if buildHash == "" && a != nil {
		buildHash = a.buildHash
	}

	var headItems []h.Item
	if hc != nil {
		// The pre-paint script goes first, so it runs before any stylesheet.
		if pre := hc.RenderPrePaint(nonce); pre != "" {
			headItems = append(headItems, h.RawHTML(sanitize.TrustedHTML(pre)))
		}
		if rendered := hc.RenderHTML(); rendered != "" {
			headItems = append(headItems, h.RawHTML(sanitize.TrustedHTML(rendered)))
		}
	}
	headItems = append(headItems, h.Meta(h.Name("fw-build"), h.Content(buildHash)))
	if assets.wasm != "" {
		// The loader fetches the Wasm with this digest. It lives in a meta tag,
		// not on the preload link: Chrome warns that integrity is ignored on an
		// as="fetch" preload, and the loader prefers this meta over the link.
		if sri := assets.sri[assets.wasm]; sri != "" {
			headItems = append(headItems, h.Meta(h.Name("fw-wasm-sri"), h.Content(sri)))
		}
		// The decoded size is the progress total; Content-Length counts the
		// compressed bytes, so the loader cannot use it.
		if size := assets.sizes[assets.wasm]; size > 0 {
			headItems = append(headItems, h.Meta(h.Name("fw-wasm-size"), h.Content(strconv.FormatInt(size, 10))))
		}
		// fw-load tells the loader when to start the download and marks the
		// SSR priority. fw-wasm carries the URL, which the preload used to supply.
		headItems = append(headItems,
			h.Meta(h.Name("fw-load"), h.Content(a.clientLoadMode().String())),
			h.Meta(h.Name("fw-wasm"), h.Content("/_fw/assets/"+assets.wasm)),
		)
	}
	if requestID != "" {
		headItems = append(headItems, h.Meta(h.Name("fw-request-id"), h.Content(requestID)))
	}
	if a != nil && a.telemetry != nil && a.telemetry.ingestPath != "" {
		headItems = append(headItems, h.Meta(h.Name("fw-telemetry"), h.Content(a.telemetry.ingestPath)))
	}

	var preloadNode h.Node = h.None()
	if assets.wasm != "" {
		// Under a deferred WithClientLoad the loader starts the download itself,
		// so the preload is omitted: a preload would download the module early
		// and the loader's later fetch would then be a second download, or
		// Chrome would warn that the preload was not used.
		if a.clientLoadMode() == LoadEager {
			attrs := []h.Item{
				h.Rel("preload"),
				h.As("fetch"),
				h.Href("/_fw/assets/" + assets.wasm),
				h.CrossOrigin("anonymous"),
				h.Attr("fetchpriority", "low"),
			}
			preloadNode = h.Elem("link", attrs...)
		}
	}

	styleAttrs := []h.Item{h.Data("fw-css", "")}
	if nonce != "" {
		styleAttrs = append(styleAttrs, h.Nonce(nonce))
	}
	styleAttrs = append(styleAttrs, h.RawHTML(sanitize.TrustedHTML(cssText)))
	var styles h.Node = h.Style(styleAttrs...)
	if link := a.externalStylesheetNode(); link != nil {
		styles = h.Fragment(link, styles)
	}

	bootItems := []h.Item{
		h.Script(
			h.Type("application/json"),
			h.ID("__fw_boot"),
			h.RawHTML(sanitize.TrustedHTML(EscapeBootJSON(bootBytes))),
		),
	}
	if assets.wasmExec != "" {
		attrs := []h.Item{h.Src("/_fw/assets/" + assets.wasmExec), h.Attr("defer", "defer")}
		if sri := assets.sri[assets.wasmExec]; sri != "" {
			attrs = append(attrs, h.Attr("integrity", sri), h.CrossOrigin("anonymous"))
		}
		bootItems = append(bootItems, h.Script(attrs...))
	}
	if assets.loader != "" {
		attrs := []h.Item{h.Src("/_fw/assets/" + assets.loader), h.Attr("defer", "defer")}
		if sri := assets.sri[assets.loader]; sri != "" {
			attrs = append(attrs, h.Attr("integrity", sri), h.CrossOrigin("anonymous"))
		}
		bootItems = append(bootItems, h.Script(attrs...))
	}
	if extraScript != "" {
		attrs := []h.Item{}
		if nonce != "" {
			attrs = append(attrs, h.Nonce(nonce))
		}
		attrs = append(attrs, h.RawHTML(sanitize.TrustedHTML(extraScript)))
		bootItems = append(bootItems, h.Script(attrs...))
	}

	attrs := documentAttrsOf(hc)
	return DocumentSlots{
		Lang:        locale,
		Dir:         dir,
		Head:        h.Fragment(headItems...),
		Styles:      styles,
		Preloads:    preloadNode,
		Body:        documentBody(h.Fragment(documentMountNode(shellHTML), a.bootIndicatorNode()), a.portalSlotNodes()),
		BootScripts: h.Fragment(bootItems...),
		Nonce:       nonce,
		HTMLAttrs:   attrText(attrs.htmlAttrs()),
		BodyAttrs:   attrText(attrs.bodyAttrs()),
		attrs:       attrs,
	}
}

// attrsOf returns the collected html (html true) or body attributes, or nil
// when no Collector ran.
func documentAttrsOf(hc *head.Collector) *documentAttrs {
	if hc == nil {
		return nil
	}
	return &documentAttrs{html: hc.HTMLAttrs(), body: hc.BodyAttrs()}
}

// documentBody appends the portal targets after the app root, or returns the
// root alone when there are none so the document is unchanged.
func documentBody(root, portals h.Node) h.Node {
	if portals == nil {
		return root
	}
	return h.Fragment(root, portals)
}

// portalSlotNodes returns the PortalSlot nodes declared by WithPortalSlots, or
// nil when none are declared so the default document renders no extra markup.
func (a *App) portalSlotNodes() h.Node {
	if a == nil || len(a.portalSlots) == 0 {
		return nil
	}
	items := make([]h.Item, 0, len(a.portalSlots))
	for _, id := range a.portalSlots {
		items = append(items, PortalSlot(id))
	}
	return h.Fragment(items...)
}

// ssrOverloadError marks an SSR admission rejection so the HTTP handler can
// answer with a bounded 503 instead of a generic 500. The cause is kept for
// logs and the Observer but never reaches the response body.
type ssrOverloadError struct {
	cause error
	// shell reports that WithSSRShellFallback allows the data-free shell.
	shell bool
}

func (e *ssrOverloadError) Error() string { return "ssr admission rejected: " + e.cause.Error() }

func (e *ssrOverloadError) Unwrap() error { return e.cause }
