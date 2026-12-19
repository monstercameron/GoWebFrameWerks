package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestIssue28ImageSrcsetEncodesCandidateURLs pins issue #28 H-07: a comma or
// whitespace inside a source URL must be percent-encoded in each srcset
// candidate so the candidate still names the same file.
func TestIssue28ImageSrcsetEncodesCandidateURLs(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "comma in CDN transform segment",
			src:  "/w_300,h_200/x.jpg",
			want: "/w_300%2Ch_200/x-320w.jpg 320w, /w_300%2Ch_200/x-640w.jpg 640w",
		},
		{
			name: "space in file name",
			src:  "/my photo.jpg",
			want: "/my%20photo-320w.jpg 320w, /my%20photo-640w.jpg 640w",
		},
		{
			name: "plain URL unchanged",
			src:  "/a.jpg",
			want: "/a-320w.jpg 320w, /a-640w.jpg 640w",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := h.Image(tc.src, "x", h.ImageWidths(320, 640))
			attrs := elemAttrs(node.(*view.ElementNode))
			if got := attrs["srcset"]; got != tc.want {
				t.Fatalf("got srcset %q, want %q", got, tc.want)
			}
		})
	}
}

// TestIssue28ImagePictureSourceSrcsetEncodesCandidateURLs pins the same
// encoding for <source> srcset values emitted for ImageFormats, with and
// without ImageWidths.
func TestIssue28ImagePictureSourceSrcsetEncodesCandidateURLs(t *testing.T) {
	tests := []struct {
		name string
		src  string
		opts []h.ImageOption
		want string
	}{
		{
			name: "widths with comma",
			src:  "/a,b.jpg",
			opts: []h.ImageOption{h.ImageWidths(320, 640), h.ImageFormats("webp")},
			want: "/a%2Cb-320w.webp 320w, /a%2Cb-640w.webp 640w",
		},
		{
			name: "no widths with space",
			src:  "/my photo.jpg",
			opts: []h.ImageOption{h.ImageFormats("webp")},
			want: "/my%20photo.webp",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pic, ok := h.Image(tc.src, "x", tc.opts...).(*view.ElementNode)
			if !ok || pic.Tag != "picture" {
				t.Fatalf("got non-picture node, want <picture>")
			}
			var source *view.ElementNode
			for _, c := range childElements(pic) {
				if c.Tag == "source" {
					source = c
					break
				}
			}
			if source == nil {
				t.Fatalf("picture has no <source>")
			}
			if got := elemAttrs(source)["srcset"]; got != tc.want {
				t.Fatalf("got srcset %q, want %q", got, tc.want)
			}
		})
	}
}
