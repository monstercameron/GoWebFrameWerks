//go:build js && wasm

package anim

import (
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func applyPopLayout(el view.ElementHandle, rect view.Rect) {
	if el == nil {
		return
	}
	raw, ok := el.RawJS()
	if !ok {
		return
	}
	jsEl, ok := raw.(js.Value)
	if !ok || jsEl.IsUndefined() || jsEl.IsNull() {
		return
	}
	style := jsEl.Get("style")
	if style.IsUndefined() || style.IsNull() {
		return
	}
	style.Set("position", "absolute")
	style.Set("top", formatPx(rect.Top))
	style.Set("left", formatPx(rect.Left))
	style.Set("width", formatPx(rect.Width))
	style.Set("height", formatPx(rect.Height))
}

func formatPx(v float64) string {
	var buf [32]byte
	b := strconv.AppendFloat(buf[:0], v, 'f', 2, 64)
	b = append(b, "px"...)
	return string(b)
}

// canPlay reports whether an animation started on el now would run. In a
// browser one that starts outside the page stays at its first keyframe.
func canPlay(el view.ElementHandle) bool { return el.IsConnected() }
