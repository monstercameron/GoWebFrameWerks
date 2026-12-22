//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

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
