package config

import (
	"strings"
	"testing"
)

func TestValidateImagesConfig(t *testing.T) {
	tests := []struct {
		name    string
		images  ImagesConfig
		wantErr string
	}{
		{"defaults ok", ImagesConfig{}, ""},
		{"full ok", ImagesConfig{Dir: "img", Widths: []int{320, 640}, Formats: []string{"avif", "webp"}, Quality: map[string]int{"avif": 40, "jpeg": 80}, MaxPixels: 1000, Manifest: "ui/fw-images.json"}, ""},
		{"unknown format", ImagesConfig{Formats: []string{"gif"}}, "images.formats entry \"gif\""},
		{"duplicate format", ImagesConfig{Formats: []string{"webp", "webp"}}, "twice"},
		{"zero width", ImagesConfig{Widths: []int{0}}, "images.widths entry 0"},
		{"too many widths", ImagesConfig{Widths: make([]int, 17)}, "max 16"},
		{"quality out of range", ImagesConfig{Quality: map[string]int{"webp": 101}}, "between 1 and 100"},
		{"quality key", ImagesConfig{Quality: map[string]int{"png": 90}}, "images.quality key \"png\""},
		{"negative pixels", ImagesConfig{MaxPixels: -1}, "maxPixels"},
		{"dir escapes", ImagesConfig{Dir: "../secrets"}, "images.dir"},
		{"manifest not json", ImagesConfig{Manifest: "ui/manifest.txt"}, ".json"},
		{"manifest escapes", ImagesConfig{Manifest: "../fw-images.json"}, "images.manifest"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			cfg.Images = &tc.images
			err := Validate(cfg)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestImagesSectionAbsentChangesNothing(t *testing.T) {
	cfg := Default()
	if cfg.Images != nil {
		t.Fatal("default config must have no images section")
	}
	before := Revision(cfg)
	cfg.Images = nil
	if Revision(cfg) != before {
		t.Fatal("a nil images section must not change the config revision")
	}
}
