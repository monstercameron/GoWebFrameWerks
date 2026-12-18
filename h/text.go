package h

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Text creates a static text node.
func Text(s string) Node {
	return view.TextNode{Content: s}
}

// Int creates a static text node formatted from an int without reflection.
func Int(v int) Node {
	return view.TextNode{Content: strconv.Itoa(v)}
}

// Float creates a static text node formatted from a float64 with precision prec
// without reflection.
func Float(v float64, prec int) Node {
	return view.TextNode{Content: strconv.FormatFloat(v, 'f', prec, 64)}
}

// BindText binds a reactive string getter directly to a single DOM Text node.
func BindText(fn rx.Getter[string]) Node {
	if fn == nil {
		return view.TextNode{}
	}
	return &view.BindTextNode{
		Eval: func(tok view.TrackToken) string {
			return fn(toTrack(tok))
		},
	}
}

// BindInt binds a reactive int getter directly to a single DOM Text node with
// minimal allocations.
func BindInt(fn rx.Getter[int]) Node {
	if fn == nil {
		return view.TextNode{Content: "0"}
	}
	return &view.BindIntNode{
		Eval: func(tok view.TrackToken) int {
			return fn(toTrack(tok))
		},
	}
}

// TextIf renders text when when(t) is true, or an empty string otherwise.
func TextIf(when rx.Getter[bool], text rx.Getter[string]) Node {
	if when == nil || text == nil {
		return view.TextNode{}
	}
	return &view.BindTextNode{
		Eval: func(tok view.TrackToken) string {
			t := toTrack(tok)
			if !when(t) {
				return ""
			}
			return text(t)
		},
	}
}
