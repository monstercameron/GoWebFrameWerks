package builder

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ImageOptOptions configures build-time responsive image resizing and blur
// placeholder generation.
type ImageOptOptions struct {
	Widths    []int `json:"widths,omitempty"`
	Quality   int   `json:"quality,omitempty"`
	BlurWidth int   `json:"blurWidth,omitempty"`
}

// ImageVariant describes a single generated downscaled image variant.
type ImageVariant struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	File   string `json:"file"`
	Bytes  int64  `json:"bytes"`
}

// OptimizedImageEntry records the original dimensions, inline PNG blur data
// URL, and generated responsive variants for a source image.
type OptimizedImageEntry struct {
	Source      string         `json:"source"`
	BlurDataURL string         `json:"blurDataURL"`
	OrigWidth   int            `json:"origWidth"`
	OrigHeight  int            `json:"origHeight"`
	Variants    []ImageVariant `json:"variants"`
}

// ImagesManifest is written to `<outDir>/images-manifest.json` by OptimizeImages.
type ImagesManifest struct {
	Version int                   `json:"version"`
	Images  []OptimizedImageEntry `json:"images"`
}

func normalizeImageOptOptions(opts ImageOptOptions) ImageOptOptions {
	if len(opts.Widths) == 0 {
		opts.Widths = []int{320, 640, 1280}
	} else {
		seen := make(map[int]bool, len(opts.Widths))
		clean := make([]int, 0, len(opts.Widths))
		for _, w := range opts.Widths {
			if w > 0 && !seen[w] {
				seen[w] = true
				clean = append(clean, w)
			}
		}
		if len(clean) == 0 {
			clean = []int{320, 640, 1280}
		}
		sort.Ints(clean)
		opts.Widths = clean
	}
	if opts.Quality <= 0 || opts.Quality > 100 {
		opts.Quality = 82
	}
	if opts.BlurWidth <= 0 {
		opts.BlurWidth = 16
	}
	return opts
}

// OptimizeImages walks srcDir for PNG and JPEG assets, bilinearly downscales
// each image to every configured target width smaller than the original (never
// upscaling), writes `<stem>-<w>w.<ext>` variants into outDir, generates a tiny
// base64 PNG blur placeholder data URL, and writes `images-manifest.json`.
func OptimizeImages(srcDir, outDir string, opts ImageOptOptions) ([]OptimizedImageEntry, error) {
	if strings.TrimSpace(srcDir) == "" {
		return nil, fmt.Errorf("image opt: srcDir must not be empty")
	}
	if strings.TrimSpace(outDir) == "" {
		return nil, fmt.Errorf("image opt: outDir must not be empty")
	}
	opts = normalizeImageOptOptions(opts)

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("image opt: mkdir %s: %w", outDir, err)
	}
	cleanOut := filepath.Clean(outDir)

	entries := []OptimizedImageEntry{} // non-nil so an empty site writes "images": [] not null
	err := filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != srcDir && skipScanDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
			return nil
		}

		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)

		f, err := os.Open(p)
		if err != nil {
			return fmt.Errorf("image opt: open %s: %w", p, err)
		}
		img, _, err := image.Decode(f)
		_ = f.Close()
		if err != nil {
			return fmt.Errorf("image opt: decode %s: %w", p, err)
		}

		bounds := img.Bounds()
		origW, origH := bounds.Dx(), bounds.Dy()
		if origW <= 0 || origH <= 0 {
			return fmt.Errorf("image opt: invalid dimensions %dx%d for %s", origW, origH, p)
		}

		relDir := filepath.Dir(rel)
		stem := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))

		var variants []ImageVariant
		for _, targetW := range opts.Widths {
			if targetW >= origW {
				// Never upscale.
				continue
			}
			targetH := scaleHeight(origW, origH, targetW)
			resized := resizeBilinear(img, targetW, targetH)

			var buf bytes.Buffer
			if ext == ".png" {
				if err := png.Encode(&buf, resized); err != nil {
					return fmt.Errorf("image opt: encode png %s (%dw): %w", relSlash, targetW, err)
				}
			} else {
				if err := jpeg.Encode(&buf, resized, &jpeg.Options{Quality: opts.Quality}); err != nil {
					return fmt.Errorf("image opt: encode jpeg %s (%dw): %w", relSlash, targetW, err)
				}
			}

			outName := fmt.Sprintf("%s-%dw%s", stem, targetW, ext)
			relOut := outName
			if relDir != "." && relDir != "" {
				relOut = filepath.Join(relDir, outName)
			}
			dstPath := filepath.Join(cleanOut, relOut)
			if !strings.HasPrefix(filepath.Clean(dstPath), cleanOut+string(os.PathSeparator)) && filepath.Clean(dstPath) != cleanOut {
				return fmt.Errorf("image opt: destination escapes outDir: %s", relOut)
			}
			if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
				return fmt.Errorf("image opt: mkdir %s: %w", filepath.Dir(dstPath), err)
			}
			if err := os.WriteFile(dstPath, buf.Bytes(), 0o644); err != nil {
				return fmt.Errorf("image opt: write %s: %w", dstPath, err)
			}

			variants = append(variants, ImageVariant{
				Width:  targetW,
				Height: targetH,
				File:   filepath.ToSlash(relOut),
				Bytes:  int64(buf.Len()),
			})
		}

		blurW := opts.BlurWidth
		if origW < blurW {
			blurW = origW
		}
		blurH := scaleHeight(origW, origH, blurW)
		blurImg := resizeBilinear(img, blurW, blurH)
		var blurBuf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&blurBuf, blurImg); err != nil {
			return fmt.Errorf("image opt: encode blur placeholder %s: %w", relSlash, err)
		}
		blurURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(blurBuf.Bytes())

		entries = append(entries, OptimizedImageEntry{
			Source:      relSlash,
			BlurDataURL: blurURL,
			OrigWidth:   origW,
			OrigHeight:  origH,
			Variants:    variants,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Source < entries[j].Source
	})

	manifest := ImagesManifest{
		Version: 1,
		Images:  entries,
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("image opt: marshal manifest: %w", err)
	}
	encoded = append(encoded, '\n')
	manifestPath := filepath.Join(cleanOut, "images-manifest.json")
	if err := os.WriteFile(manifestPath, encoded, 0o644); err != nil {
		return nil, fmt.Errorf("image opt: write manifest %s: %w", manifestPath, err)
	}

	return entries, nil
}

func scaleHeight(origW, origH, targetW int) int {
	h := int(math.Round(float64(origH) * float64(targetW) / float64(origW)))
	if h < 1 {
		return 1
	}
	return h
}

func nrgbaAt(src image.Image, x, y int) color.NRGBA {
	switch img := src.(type) {
	case *image.NRGBA:
		return img.NRGBAAt(x, y)
	case *image.RGBA:
		return color.NRGBAModel.Convert(img.RGBAAt(x, y)).(color.NRGBA)
	default:
		return color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
	}
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

// resizeBilinear scales src to dstW x dstH using bilinear interpolation over
// non-premultiplied NRGBA channels.
func resizeBilinear(src image.Image, dstW, dstH int) *image.NRGBA {
	bounds := src.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	minX := bounds.Min.X
	minY := bounds.Min.Y

	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if dstW <= 0 || dstH <= 0 || srcW <= 0 || srcH <= 0 {
		return dst
	}

	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)

	for dy := 0; dy < dstH; dy++ {
		sy := (float64(dy)+0.5)*scaleY - 0.5
		if sy < 0 {
			sy = 0
		}
		if sy > float64(srcH-1) {
			sy = float64(srcH - 1)
		}
		y0 := int(math.Floor(sy))
		y1 := y0 + 1
		if y1 >= srcH {
			y1 = srcH - 1
		}
		fy := sy - float64(y0)
		wy0 := 1.0 - fy

		for dx := 0; dx < dstW; dx++ {
			sx := (float64(dx)+0.5)*scaleX - 0.5
			if sx < 0 {
				sx = 0
			}
			if sx > float64(srcW-1) {
				sx = float64(srcW - 1)
			}
			x0 := int(math.Floor(sx))
			x1 := x0 + 1
			if x1 >= srcW {
				x1 = srcW - 1
			}
			fx := sx - float64(x0)
			wx0 := 1.0 - fx

			c00 := nrgbaAt(src, minX+x0, minY+y0)
			c10 := nrgbaAt(src, minX+x1, minY+y0)
			c01 := nrgbaAt(src, minX+x0, minY+y1)
			c11 := nrgbaAt(src, minX+x1, minY+y1)

			w00 := wx0 * wy0
			w10 := fx * wy0
			w01 := wx0 * fy
			w11 := fx * fy

			r := float64(c00.R)*w00 + float64(c10.R)*w10 + float64(c01.R)*w01 + float64(c11.R)*w11
			g := float64(c00.G)*w00 + float64(c10.G)*w10 + float64(c01.G)*w01 + float64(c11.G)*w11
			b := float64(c00.B)*w00 + float64(c10.B)*w10 + float64(c01.B)*w01 + float64(c11.B)*w11
			a := float64(c00.A)*w00 + float64(c10.A)*w10 + float64(c01.A)*w01 + float64(c11.A)*w11

			dst.SetNRGBA(dx, dy, color.NRGBA{
				R: clampByte(r),
				G: clampByte(g),
				B: clampByte(b),
				A: clampByte(a),
			})
		}
	}
	return dst
}
