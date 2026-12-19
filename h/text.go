package h

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// T creates a static text node.
func T(s string) Node {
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

// Text binds a reactive string getter directly to a single DOM Text node. It
// is the reactive counterpart of T. Pass a projection instead of a closure
// when the text is one field or a formatted value:
// h.Text(rx.View(item.Get, Book.Author)).
func Text(fn rx.Getter[string]) Node {
	if fn == nil {
		return view.TextNode{}
	}
	return &view.BindTextNode{
		Eval: func(tok view.TrackToken) string {
			return fn(toTrack(tok))
		},
	}
}

// bindInt binds a reactive int getter directly to a single DOM Text node with
// minimal allocations.
func bindInt(fn rx.Getter[int]) Node {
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

// TextInt binds a reactive integer getter directly to a single DOM Text node,
// formatted in base 10 without fmt or reflection. Any integer type is
// accepted, including named types and uint64 values above math.MaxInt64; for
// floats, format with rx.View(g, format) and pass the result to Text. A nil g
// renders "0".
func TextInt[T rx.Integer](g rx.Getter[T]) Node {
	if g == nil {
		return bindInt(nil)
	}
	// A signed type always fits the 64-bit int of the int text node, which
	// formats without allocating. The comparison is constant for each type
	// shape, so only one of the two paths is compiled into an instantiation.
	var zero T
	if strconv.IntSize == 64 && zero-1 < 0 {
		return &view.BindIntNode{
			Eval: func(tok view.TrackToken) int {
				return int(g(toTrack(tok)))
			},
		}
	}
	return Text(func(t *rx.Track) string {
		v := g(t)
		return integerString(v < 0, int64(v), uint64(v))
	})
}

// integerString is the non-generic core of TextInt: signed values arrive as
// i with neg set, everything else as u.
func integerString(neg bool, i int64, u uint64) string {
	if neg {
		return strconv.FormatInt(i, 10)
	}
	return strconv.FormatUint(u, 10)
}
