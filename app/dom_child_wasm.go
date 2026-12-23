//go:build js && wasm

package app

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (st *serializeState) serializeChildNode(
	ctx context.Context,
	n view.Node,
	elemIdx int,
	childSVG bool,
	owner *rx.Owner,
	childNodeIdx int,
	prevWasText bool,
) (int, bool) {
	if n == nil {
		return childNodeIdx, prevWasText
	}
	rt := st.rt
	batch := st.batch
	switch cn := n.(type) {
	case view.NoneNode, *view.NoneNode:
		return childNodeIdx, prevWasText

	case view.TextNode:
		if cn.Content != "" {
			writeEscapedText(st.b, cn.Content)
			if !prevWasText {
				childNodeIdx++
				prevWasText = true
			}
		}

	case *view.TextNode:
		if cn != nil && cn.Content != "" {
			writeEscapedText(st.b, cn.Content)
			if !prevWasText {
				childNodeIdx++
				prevWasText = true
			}
		}

	case *view.FragmentNode:
		if cn == nil {
			return childNodeIdx, prevWasText
		}
		for _, item := range cn.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				rt.head.apply(ctx, hd)
				continue
			}
			if gh, ok := item.(view.GlobalEventHandler); ok {
				st.sideEffects++
				rt.events.attachGlobal(ctx, gh)
				continue
			}
			warnFragmentItem(item)
			if sub, ok := item.(view.Node); ok {
				childNodeIdx, prevWasText = st.serializeChildNode(ctx, sub, elemIdx, childSVG, owner, childNodeIdx, prevWasText)
			}
		}

	case *view.ElementNode:
		if cn == nil || (!cn.SafeTag && !isValidTagASCII(cn.Tag)) {
			return childNodeIdx, prevWasText
		}
		if canFastMountElement(rt, cn) && !(childSVG && cn.Tag != "svg") {
			prevWasText = false
			childNodeIdx++
			st.serializeElement(ctx, owner, cn, childSVG)
		} else {
			prevWasText = false
			st.sideEffects++
			st.b.writeString("<!--$-->")
			st.needEls = true
			st.hasChildMut = true
			st.eager = append(st.eager, eagerItem{
				kind:         eagerChildControl,
				elemIdx:      elemIdx,
				childNodeIdx: childNodeIdx,
				ctx:          ctx,
				owner:        owner,
				childNode:    cn,
				inSVG:        childSVG,
			})
			childNodeIdx++
		}

	case view.RawHTMLNode:
		prevWasText = false
		st.sideEffects++
		st.b.writeString("<!--$-->")
		st.needEls = true
		st.hasChildMut = true
		st.eager = append(st.eager, eagerItem{
			kind:         eagerChildRawHTML,
			elemIdx:      elemIdx,
			childNodeIdx: childNodeIdx,
			rawHTML:      cn.HTML,
		})
		childNodeIdx++

	case *view.RawHTMLNode:
		if cn == nil {
			return childNodeIdx, prevWasText
		}
		prevWasText = false
		st.sideEffects++
		st.b.writeString("<!--$-->")
		st.needEls = true
		st.hasChildMut = true
		st.eager = append(st.eager, eagerItem{
			kind:         eagerChildRawHTML,
			elemIdx:      elemIdx,
			childNodeIdx: childNodeIdx,
			rawHTML:      cn.HTML,
		})
		childNodeIdx++

	case *view.BindTextNode:
		if cn == nil {
			return childNodeIdx, prevWasText
		}
		prevWasText = false
		st.sideEffects++
		openIdx := childNodeIdx
		st.b.writeString("<!--$t-->")
		childNodeIdx++

		st.needEls = true
		st.retainOwner(owner)
		evalFn := cn.Eval
		var (
			mounted    bool
			last       string
			cachedOpen js.Value
			cachedText js.Value
			cachedEnd  js.Value
			initB      = st.b
		)
		st.textAnchors = append(st.textAnchors, textAnchor{
			elemIdx:      elemIdx,
			childNodeIdx: openIdx,
			openPtr:      &cachedOpen,
		})
		rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
			next := ""
			if evalFn != nil {
				next = evalFn(t)
			}
			if !mounted {
				mounted = true
				last = next
				if next != "" {
					writeEscapedText(initB, next)
					childNodeIdx++
				} else {
					// The first value adds a text node, which shifts later siblings.
					st.hasChildMut = true
				}
				initB.writeString("<!--/$t-->")
				childNodeIdx++
				initB = nil
				return
			}
			if batch.aborted || next == last {
				return
			}
			last = next
			updateBatchTextSlot(rt, batch, elemIdx, openIdx, &cachedOpen, &cachedText, &cachedEnd, next, "text")
		})

	case *view.BindIntNode:
		if cn == nil {
			return childNodeIdx, prevWasText
		}
		prevWasText = false
		st.sideEffects++
		openIdx := childNodeIdx
		st.b.writeString("<!--$t-->")
		childNodeIdx++

		st.needEls = true
		st.retainOwner(owner)
		evalFn := cn.Eval
		var (
			mounted    bool
			last       int
			cachedOpen js.Value
			cachedText js.Value
			cachedEnd  js.Value
			initB      = st.b
		)
		st.textAnchors = append(st.textAnchors, textAnchor{
			elemIdx:      elemIdx,
			childNodeIdx: openIdx,
			openPtr:      &cachedOpen,
		})
		rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
			next := 0
			if evalFn != nil {
				next = evalFn(t)
			}
			if !mounted {
				mounted = true
				last = next
				writeIntBuf(initB, next)
				childNodeIdx++
				initB.writeString("<!--/$t-->")
				childNodeIdx++
				initB = nil
				return
			}
			if batch.aborted || next == last {
				return
			}
			last = next
			updateBatchTextSlot(rt, batch, elemIdx, openIdx, &cachedOpen, &cachedText, &cachedEnd, intToString(next), "int")
		})

	default:
		prevWasText = false
		st.sideEffects++
		st.b.writeString("<!--$-->")
		st.needEls = true
		st.hasChildMut = true
		st.eager = append(st.eager, eagerItem{
			kind:         eagerChildControl,
			elemIdx:      elemIdx,
			childNodeIdx: childNodeIdx,
			ctx:          ctx,
			owner:        owner,
			childNode:    cn,
			inSVG:        childSVG,
		})
		childNodeIdx++
	}
	return childNodeIdx, prevWasText
}
