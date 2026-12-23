//go:build !js || !wasm

package app

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
		if n.Outlet {
			if !r.inRawText {
				b.WriteString("<!--$o-->")
			}
			if n.Eval != nil {
				_, renderFn := n.Eval(r.trackOrUntracked())
				if renderFn != nil {
					childCtx, childOwner := childOwnerCtx(ctx)
					r.renderNode(childCtx, b, renderFn(childCtx))
					if childOwner != nil && !r.inSuspense {
						childOwner.Dispose()
					}
				}
			}
			if !r.inRawText {
				b.WriteString("<!--/$o-->")
			}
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
