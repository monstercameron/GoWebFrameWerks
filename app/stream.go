//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/flags"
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

const (
	defaultStreamTimeout = 15 * time.Second
	streamWriteDeadline  = 30 * time.Second
)

type cssChunkRule struct {
	Hash  string `json:"hash"`
	Layer string `json:"layer"`
	Rule  string `json:"rule"`
}

// streamFrameEnd closes every streamed frame. The browser parses a response as it
// arrives, so a template can be in the document before its content is: only a
// node after the template proves that the template was parsed to its end.
const streamFrameEnd = `<!---->`

// preWasmStreamSwapScript swaps streamed chunks in before the Wasm client runs. It
// leaves a template alone until a later sibling exists or the document has ended.
const preWasmStreamSwapScript = `(()=>{const d=document,q=()=>d.querySelectorAll("template[data-fw-chunk]").forEach(n=>{if(!n.nextSibling&&d.readyState==="loading")return;const t=d.querySelector('[data-fw-suspense="'+n.getAttribute("data-fw-chunk")+'"]');if(t){t.replaceWith(n.content);n.remove();}});const o=new MutationObserver(q);o.observe(d.documentElement,{childList:true,subtree:true});d.addEventListener("DOMContentLoaded",q);window.__FW_DISCONNECT_STREAM_SWAP__=()=>{o.disconnect();d.removeEventListener("DOMContentLoaded",q);delete window.__FW_DISCONNECT_STREAM_SWAP__;};q();})();`

func lastIndexFoldASCII(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return len(s)
	}
	if len(s) < n {
		return -1
	}
	for i := len(s) - n; i >= 0; i-- {
		if equalFoldASCII(s[i:i+n], lowerNeedle) {
			return i
		}
	}
	return -1
}

// RenderToStream executes 2-pass SSR and streams deferred Suspense chunks
// before </body> using http.ResponseController.Flush.
func (a *App) RenderToStream(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
	// Guard nil receiver before dereferencing a.buildHash so request paths return
	// a coded FW-CONC-PANIC error instead of crashing with a nil-pointer panic.
	if a == nil {
		return errcode.New(errcode.ConcPanic, "app is nil", nil)
	}
	_, err := a.renderToStreamWithOpts(ctx, w, r, "", assetRefs{buildHash: a.buildHash}, defaultStreamTimeout, false)
	return err
}

func (a *App) renderToStreamWithOpts(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	nonce string,
	assets assetRefs,
	streamTimeout time.Duration,
	preWasmSwap bool,
) (int, error) {
	if a == nil {
		return http.StatusInternalServerError, errcode.New(errcode.ConcPanic, "app is nil", nil)
	}
	// Guard nil ResponseWriter before writing headers or body in request paths.
	if w == nil {
		return http.StatusInternalServerError, errcode.New(errcode.ConcPanic, "response writer is nil", nil)
	}
	if a.mux != nil && a.mux.HashMode() {
		return http.StatusInternalServerError, errcode.New(errcode.RouterHashWithSSR, "", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if streamTimeout <= 0 {
		streamTimeout = defaultStreamTimeout
	}

	renderStart := time.Now()
	reqCtx, rootOwner := rx.NewRootContext(ctx)
	reqCtx = withRequest(reqCtx, r)
	defer rootOwner.Dispose()
	rxinternal.EnableBootRecording(rootOwner.Runtime())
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
		return http.StatusInternalServerError, errcode.New(errcode.ConcPanic, "router mux is nil", nil)
	}
	matchRes, err := a.mux.Resolve(reqCtx, rawURL)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if matchRes.Redirect != nil {
		hdrBuf.FlushTo(w.Header())
		w.Header().Set("Location", matchRes.Redirect.Target)
		w.WriteHeader(matchRes.Redirect.Status)
		return matchRes.Redirect.Status, nil
	}

	if matchRes.Context != nil {
		matchRes.Context.SetCodec(jsonCodec{})
		reqCtx = router.WithContext(reqCtx, matchRes.Context)
	}
	var run *ssrRun
	if !matchRes.Denied && !matchRes.NotFound {
		var admitErr error
		preAdmit := reqCtx
		reqCtx, run, admitErr = a.beginSSRRoute(reqCtx, r, matchRes.Location.Pattern, renderStart, true)
		if admitErr != nil {
			var oe *ssrOverloadError
			if errors.As(admitErr, &oe) && oe.shell {
				// No loader runs and no route data is written: the client boots
				// from this shell and loads the route itself.
				hdrBuf.FlushTo(w.Header())
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusOK)
				_, writeErr := w.Write([]byte(a.renderCSRShell(preAdmit, r, nonce, assets)))
				return http.StatusOK, writeErr
			}
			return http.StatusServiceUnavailable, admitErr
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

	// Pass 1: shell render with streaming Suspense boundaries.
	sink := css.NewSink(a.inlineGlobalCSS()...)
	hc := head.NewCollector()
	portalSlots := make(map[string]*strings.Builder)
	var pending []ssrPendingSuspense

	r1 := newSSRRenderer(a, sink, hc, portalSlots, true)
	r1.pendingChunks = &pending

	var shellBuf strings.Builder
	r1.renderNode(reqCtx, &shellBuf, shellNode)
	// Propagate synchronous Pass 1 Await failures into HTTP and boot status
	// before headers and __fw_boot are committed, matching RenderToString.
	status = httpStatusForRenderErr(status, r1.chunkErr)

	cssText := sink.Render()
	initialHashes := make(map[string]struct{})
	for _, h := range sink.Hashes() {
		initialHashes[h] = struct{}{}
	}

	bootBytes := a.buildBootJSON(reqCtx, matchRes, status, sink.Hashes(), locale, assets.buildHash)

	extraScript := ""
	if preWasmSwap && nonce != "" && len(pending) > 0 {
		extraScript = preWasmStreamSwapScript
	}
	slots := a.buildDocumentSlots(locale, dir, nonce, hc, cssText, shellBuf.String(), bootBytes, assets, extraScript, RequestIDFromContext(reqCtx))
	docNode := a.resolveDocumentFunc()(reqCtx, slots)

	// Pass 2: outer document render.
	r2 := newSSRRenderer(a, nil, nil, portalSlots, false)
	var docBuf strings.Builder
	docBuf.WriteString("<!DOCTYPE html>")
	r2.renderNode(reqCtx, &docBuf, docNode)
	docHTML := docBuf.String()

	hdrBuf.FlushTo(w.Header())
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	run.head()
	w.WriteHeader(status)

	rc := http.NewResponseController(w)
	if len(pending) == 0 {
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteDeadline))
		_, writeErr := w.Write([]byte(injectPersistScriptAtEnd(docHTML, reqCtx)))
		return status, writeErr
	}

	bodyCloseIdx := lastIndexFoldASCII(docHTML, "</body>")
	prefix := docHTML
	suffix := ""
	if bodyCloseIdx >= 0 {
		prefix = docHTML[:bodyCloseIdx]
		suffix = docHTML[bodyCloseIdx:]
	}

	_ = rc.SetWriteDeadline(time.Now().Add(streamWriteDeadline))
	if _, writeErr := w.Write([]byte(prefix)); writeErr != nil {
		return status, writeErr
	}
	if fErr := rc.Flush(); fErr != nil && !errors.Is(fErr, http.ErrNotSupported) {
		return status, fErr
	}

	streamCtx, cancel := context.WithTimeout(reqCtx, streamTimeout)
	defer cancel()

	var (
		writeMu        sync.Mutex
		streamWriteErr error
		wg             sync.WaitGroup
	)
	wg.Add(len(pending))

	for _, chunk := range pending {
		c := chunk
		go func() {
			defer wg.Done()
			var (
				chunkHTML     string
				cssRules      []cssChunkRule
				resPayloads   map[string][]byte
				chunkErr      error
				panicReported bool
			)
			func() {
				defer func() {
					if rec := recover(); rec != nil {
						pe := &PanicError{Value: rec, Stack: captureStack()}
						if a != nil && a.onError != nil {
							a.onError(streamCtx, pe)
						}
						panicReported = true
						chunkErr = errcode.New(errcode.ConcPanic, "internal error", nil)
					}
				}()
				chunkHTML, cssRules, resPayloads, panicReported, chunkErr = a.awaitSuspenseChunk(streamCtx, c, initialHashes)
			}()

			var frame strings.Builder
			idStr := strconv.Itoa(c.id)
			if chunkErr != nil {
				if !panicReported && a != nil && a.onError != nil {
					a.onError(streamCtx, chunkErr)
				}
				errBytes := sanitizedStreamErrJSON(chunkErr)
				frame.WriteString(`<template data-fw-err="`)
				frame.WriteString(idStr)
				frame.WriteString(`">`)
				frame.WriteString(EscapeBootJSON(errBytes))
				frame.WriteString(`</template>`)
			} else {
				// The CSS and resource data come before the template, so a template that is
				// complete has them in the document too.
				if len(cssRules) > 0 {
					if rawCSS, mErr := json.Marshal(cssRules); mErr == nil {
						frame.WriteString(`<script type="application/json" data-fw-css-chunk="`)
						frame.WriteString(idStr)
						frame.WriteString(`">`)
						frame.WriteString(EscapeBootJSON(rawCSS))
						frame.WriteString(`</script>`)
					}
				}
				for key, rawRes := range resPayloads {
					frame.WriteString(`<script type="application/json" data-fw-res="`)
					frame.WriteString(html.EscapeString(key))
					frame.WriteString(`">`)
					frame.WriteString(EscapeBootJSON(rawRes))
					frame.WriteString(`</script>`)
				}
				frame.WriteString(`<template data-fw-chunk="`)
				frame.WriteString(idStr)
				frame.WriteString(`">`)
				frame.WriteString(chunkHTML)
				frame.WriteString(`</template>`)
			}
			frame.WriteString(streamFrameEnd)

			writeMu.Lock()
			_ = rc.SetWriteDeadline(time.Now().Add(streamWriteDeadline))
			_, wErr := w.Write([]byte(frame.String()))
			if wErr == nil {
				if fErr := rc.Flush(); fErr != nil && !errors.Is(fErr, http.ErrNotSupported) {
					wErr = fErr
				}
			}
			if wErr != nil && streamWriteErr == nil {
				streamWriteErr = wErr
			}
			writeMu.Unlock()
			if wErr != nil {
				cancel()
			}
		}()
	}

	wg.Wait()

	// Chunks may Persist state, so the bag is final only now. The script goes
	// immediately before </body>, matching injectPersistScriptAtEnd; without
	// </body> it is appended after the document.
	tail := formatPersistScript(reqCtx) + suffix
	if tail != "" {
		writeMu.Lock()
		if streamWriteErr == nil {
			_ = rc.SetWriteDeadline(time.Now().Add(streamWriteDeadline))
			_, streamWriteErr = w.Write([]byte(tail))
			if streamWriteErr == nil {
				if fErr := rc.Flush(); fErr != nil && !errors.Is(fErr, http.ErrNotSupported) {
					streamWriteErr = fErr
				}
			}
		}
		writeMu.Unlock()
	}
	return status, streamWriteErr
}

type publicErrorMessager interface {
	PublicMessage() string
}

type safeErrorMessager interface {
	SafeMessage() string
}

func sanitizedStreamErrJSON(err error) []byte {
	msg := "internal server error"
	if err != nil {
		var pm publicErrorMessager
		var sm safeErrorMessager
		if errors.As(err, &pm) {
			if m := strings.TrimSpace(pm.PublicMessage()); m != "" {
				msg = m
			}
		} else if errors.As(err, &sm) {
			if m := strings.TrimSpace(sm.SafeMessage()); m != "" {
				msg = m
			}
		}
	}
	raw, _ := json.Marshal(struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}{
		Code:  "FW-SSR-STREAM-ERR",
		Error: msg,
	})
	return raw
}

// chunkBootResources drains the keyed Resource payloads resolved since the last
// drain on the request Runtime. Resources are created in route handlers outside
// the Suspense closure, so attribution is by resolution order: each payload ships
// once, with the first chunk (or the shell boot JSON) to complete after it.
func chunkBootResources(ctx context.Context) map[string][]byte {
	rt, _ := rx.RuntimeFromContext(ctx)
	if rt == nil {
		return nil
	}
	raw := rxinternal.DrainBootRecords(rt)
	for k, v := range raw {
		if !json.Valid(v) {
			delete(raw, k)
		}
	}
	return raw
}

type chunkOutcome struct {
	html     string
	cssRules []cssChunkRule
	res      map[string][]byte
	reported bool
	err      error
}

func (a *App) awaitSuspenseChunk(
	ctx context.Context,
	c ssrPendingSuspense,
	initialHashes map[string]struct{},
) (string, []cssChunkRule, map[string][]byte, bool, error) {
	chunkCtx, chunkOwner := childOwnerCtx(ctx)
	defer chunkOwner.Dispose()

	var childNode view.Node
	if c.node != nil && c.node.Child != nil {
		childNode = c.node.Child(chunkCtx)
	}

	done := make(chan chunkOutcome, 1)
	var once sync.Once

	rx.WatchSync(chunkCtx, func(t *rx.Track) {
		defer func() {
			if rec := recover(); rec != nil {
				pe := &PanicError{Value: rec, Stack: captureStack()}
				if a != nil && a.onError != nil {
					a.onError(chunkCtx, pe)
				}
				once.Do(func() {
					done <- chunkOutcome{reported: true, err: errcode.New(errcode.ConcPanic, "internal error", nil)}
				})
			}
		}()

		var pending bool
		var chunkRules []cssChunkRule
		chunkSink := css.NewSink()
		sub := newSSRRenderer(a, chunkSink, nil, nil, false)
		sub.scopePrefix = c.scope
		sub.inSuspense = true
		sub.suspenseHit = &pending
		sub.chunkCSS = &chunkRules
		sub.chunkCSSSeen = make(map[string]struct{}, len(initialHashes))
		for h := range initialHashes {
			sub.chunkCSSSeen[h] = struct{}{}
		}

		var buf strings.Builder
		chunkErr := sub.renderChunkNode(chunkCtx, &buf, childNode, t)

		if chunkErr != nil {
			once.Do(func() {
				done <- chunkOutcome{err: chunkErr}
			})
			return
		}
		if !pending {
			once.Do(func() {
				done <- chunkOutcome{
					html:     buf.String(),
					cssRules: chunkRules,
					res:      chunkBootResources(chunkCtx),
				}
			})
		}
	})

	select {
	case out := <-done:
		return out.html, out.cssRules, out.res, out.reported, out.err
	case <-ctx.Done():
		return "", nil, nil, false, ctx.Err()
	}
}

func (r *ssrRenderer) renderChunkNode(ctx context.Context, b *strings.Builder, node view.Node, t *rx.Track) error {
	if node == nil {
		return nil
	}
	prevTrack := r.track
	prevErr := r.chunkErr
	r.track = t
	r.chunkErr = nil
	defer func() {
		r.track = prevTrack
		r.chunkErr = prevErr
	}()

	switch n := node.(type) {
	case *view.AwaitNode:
		r.renderNode(ctx, b, n)
	case *view.FragmentNode:
		if n != nil {
			for _, item := range n.Items {
				if item == nil {
					continue
				}
				if hd, ok := item.(view.HeadDirective); ok {
					if r.hc != nil {
						r.hc.Add(hd)
					}
					continue
				}
				if child, ok := item.(view.Node); ok {
					if err := r.renderChunkNode(ctx, b, child, t); err != nil {
						return err
					}
				}
			}
		}
	case *view.ElementNode, *view.CondNode, *view.SwitchNode, *view.ErrorBoundaryNode:
		r.renderNode(ctx, b, n)
	default:
		r.renderNode(ctx, b, node)
	}
	return r.chunkErr
}
