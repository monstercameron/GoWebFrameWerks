//go:build js && wasm

package app

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestFastMountPreservesLeadingLFInPreformattedText(t *testing.T) {
	for _, tag := range []string{"pre", "listing"} {
		t.Run(tag, func(t *testing.T) {
			el := &view.ElementNode{
				Tag:   tag,
				Items: []view.Item{view.TextNode{Content: "\nline1\nline2"}},
			}
			want := "<" + tag + ">\n\nline1\nline2</" + tag + ">"
			got := serializeFastElementHTML(el)
			if got != want {
				t.Fatalf("serialized HTML = %q, want %q", got, want)
			}
		})
	}
}
