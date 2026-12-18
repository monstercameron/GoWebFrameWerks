// Package h provides GoWebFrameWerks's sealed typed HTML and SVG element
// builders, zero-reflect text nodes, XSS-safe attributes, controlled form
// bindings, refs, events, and fine-grained control flow.
package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Item is the sealed UI descriptor interface implemented by elements, text,
// typed attributes, typed CSS sheets, event handlers, refs, head directives,
// and control flow nodes.
type Item = view.Item

// Node is a mountable UI node (a subset of Item).
type Node = view.Node

// Rect describes an element's bounding client rectangle.
type Rect = view.Rect

// ScrollOpts configures ElRef.ScrollIntoView.
type ScrollOpts = view.ScrollOpts

func toTrack(tok view.TrackToken) *rx.Track {
	if t, ok := tok.(*rx.Track); ok && t != nil {
		return t
	}
	return rx.Untracked()
}
