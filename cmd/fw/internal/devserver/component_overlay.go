package devserver

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// componentOverlayTimers holds the pending auto-hide timer of each managed browser,
// so a new fw_highlight cancels the hide of the outline it replaces.
var componentOverlayTimers sync.Map // *ManagedBrowser -> *time.Timer

// drawComponentOverlay shows an fw_highlight outline in a managed browser with the
// CDP Overlay domain, which paints above the page without touching its DOM. The
// page reports the root rects (the DOM outline is skipped for managed sessions).
// Overlay.highlightRect draws one rectangle per call, so the outline is the union
// of the component's root rects. Clearing, or a highlight that found nothing,
// hides the outline.
func drawComponentOverlay(ctx context.Context, mb *ManagedBrowser, req mcpserver.HighlightRequest, res mcpserver.HighlightResult) error {
	page := mb.CDP()
	if page == nil {
		return nil
	}
	stopComponentOverlayTimer(mb)
	// Overlay needs the DOM domain enabled first.
	if err := page.Call(ctx, "DOM.enable", nil, nil); err != nil {
		return err
	}
	if err := page.Call(ctx, "Overlay.enable", nil, nil); err != nil {
		return err
	}
	if req.Clear || !res.Highlighted || len(res.Rects) == 0 {
		return page.Call(ctx, "Overlay.hideHighlight", nil, nil)
	}
	box := unionComponentRect(res.Rects)
	if err := page.Call(ctx, "Overlay.highlightRect", map[string]any{
		"x":            box.X,
		"y":            box.Y,
		"width":        box.Width,
		"height":       box.Height,
		"color":        map[string]any{"r": 249, "g": 115, "b": 22, "a": 0.14},
		"outlineColor": map[string]any{"r": 249, "g": 115, "b": 22},
	}, nil); err != nil {
		return err
	}
	if res.DurationMs > 0 {
		t := time.AfterFunc(time.Duration(res.DurationMs)*time.Millisecond, func() {
			hideCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = page.Call(hideCtx, "Overlay.hideHighlight", nil, nil)
		})
		componentOverlayTimers.Store(mb, t)
	}
	return nil
}

func stopComponentOverlayTimer(mb *ManagedBrowser) {
	if v, ok := componentOverlayTimers.LoadAndDelete(mb); ok {
		v.(*time.Timer).Stop()
	}
}

// unionComponentRect returns the smallest rectangle that holds every rect.
func unionComponentRect(rects []mcpserver.Rect) mcpserver.Rect {
	u := rects[0]
	maxX, maxY := u.X+u.Width, u.Y+u.Height
	for _, r := range rects[1:] {
		if r.X < u.X {
			u.X = r.X
		}
		if r.Y < u.Y {
			u.Y = r.Y
		}
		if r.X+r.Width > maxX {
			maxX = r.X + r.Width
		}
		if r.Y+r.Height > maxY {
			maxY = r.Y + r.Height
		}
	}
	u.Width, u.Height = maxX-u.X, maxY-u.Y
	return u
}
