package h

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestSrcPreviewSetsTheURL(t *testing.T) {
	tests := []struct {
		name string
		p    PreviewURL
		want view.Attr
		item bool
	}{
		{name: "zero", p: PreviewURL{}},
		{name: "blob", p: PreviewURL{url: "blob:http://localhost/abc"}, item: true,
			want: view.Attr{Name: "src", Value: "blob:http://localhost/abc", Set: true, BypassURLSanitize: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SrcPreview(tc.p)
			if !tc.item {
				if got != nil {
					t.Fatalf("SrcPreview(zero) = %v, want nil", got)
				}
				return
			}
			if got != Item(tc.want) {
				t.Errorf("SrcPreview() = %v, want %v", got, tc.want)
			}
		})
	}
}
