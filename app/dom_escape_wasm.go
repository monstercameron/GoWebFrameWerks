//go:build js && wasm

package app

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/simdfast"
)

func writeEscapedText(b *htmlBuf, s string) {
	if simdfast.Enabled && len(s) >= 16 {
		idx := simdfast.FindHTMLEscapeText(s)
		if idx < 0 {
			b.writeString(s)
			return
		}
		writeEscapedTextSlow(b, s, idx)
		return
	}
	for i := 0; i < len(s); i++ {
		if htmlEscapeMask[s[i]]&1 != 0 {
			writeEscapedTextSlow(b, s, i)
			return
		}
	}
	b.writeString(s)
}

//go:noinline
func writeEscapedTextSlow(b *htmlBuf, s string, first int) {
	start := 0
	for i := first; i < len(s); i++ {
		if htmlEscapeMask[s[i]]&1 == 0 {
			continue
		}
		if i > start {
			b.writeString(s[start:i])
		}
		switch s[i] {
		case '&':
			b.writeString("&amp;")
		case '<':
			b.writeString("&lt;")
		case '>':
			b.writeString("&gt;")
		}
		start = i + 1
	}
	if start < len(s) {
		b.writeString(s[start:])
	}
}

func writeEscapedAttr(b *htmlBuf, s string) {
	if simdfast.Enabled && len(s) >= 16 {
		idx := simdfast.FindHTMLEscapeAttr(s)
		if idx < 0 {
			b.writeString(s)
			return
		}
		writeEscapedAttrSlow(b, s, idx)
		return
	}
	for i := 0; i < len(s); i++ {
		if htmlEscapeMask[s[i]]&2 != 0 {
			writeEscapedAttrSlow(b, s, i)
			return
		}
	}
	b.writeString(s)
}

//go:noinline
func writeEscapedAttrSlow(b *htmlBuf, s string, first int) {
	start := 0
	for i := first; i < len(s); i++ {
		if htmlEscapeMask[s[i]]&2 == 0 {
			continue
		}
		if i > start {
			b.writeString(s[start:i])
		}
		switch s[i] {
		case '&':
			b.writeString("&amp;")
		case '<':
			b.writeString("&lt;")
		case '>':
			b.writeString("&gt;")
		case '"':
			b.writeString("&#34;")
		case '\'':
			b.writeString("&#39;")
		}
		start = i + 1
	}
	if start < len(s) {
		b.writeString(s[start:])
	}
}

func intToString(v int) string {
	return strconv.Itoa(v)
}

func writeInt(b *strings.Builder, v int) {
	var buf [24]byte
	b.Write(strconv.AppendInt(buf[:0], int64(v), 10))
}

func writeIntBuf(b *htmlBuf, v int) {
	b.buf = strconv.AppendInt(b.buf, int64(v), 10)
}

func joinNonEmpty(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + " " + b
}
