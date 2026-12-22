package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestImageLoadingOptions(t *testing.T) {
	tests := []struct {
		name         string
		opts         []h.ImageOption
		wantLoading  string
		wantDecoding string
		wantFetch    string
		wantHasFetch bool
	}{
		{
			name:         "defaults",
			wantLoading:  "lazy",
			wantDecoding: "async",
		},
		{
			name:         "eager keeps async decoding and no fetchpriority",
			opts:         []h.ImageOption{h.ImageEager()},
			wantLoading:  "eager",
			wantDecoding: "async",
		},
		{
			name:         "fetchpriority high",
			opts:         []h.ImageOption{h.ImageFetchPriority("high")},
			wantLoading:  "lazy",
			wantDecoding: "async",
			wantFetch:    "high",
			wantHasFetch: true,
		},
		{
			name:         "fetchpriority is case and space tolerant",
			opts:         []h.ImageOption{h.ImageFetchPriority("  LOW ")},
			wantLoading:  "lazy",
			wantDecoding: "async",
			wantFetch:    "low",
			wantHasFetch: true,
		},
		{
			name:         "unknown fetchpriority is ignored",
			opts:         []h.ImageOption{h.ImageFetchPriority("urgent")},
			wantLoading:  "lazy",
			wantDecoding: "async",
		},
		{
			name:         "decoding async",
			opts:         []h.ImageOption{h.ImageDecoding("async")},
			wantLoading:  "lazy",
			wantDecoding: "async",
		},
		{
			name:         "decoding sync",
			opts:         []h.ImageOption{h.ImageDecoding("sync")},
			wantLoading:  "lazy",
			wantDecoding: "sync",
		},
		{
			name:         "unknown decoding is ignored",
			opts:         []h.ImageOption{h.ImageDecoding("later")},
			wantLoading:  "lazy",
			wantDecoding: "async",
		},
		{
			name:         "priority shortcut keeps its output",
			opts:         []h.ImageOption{h.ImagePriority()},
			wantLoading:  "eager",
			wantDecoding: "sync",
			wantFetch:    "high",
			wantHasFetch: true,
		},
		{
			name:         "options after priority override it",
			opts:         []h.ImageOption{h.ImagePriority(), h.ImageDecoding("async"), h.ImageFetchPriority("auto")},
			wantLoading:  "eager",
			wantDecoding: "async",
			wantFetch:    "auto",
			wantHasFetch: true,
		},
		{
			name:         "options before priority are overridden by it",
			opts:         []h.ImageOption{h.ImageDecoding("async"), h.ImagePriority()},
			wantLoading:  "eager",
			wantDecoding: "sync",
			wantFetch:    "high",
			wantHasFetch: true,
		},
		{
			name:         "above fold item 0 is the LCP candidate",
			opts:         []h.ImageOption{h.ImageAboveFold(0)},
			wantLoading:  "eager",
			wantDecoding: "async",
			wantFetch:    "high",
			wantHasFetch: true,
		},
		{
			name:         "above fold items 1 to 3 are eager",
			opts:         []h.ImageOption{h.ImageAboveFold(3)},
			wantLoading:  "eager",
			wantDecoding: "async",
		},
		{
			name:         "above fold later items are lazy",
			opts:         []h.ImageOption{h.ImageAboveFold(4)},
			wantLoading:  "lazy",
			wantDecoding: "async",
		},
		{
			name:         "above fold negative index is lazy",
			opts:         []h.ImageOption{h.ImageAboveFold(-1)},
			wantLoading:  "lazy",
			wantDecoding: "async",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			el := h.Image("/img/thumb.jpg", "Thumb", tc.opts...).(*view.ElementNode)
			attrs := elemAttrs(el)
			if attrs["loading"] != tc.wantLoading {
				t.Fatalf("loading = %q, want %q", attrs["loading"], tc.wantLoading)
			}
			if attrs["decoding"] != tc.wantDecoding {
				t.Fatalf("decoding = %q, want %q", attrs["decoding"], tc.wantDecoding)
			}
			fetch, hasFetch := attrs["fetchpriority"]
			if hasFetch != tc.wantHasFetch || fetch != tc.wantFetch {
				t.Fatalf("fetchpriority = %q (present %v), want %q (present %v)", fetch, hasFetch, tc.wantFetch, tc.wantHasFetch)
			}
		})
	}
}

func TestImageAboveFoldGridRow(t *testing.T) {
	// A row of four thumbnails above the fold: the first is the LCP candidate,
	// the next three are eager, and the rest are lazy.
	want := []string{"eager", "eager", "eager", "eager", "lazy", "lazy"}
	for i, wantLoading := range want {
		el := h.Image("/img/t.jpg", "", h.ImageAboveFold(i)).(*view.ElementNode)
		if got := elemAttrs(el)["loading"]; got != wantLoading {
			t.Fatalf("item %d loading = %q, want %q", i, got, wantLoading)
		}
	}
}
