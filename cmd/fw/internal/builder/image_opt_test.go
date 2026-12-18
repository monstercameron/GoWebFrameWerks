package builder

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeTestGradientImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / max(1, w-1)),
				G: uint8((y * 255) / max(1, h-1)),
				B: 180,
				A: 255,
			})
		}
	}
	return img
}

func TestOptimizeImagesDownscalesAndWritesManifest(t *testing.T) {
	srcDir := t.TempDir()
	outDir := t.TempDir()

	// Create 1000x500 PNG in nested dir -> should generate 320w and 640w, skip 1280w (no upscale).
	nested := filepath.Join(srcDir, "hero")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	pngFile := filepath.Join(nested, "banner.png")
	f, err := os.Create(pngFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, makeTestGradientImage(1000, 500)); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	// Create 400x200 JPEG -> should generate only 320w (never upscale to 640w or 1280w).
	jpgFile := filepath.Join(srcDir, "thumb.jpg")
	jf, err := os.Create(jpgFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(jf, makeTestGradientImage(400, 200), &jpeg.Options{Quality: 90}); err != nil {
		_ = jf.Close()
		t.Fatal(err)
	}
	_ = jf.Close()

	// Create tiny 200x100 PNG -> should produce 0 variants (no upscale) and still emit blur placeholder.
	smallFile := filepath.Join(srcDir, "icon.png")
	sf, err := os.Create(smallFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(sf, makeTestGradientImage(200, 100)); err != nil {
		_ = sf.Close()
		t.Fatal(err)
	}
	_ = sf.Close()

	entries, err := OptimizeImages(srcDir, outDir, ImageOptOptions{})
	if err != nil {
		t.Fatalf("OptimizeImages failed: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d: %+v", len(entries), entries)
	}

	bySource := make(map[string]OptimizedImageEntry, len(entries))
	for _, e := range entries {
		bySource[e.Source] = e
		if !strings.HasPrefix(e.BlurDataURL, "data:image/png;base64,") {
			t.Fatalf("invalid BlurDataURL for %s: %q", e.Source, e.BlurDataURL)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(e.BlurDataURL, "data:image/png;base64,"))
		if err != nil {
			t.Fatalf("blur base64 decode failed for %s: %v", e.Source, err)
		}
		blurImg, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("blur png decode failed for %s: %v", e.Source, err)
		}
		if blurImg.Bounds().Dx() != 16 || blurImg.Bounds().Dy() != 8 {
			t.Errorf("expected 16x8 blur placeholder for %s, got %dx%d", e.Source, blurImg.Bounds().Dx(), blurImg.Bounds().Dy())
		}
	}

	banner := bySource["hero/banner.png"]
	if banner.OrigWidth != 1000 || banner.OrigHeight != 500 || len(banner.Variants) != 2 {
		t.Fatalf("unexpected banner entry: %+v", banner)
	}
	if banner.Variants[0].File != "hero/banner-320w.png" || banner.Variants[0].Width != 320 || banner.Variants[0].Height != 160 {
		t.Errorf("unexpected banner 320w variant: %+v", banner.Variants[0])
	}
	if banner.Variants[1].File != "hero/banner-640w.png" || banner.Variants[1].Width != 640 || banner.Variants[1].Height != 320 {
		t.Errorf("unexpected banner 640w variant: %+v", banner.Variants[1])
	}
	// Verify written variant image decodes to exact dimensions.
	vf, err := os.Open(filepath.Join(outDir, "hero", "banner-320w.png"))
	if err != nil {
		t.Fatal(err)
	}
	vImg, err := png.Decode(vf)
	_ = vf.Close()
	if err != nil {
		t.Fatal(err)
	}
	if vImg.Bounds().Dx() != 320 || vImg.Bounds().Dy() != 160 {
		t.Errorf("decoded banner-320w.png = %dx%d, want 320x160", vImg.Bounds().Dx(), vImg.Bounds().Dy())
	}

	thumb := bySource["thumb.jpg"]
	if len(thumb.Variants) != 1 || thumb.Variants[0].File != "thumb-320w.jpg" || thumb.Variants[0].Bytes <= 0 {
		t.Fatalf("unexpected thumb entry: %+v", thumb)
	}

	icon := bySource["icon.png"]
	if len(icon.Variants) != 0 {
		t.Fatalf("expected 0 variants (no upscale) for 200px icon, got %+v", icon.Variants)
	}

	// Verify images-manifest.json exists and parses cleanly.
	manifestRaw, err := os.ReadFile(filepath.Join(outDir, "images-manifest.json"))
	if err != nil {
		t.Fatalf("read images-manifest.json failed: %v", err)
	}
	var manifest ImagesManifest
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatalf("unmarshal images-manifest.json failed: %v", err)
	}
	if manifest.Version != 1 || len(manifest.Images) != 3 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
}
