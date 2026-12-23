//go:build js && wasm

package app

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type htmlRowScanner struct {
	sess         *hydrateSession
	meta         *forHydrateMeta
	batch        *domBatch
	rowOwner     *rx.Owner
	rowIdx       int32
	html         string
	pos          int
	endPos       int
	rowPrefixBuf []byte
	rowPrefix    string
	nextChildIdx int32
	postOps      *[]func()
	pathScratch  []int32
	slabSize     int

	textSlab []batchTextWatcher
	intSlab  []batchIntWatcher
	attrSlab []batchAttrWatcher
	whenSlab []batchWhenWatcher
	boolSlab []batchBoolWatcher
}

func (s *htmlRowScanner) allocTextWatcher() *batchTextWatcher {
	if len(s.textSlab) == 0 {
		s.textSlab = make([]batchTextWatcher, s.slabSize)
	}
	w := &s.textSlab[0]
	s.textSlab = s.textSlab[1:]
	return w
}

func (s *htmlRowScanner) allocIntWatcher() *batchIntWatcher {
	if len(s.intSlab) == 0 {
		s.intSlab = make([]batchIntWatcher, s.slabSize)
	}
	w := &s.intSlab[0]
	s.intSlab = s.intSlab[1:]
	return w
}

func (s *htmlRowScanner) allocAttrWatcher() *batchAttrWatcher {
	if len(s.attrSlab) == 0 {
		s.attrSlab = make([]batchAttrWatcher, s.slabSize)
	}
	w := &s.attrSlab[0]
	s.attrSlab = s.attrSlab[1:]
	return w
}

func (s *htmlRowScanner) allocWhenWatcher() *batchWhenWatcher {
	if len(s.whenSlab) == 0 {
		s.whenSlab = make([]batchWhenWatcher, s.slabSize)
	}
	w := &s.whenSlab[0]
	s.whenSlab = s.whenSlab[1:]
	return w
}

func (s *htmlRowScanner) allocBoolWatcher() *batchBoolWatcher {
	if len(s.boolSlab) == 0 {
		s.boolSlab = make([]batchBoolWatcher, s.slabSize)
	}
	w := &s.boolSlab[0]
	s.boolSlab = s.boolSlab[1:]
	return w
}

func (s *htmlRowScanner) nextScopeIdx() int32 {
	i := s.nextChildIdx
	s.nextChildIdx++
	return i
}

func (s *htmlRowScanner) currentPath() (depth uint8, child0 int32, path []int32) {
	d := len(s.pathScratch)
	if d == 0 {
		return 0, 0, nil
	}
	if d == 1 {
		return 1, s.pathScratch[0], nil
	}
	cp := make([]int32, d)
	copy(cp, s.pathScratch)
	return 2, 0, cp
}

func (s *htmlRowScanner) currentElemRef() batchElemRef {
	d := len(s.pathScratch)
	if d == 0 {
		return batchElemRef{batch: s.batch, rowIdx: int(s.rowIdx), depth: 0}
	}
	if d == 1 {
		return batchElemRef{batch: s.batch, rowIdx: int(s.rowIdx), depth: 1, child0: s.pathScratch[0]}
	}
	cp := make([]int32, d)
	copy(cp, s.pathScratch)
	return batchElemRef{batch: s.batch, rowIdx: int(s.rowIdx), depth: 2, path: cp}
}

func (s *htmlRowScanner) scanBindRawSlot() (rawText string, scopeIdx int32, adv int, ok bool) {
	scopeIdx = s.nextScopeIdx()
	afterOpen, ok := matchScopeCommentPrefix(s.html, s.pos, s.endPos, '$', s.rowPrefix, scopeIdx)
	if !ok {
		return "", 0, 0, false
	}
	s.pos = afterOpen

	closeRel := strings.IndexByte(s.html[s.pos:s.endPos], '<')
	if closeRel < 0 {
		return "", 0, 0, false
	}
	rawText = s.html[s.pos : s.pos+closeRel]
	// adv counts the DOM nodes of the slot: the opening comment, the text if
	// there is one, and the closing comment unless the slot is a sole child,
	// which the element's end tag follows directly.
	adv = 1
	if len(rawText) > 0 {
		adv++
	}
	end := s.pos + closeRel
	if afterClose, closed := matchScopeCommentPrefix(s.html, end, s.endPos, '/', s.rowPrefix, scopeIdx); closed {
		s.pos = afterClose
		return rawText, scopeIdx, adv + 1, true
	}
	if !strings.HasPrefix(s.html[end:s.endPos], "</") {
		return "", 0, 0, false
	}
	s.pos = end
	return rawText, scopeIdx, adv, true
}

func (s *htmlRowScanner) scanBindTextSlot(n *view.BindTextNode, openChildIdx int) (int, bool) {
	rawText, scopeIdx, adv, ok := s.scanBindRawSlot()
	if !ok {
		return 0, false
	}
	depth, child0, path := s.currentPath()
	w := s.allocTextWatcher()
	w.meta = s.meta
	w.evalFn = n.Eval
	w.last = unescapeInnerHTMLText(rawText)
	w.rowIdx = s.rowIdx
	w.depth = depth
	w.child0 = child0
	w.path = path
	w.openChildIdx = int32(openChildIdx)
	w.scopeIdx = scopeIdx
	w.postOps = s.postOps
	rxinternal.WatchWithOwner(s.rowOwner, w.run)
	return adv, true
}

func (s *htmlRowScanner) scanBindIntSlot(n *view.BindIntNode, openChildIdx int) (int, bool) {
	rawText, scopeIdx, adv, ok := s.scanBindRawSlot()
	if !ok {
		return 0, false
	}
	depth, child0, path := s.currentPath()
	w := s.allocIntWatcher()
	w.meta = s.meta
	w.evalFn = n.Eval
	w.initRaw = rawText
	w.rowIdx = s.rowIdx
	w.depth = depth
	w.child0 = child0
	w.path = path
	w.openChildIdx = int32(openChildIdx)
	w.scopeIdx = scopeIdx
	w.postOps = s.postOps
	rxinternal.WatchWithOwner(s.rowOwner, w.run)
	return adv, true
}

func (s *htmlRowScanner) scanElement(ctx context.Context, el *view.ElementNode) bool {
	if el == nil || (!el.SafeTag && !isValidTagASCII(el.Tag)) {
		return true
	}
	if hydrateIsRCDATAOrRAWTEXTTag(el.Tag) {
		return false
	}

	// Pass 1: zero-allocation classification of el.Items.
	// Concrete Node types are matched before view.Node to avoid runtime.assertI2I2 on the hot path.
	var (
		isDynamic       bool
		hasDynChild     bool
		needsFull       bool
		hasBoundaryAttr bool
		childCount      int
		firstChildIdx   int
	)
	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if it.Set && len(it.Name) == 14 {
				if (it.Name == RenderStaticAttr && it.Value == "1") ||
					(it.Name == IslandAttrName && IsValidIslandName(it.Value)) {
					hasBoundaryAttr = true
				}
			}
		case view.StyleItem, view.ExternalClassItem:
			// Static metadata.
		case *view.BindIntNode, *view.BindTextNode:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
			hasDynChild = true
		case view.TextNode, *view.TextNode, view.NoneNode, *view.NoneNode:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
		case *view.ElementNode:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
			if !hasDynChild && !isStaticSubtree(it, 0) {
				hasDynChild = true
			}
		case view.DynamicAttr:
			isDynamic = true
			if isClassAttrFast(it.Name) {
				needsFull = true
			}
		case view.DynamicBoolAttr, view.DynamicStyleItem:
			isDynamic = true
		case view.DynamicCSSVarItem, view.BindValueItem, view.BindCheckedItem,
			view.BindSelectItem, view.BindFilesItem, view.EventHandler,
			view.RefBinding, view.MountHook, view.UnmountHook:
			isDynamic = true
			needsFull = true
		case view.HeadDirective, view.GlobalEventHandler:
			needsFull = true
		case view.Node:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
			if !hasDynChild && !isStaticSubtree(it, 0) {
				hasDynChild = true
			}
		}
	}
	if devhook.Enabled && isDynamic {
		needsFull = true
	}

	attrStart, attrEnd, afterOpen, ok := matchOpenTag(s.html, s.pos, s.endPos, el.Tag)
	if !ok {
		return false
	}
	if isDynamic {
		elIdx := s.nextScopeIdx()
		if !attrSpanHasDataFWPrefix(s.html[attrStart:attrEnd], s.rowPrefix, elIdx) {
			return false
		}
	}
	s.pos = afterOpen

	if !isDynamic && !needsFull {
		if isVoidHTMLTag(el.Tag) {
			return true
		}
		if hasBoundaryAttr {
			afterClose := skipToClosingTag(s.html, s.pos, s.endPos, el.Tag)
			if afterClose < 0 {
				return false
			}
			s.pos = afterClose
			childScopes, _, _ := countSkippedScopes(el, false)
			s.nextChildIdx += int32(childScopes)
			return true
		}
		if !hasDynChild {
			if childCount == 1 {
				switch el.Items[firstChildIdx].(type) {
				case view.TextNode, *view.TextNode:
					if rel := strings.IndexByte(s.html[s.pos:s.endPos], '<'); rel >= 0 {
						if afterClose, ok := matchCloseTag(s.html, s.pos+rel, s.endPos, el.Tag); ok {
							s.pos = afterClose
							return true
						}
					}
				}
			}
			afterClose := skipToClosingTag(s.html, s.pos, s.endPos, el.Tag)
			if afterClose < 0 {
				return false
			}
			s.pos = afterClose
			return true
		}
		if childCount == 1 {
			switch sole := el.Items[firstChildIdx].(type) {
			case *view.BindIntNode:
				if sole != nil {
					if _, ok := s.scanBindIntSlot(sole, 0); !ok {
						return false
					}
				}
				afterClose, ok := matchCloseTag(s.html, s.pos, s.endPos, el.Tag)
				if !ok {
					return false
				}
				s.pos = afterClose
				return true
			case *view.BindTextNode:
				if sole != nil {
					if _, ok := s.scanBindTextSlot(sole, 0); !ok {
						return false
					}
				}
				afterClose, ok := matchCloseTag(s.html, s.pos, s.endPos, el.Tag)
				if !ok {
					return false
				}
				s.pos = afterClose
				return true
			}
		}
		return s.scanElementChildren(ctx, el, firstChildIdx)
	}

	if !needsFull {
		// Ultra-fast zero-slice dynamic path (BindAttr / BindBoolAttr / css.When without BindClass/events/refs).
		depth, child0, path := s.currentPath()
		whenIdx := 0
		for i, item := range el.Items {
			if item == nil {
				continue
			}
			switch it := item.(type) {
			case view.StyleItem:
				if cls := it.StyleClassName(); cls != "" {
					if s.sess.staticSeen == nil {
						s.sess.staticSeen = make(map[string]struct{}, 8)
					}
					if _, seen := s.sess.staticSeen[cls]; !seen {
						s.sess.staticSeen[cls] = struct{}{}
						s.sess.rt.css.ensureEntries(it.StyleEntries())
					}
				}
			case view.DynamicStyleItem:
				s.sess.ensureWhenStyle(it.ClassName, whenIdx, it.Entries)
				whenIdx++
				w := s.allocWhenWatcher()
				w.meta = s.meta
				w.whenFn = it.When
				w.cls = it.ClassName
				w.rowIdx = s.rowIdx
				w.depth = depth
				w.child0 = child0
				w.path = path
				rxinternal.WatchWithOwner(s.rowOwner, w.run)
			case view.DynamicAttr:
				if isBlockedAttrHydrate(it.Name) || attrShadowed(el.Items, i, it.Name) {
					continue
				}
				w := s.allocAttrWatcher()
				w.meta = s.meta
				w.evalFn = it.Eval
				w.attrName = it.Name
				w.rowIdx = s.rowIdx
				w.depth = depth
				w.child0 = child0
				w.path = path
				w.kind = attrKindHydrate(it.Name)
				rxinternal.WatchWithOwner(s.rowOwner, w.run)
			case view.DynamicBoolAttr:
				if isBlockedAttrHydrate(it.Name) || attrShadowed(el.Items, i, it.Name) {
					continue
				}
				w := s.allocBoolWatcher()
				w.meta = s.meta
				w.evalFn = it.Eval
				w.attrName = it.Name
				w.rowIdx = s.rowIdx
				w.depth = depth
				w.child0 = child0
				w.path = path
				rxinternal.WatchWithOwner(s.rowOwner, w.run)
			}
		}
		if isVoidHTMLTag(el.Tag) {
			return true
		}
		if !hasDynChild {
			afterClose := skipToClosingTag(s.html, s.pos, s.endPos, el.Tag)
			if afterClose < 0 {
				return false
			}
			s.pos = afterClose
			return true
		}
		return s.scanElementChildren(ctx, el, firstChildIdx)
	}

	return s.scanDynamicElementFull(ctx, el, isDynamic, hasDynChild, firstChildIdx)
}

func (s *htmlRowScanner) scanElementChildren(ctx context.Context, el *view.ElementNode, startIdx int) bool {
	var childElemIdx int32
	var childNodeIdx int
	inTextRun := false
	for i := startIdx; i < len(el.Items); i++ {
		item := el.Items[i]
		if item == nil {
			continue
		}
		if childEl, ok := item.(*view.ElementNode); ok {
			if childEl == nil || (!childEl.SafeTag && !isValidTagASCII(childEl.Tag)) {
				continue
			}
			inTextRun = false
			idx := childElemIdx
			childElemIdx++
			childNodeIdx++
			s.pathScratch = append(s.pathScratch, idx)
			ok := s.scanElement(ctx, childEl)
			s.pathScratch = s.pathScratch[:len(s.pathScratch)-1]
			if !ok {
				return false
			}
			continue
		}
		child, ok := item.(view.Node)
		if !ok {
			continue
		}
		if !s.scanChild(ctx, child, &childElemIdx, &childNodeIdx, &inTextRun) {
			return false
		}
	}
	afterClose, ok := matchCloseTag(s.html, s.pos, s.endPos, el.Tag)
	if !ok {
		return false
	}
	s.pos = afterClose
	return true
}

//go:noinline
func (s *htmlRowScanner) scanDynamicElementFull(ctx context.Context, el *view.ElementNode, isDynamic, hasDynChild bool, firstChildIdx int) bool {
	items, _, _, _ := collectHydrateElemItems(el, false, false)

	if len(items.headDirectives) > 0 {
		hds := items.headDirectives
		rt := s.sess.rt
		*s.postOps = append(*s.postOps, func() {
			for _, hd := range hds {
				rt.head.apply(ctx, hd)
			}
		})
	}
	if len(items.globalHandlers) > 0 {
		ghs := items.globalHandlers
		rt := s.sess.rt
		*s.postOps = append(*s.postOps, func() {
			for _, gh := range ghs {
				rt.events.attachGlobal(ctx, gh)
			}
		})
	}

	if isDynamic {
		target := &lazyHydrateElem{ref: s.currentElemRef()}
		bindElemDynProperties(ctx, s.rowOwner, s.sess.rt, s.sess, target, &items, true)

		if len(items.handlers) > 0 || len(items.bindVals) > 0 || len(items.bindChks) > 0 || len(items.bindFiles) > 0 {
			rt := s.sess.rt
			itCopy := items
			*s.postOps = append(*s.postOps, func() {
				hydrateAttachFormAndEvents(ctx, rt, target.get(), &itCopy)
			})
		}

		if len(items.bindSels) > 0 || len(items.refs) > 0 || len(items.mounts) > 0 || len(items.unmounts) > 0 || devhook.Enabled {
			rt := s.sess.rt
			itCopy := items
			tag := el.Tag
			defer func() {
				*s.postOps = append(*s.postOps, func() {
					hydrateAttachPostChildren(ctx, rt, target.get(), tag, &itCopy)
				})
			}()
		}
	}

	if isVoidHTMLTag(el.Tag) {
		return true
	}

	if !hasDynChild {
		afterClose := skipToClosingTag(s.html, s.pos, s.endPos, el.Tag)
		if afterClose < 0 {
			return false
		}
		s.pos = afterClose
		return true
	}

	return s.scanElementChildren(ctx, el, firstChildIdx)
}

func (s *htmlRowScanner) scanChild(ctx context.Context, node view.Node, childElemIdx *int32, childNodeIdx *int, inTextRun *bool) bool {
	if node == nil {
		return true
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return true

	case view.TextNode:
		if n.Content == "" {
			return true
		}
		if !*inTextRun {
			*inTextRun = true
			*childNodeIdx++
		}
		if s.pos < s.endPos && s.html[s.pos] != '<' {
			rel := strings.IndexByte(s.html[s.pos:s.endPos], '<')
			if rel < 0 {
				return false
			}
			s.pos += rel
		}
		return true

	case *view.TextNode:
		if n == nil || n.Content == "" {
			return true
		}
		if !*inTextRun {
			*inTextRun = true
			*childNodeIdx++
		}
		if s.pos < s.endPos && s.html[s.pos] != '<' {
			rel := strings.IndexByte(s.html[s.pos:s.endPos], '<')
			if rel < 0 {
				return false
			}
			s.pos += rel
		}
		return true

	case *view.FragmentNode:
		if n == nil {
			return true
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				rt := s.sess.rt
				h := hd
				*s.postOps = append(*s.postOps, func() {
					rt.head.apply(ctx, h)
				})
				continue
			}
			if gh, ok := item.(view.GlobalEventHandler); ok {
				rt := s.sess.rt
				g := gh
				*s.postOps = append(*s.postOps, func() {
					rt.events.attachGlobal(ctx, g)
				})
				continue
			}
			warnFragmentItem(item)
			if ch, ok := item.(view.Node); ok {
				if !s.scanChild(ctx, ch, childElemIdx, childNodeIdx, inTextRun) {
					return false
				}
			}
		}
		return true

	case *view.ElementNode:
		if n == nil || (!n.SafeTag && !isValidTagASCII(n.Tag)) {
			return true
		}
		*inTextRun = false
		idx := *childElemIdx
		*childElemIdx++
		*childNodeIdx++
		s.pathScratch = append(s.pathScratch, idx)
		ok := s.scanElement(ctx, n)
		s.pathScratch = s.pathScratch[:len(s.pathScratch)-1]
		return ok

	case *view.BindTextNode:
		if n == nil {
			return true
		}
		*inTextRun = false
		adv, ok := s.scanBindTextSlot(n, *childNodeIdx)
		if !ok {
			return false
		}
		*childNodeIdx += adv
		return true

	case *view.BindIntNode:
		if n == nil {
			return true
		}
		*inTextRun = false
		adv, ok := s.scanBindIntSlot(n, *childNodeIdx)
		if !ok {
			return false
		}
		*childNodeIdx += adv
		return true

	default:
		// Control-flow boundaries (Cond, Switch, For, Suspense, Await, Portal,
		// ErrorBoundary) or RawHTML inside a row fall back to the cursor hydrator.
		return false
	}
}
