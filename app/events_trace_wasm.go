//go:build js && wasm && fwdev

package app

import (
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// eventTrace names the element of a handler's last activation for its
// performance span.
type eventTrace struct{ target string }

// note records the event target as "tag#id".
func (t *eventTrace) note(el js.Value) {
	t.target = strings.ToLower(jsString(el.Get("tagName")))
	if id := jsString(el.Get("id")); id != "" {
		t.target += "#" + id
	}
}

// span records the handler run that started at startMs.
func (t *eventTrace) span(event string, startMs float64) {
	devhook.TraceSpan("Events", "on:"+event, "secondary", startMs, t.target)
}
