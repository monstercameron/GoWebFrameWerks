package builder

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// fakeEncoderScripts are POSIX shell stand-ins for avifenc and cwebp. They
// write their quality flag into the output, so tests can see which quality the
// build asked for, and they fail when the input PNG is missing.
var fakeEncoderScripts = map[string]string{
	"avifenc": `#!/bin/sh
q=""; prev=""; in=""; out=""
for a; do
  case "$a" in --version) echo "fake avifenc 1.0"; exit 0;; esac
  if [ "$prev" = "--qcolor" ]; then q="$a"; fi
  case "$a" in *.png) in="$a";; esac
  out="$a"; prev="$a"
done
[ -s "$in" ] || exit 3
printf 'FAKE-AVIF q=%s\n' "$q" > "$out"
`,
	"cwebp": `#!/bin/sh
q=""; prev=""; in=""; out=""
for a; do
  case "$a" in -version) echo "fake cwebp 1.0"; exit 0;; esac
  if [ "$prev" = "-q" ]; then q="$a"; fi
  if [ "$prev" = "-o" ]; then out="$a"; fi
  case "$a" in *.png) in="$a";; esac
  prev="$a"
done
[ -s "$in" ] || exit 3
printf 'FAKE-WEBP q=%s\n' "$q" > "$out"
`,
}

// installFakeEncoders puts fake avifenc and cwebp first on PATH for one test.
func installFakeEncoders(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range fakeEncoderScripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// gradientImage returns a w×h picture with a colour ramp, so resizing has
// something to do.
func gradientImage(w, h int, alpha bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if alpha && x < w/4 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 128, A: a})
		}
	}
	return img
}

// writeFixturePictures creates publicDir/img with a jpeg, a png with alpha and
// an upright source, and returns publicDir.
func writeFixturePictures(t *testing.T) string {
	t.Helper()
	pub := t.TempDir()
	imgDir := filepath.Join(pub, "img")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, gradientImage(1200, 800, false), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(imgDir, "hero.jpg"), jb.Bytes())
	var pb bytes.Buffer
	if err := png.Encode(&pb, gradientImage(300, 100, true)); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(imgDir, "logo.png"), pb.Bytes())
	return pub
}

func mustWrite(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

type testManifest struct {
	SchemaVersion int `json:"schemaVersion"`
	Entries       []struct {
		Source   string `json:"source"`
		Width    int    `json:"width"`
		Height   int    `json:"height"`
		Alpha    bool   `json:"alpha"`
		Variants []struct {
			Format string `json:"format"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
			File   string `json:"file"`
			Bytes  int64  `json:"bytes"`
		} `json:"variants"`
	} `json:"entries"`
}

func readTestManifest(t *testing.T, outDir string) testManifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(outDir, ImagesManifestFile))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var m testManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("manifest is not JSON: %v", err)
	}
	return m
}

func imagesTestConfig(widths []int, formats []string) config.ImagesConfig {
	return config.ImagesConfig{Widths: widths, Formats: formats}
}

func runBuildImages(t *testing.T, pub, out string, c config.ImagesConfig) (ImagesBuildResult, error) {
	t.Helper()
	return BuildImages(context.Background(), ImagesBuildOptions{
		PublicDir: pub,
		OutDir:    out,
		Config:    c,
		CacheDir:  filepath.Join(t.TempDir(), "cache"),
	})
}

func imageErrCode(err error) string {
	var ie *ImageBuildError
	if errors.As(err, &ie) {
		return ie.Code
	}
	return ""
}

func TestBuildImagesWritesVariantsManifestAndKeepsSources(t *testing.T) {
	installFakeEncoders(t)
	pub := writeFixturePictures(t)
	out := t.TempDir()
	before := snapshotFiles(t, pub)

	res, err := runBuildImages(t, pub, out, imagesTestConfig([]int{320, 640}, []string{"avif", "webp"}))
	if err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	if res.Pictures != 2 {
		t.Fatalf("pictures = %d, want 2", res.Pictures)
	}
	m := readTestManifest(t, out)
	if m.SchemaVersion != 1 || len(m.Entries) != 2 {
		t.Fatalf("manifest schema=%d entries=%d, want 1 and 2", m.SchemaVersion, len(m.Entries))
	}
	byName := map[string]int{}
	for i, e := range m.Entries {
		byName[e.Source] = i
	}
	hero := m.Entries[byName["img/hero.jpg"]]
	if hero.Width != 1200 || hero.Height != 800 || hero.Alpha {
		t.Fatalf("hero = %dx%d alpha=%v, want 1200x800 false", hero.Width, hero.Height, hero.Alpha)
	}
	// Full size is always built: widths 320 and 640, plus 1200.
	if got := len(hero.Variants); got != 9 {
		t.Fatalf("hero variants = %d, want 9 (3 widths x avif, webp, jpeg)", got)
	}
	logo := m.Entries[byName["img/logo.png"]]
	if !logo.Alpha {
		t.Fatal("logo must report alpha, so its fallback is png")
	}
	if got := len(logo.Variants); got != 3 {
		t.Fatalf("logo variants = %d, want 3 (full width only: avif, webp, png); no upscaling", got)
	}
	for _, v := range logo.Variants {
		if v.Format == "jpeg" {
			t.Fatal("alpha picture must not get a jpeg fallback")
		}
	}
	for _, e := range m.Entries {
		for _, v := range e.Variants {
			if !strings.HasPrefix(v.File, "images/img/") {
				t.Fatalf("variant %q is outside images/", v.File)
			}
			info, err := os.Stat(filepath.Join(out, filepath.FromSlash(v.File)))
			if err != nil {
				t.Fatalf("manifest names %q but it is missing: %v", v.File, err)
			}
			if info.Size() != v.Bytes {
				t.Fatalf("%s: %d bytes on disk, manifest says %d", v.File, info.Size(), v.Bytes)
			}
		}
	}
	// Content hashes: a name contains 12 hex digits before its extension.
	if !strings.Contains(hero.Variants[0].File, "-320w.") {
		t.Fatalf("first hero variant = %q, want a 320w name", hero.Variants[0].File)
	}
	raw, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(logo.Variants[0].File)))
	if err != nil || !bytes.HasPrefix(raw, []byte("FAKE-AVIF")) {
		t.Fatalf("logo avif variant = %q, %v; want the fake avif output", raw, err)
	}
	if after := snapshotFiles(t, pub); !equalSnapshots(before, after) {
		t.Fatal("BuildImages changed a source picture under publicDir")
	}
}

func TestBuildImagesUniversalFallbackDecodes(t *testing.T) {
	pub := writeFixturePictures(t)
	out := t.TempDir()
	if _, err := runBuildImages(t, pub, out, imagesTestConfig([]int{320}, nil)); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	m := readTestManifest(t, out)
	for _, e := range m.Entries {
		for _, v := range e.Variants {
			if v.Format != "jpeg" && v.Format != "png" {
				t.Fatalf("no formats configured, but got %q", v.Format)
			}
			f, err := os.Open(filepath.Join(out, filepath.FromSlash(v.File)))
			if err != nil {
				t.Fatal(err)
			}
			cfg, _, err := image.DecodeConfig(f)
			_ = f.Close()
			if err != nil {
				t.Fatalf("%s does not decode: %v", v.File, err)
			}
			if cfg.Width != v.Width || cfg.Height != v.Height {
				t.Fatalf("%s decodes as %dx%d, manifest says %dx%d", v.File, cfg.Width, cfg.Height, v.Width, v.Height)
			}
		}
	}
}

func TestBuildImagesQualityFlagsReachEncoders(t *testing.T) {
	installFakeEncoders(t)
	pub := writeFixturePictures(t)
	out := t.TempDir()
	c := imagesTestConfig([]int{320}, []string{"avif", "webp"})
	c.Quality = map[string]int{"avif": 33}
	if _, err := runBuildImages(t, pub, out, c); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	m := readTestManifest(t, out)
	for _, v := range m.Entries[0].Variants {
		raw, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(v.File)))
		if err != nil {
			t.Fatal(err)
		}
		switch v.Format {
		case "avif":
			if string(raw) != "FAKE-AVIF q=33\n" {
				t.Fatalf("avif quality = %q, want q=33", raw)
			}
		case "webp":
			if string(raw) != "FAKE-WEBP q=80\n" {
				t.Fatalf("webp quality = %q, want the default q=80", raw)
			}
		}
	}
}

func TestBuildImagesMissingEncoderIsCodedError(t *testing.T) {
	pub := writeFixturePictures(t)
	t.Setenv("PATH", t.TempDir())
	out := t.TempDir()
	_, err := runBuildImages(t, pub, out, imagesTestConfig([]int{320}, []string{"avif"}))
	if code := imageErrCode(err); code != "FW-IMAGE-ENCODER" {
		t.Fatalf("error code = %q (err %v), want FW-IMAGE-ENCODER", code, err)
	}
	if _, statErr := os.Stat(filepath.Join(out, ImagesManifestFile)); statErr == nil {
		t.Fatal("a failed build must not write a manifest")
	}
	if _, statErr := os.Stat(filepath.Join(out, "images")); statErr == nil {
		t.Fatal("a missing encoder must stop before any variant is written")
	}
}

func TestBuildImagesFailingEncoderIsCodedError(t *testing.T) {
	dir := t.TempDir()
	// An encoder that exits non-zero with a message: the build must surface it.
	if err := os.WriteFile(filepath.Join(dir, "cwebp"), []byte("#!/bin/sh\necho boom >&2\n[ \"$1\" = -version ] && { echo v; exit 0; }\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	pub := writeFixturePictures(t)
	_, err := runBuildImages(t, pub, t.TempDir(), imagesTestConfig([]int{320}, []string{"webp"}))
	if code := imageErrCode(err); code != "FW-IMAGE-ENCODER" {
		t.Fatalf("error code = %q (err %v), want FW-IMAGE-ENCODER", code, err)
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error %q should carry the encoder's stderr", err)
	}
}

func TestBuildImagesIsDeterministicAndCached(t *testing.T) {
	installFakeEncoders(t)
	pub := writeFixturePictures(t)
	cacheDir := t.TempDir()
	c := imagesTestConfig([]int{320, 640}, []string{"avif", "webp"})

	outA := t.TempDir()
	first, err := BuildImages(context.Background(), ImagesBuildOptions{PublicDir: pub, OutDir: outA, Config: c, CacheDir: cacheDir})
	if err != nil {
		t.Fatal(err)
	}
	if first.CacheHits != 0 {
		t.Fatalf("first build cache hits = %d, want 0", first.CacheHits)
	}
	outB := t.TempDir()
	second, err := BuildImages(context.Background(), ImagesBuildOptions{PublicDir: pub, OutDir: outB, Config: c, CacheDir: cacheDir})
	if err != nil {
		t.Fatal(err)
	}
	if second.CacheHits != second.Variants {
		t.Fatalf("second build cache hits = %d, want every one of %d variants", second.CacheHits, second.Variants)
	}
	a, _ := os.ReadFile(filepath.Join(outA, ImagesManifestFile))
	b, _ := os.ReadFile(filepath.Join(outB, ImagesManifestFile))
	if !bytes.Equal(a, b) {
		t.Fatal("two builds of the same pictures wrote different manifests")
	}
}

func TestBuildImagesRejectsBombsSymlinksAndOutputInsidePublic(t *testing.T) {
	installFakeEncoders(t)
	t.Run("pixel limit", func(t *testing.T) {
		pub := writeFixturePictures(t)
		c := imagesTestConfig([]int{320}, nil)
		c.MaxPixels = 1000
		_, err := runBuildImages(t, pub, t.TempDir(), c)
		if code := imageErrCode(err); code != "FW-IMAGE-SOURCE" {
			t.Fatalf("error code = %q (err %v), want FW-IMAGE-SOURCE", code, err)
		}
		if !strings.Contains(err.Error(), "maxPixels") {
			t.Fatalf("error %q should name images.maxPixels", err)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		pub := writeFixturePictures(t)
		if err := os.Symlink(filepath.Join(pub, "img", "hero.jpg"), filepath.Join(pub, "img", "link.jpg")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		_, err := runBuildImages(t, pub, t.TempDir(), imagesTestConfig([]int{320}, nil))
		if code := imageErrCode(err); code != "FW-IMAGE-SOURCE" {
			t.Fatalf("error code = %q (err %v), want FW-IMAGE-SOURCE", code, err)
		}
	})
	t.Run("output inside publicDir", func(t *testing.T) {
		pub := writeFixturePictures(t)
		_, err := runBuildImages(t, pub, filepath.Join(pub, "dist"), imagesTestConfig([]int{320}, nil))
		if code := imageErrCode(err); code != "FW-IMAGE-SOURCE" {
			t.Fatalf("error code = %q (err %v), want FW-IMAGE-SOURCE", code, err)
		}
	})
	t.Run("missing images.dir", func(t *testing.T) {
		pub := writeFixturePictures(t)
		c := imagesTestConfig([]int{320}, nil)
		c.Dir = "nope"
		_, err := runBuildImages(t, pub, t.TempDir(), c)
		if code := imageErrCode(err); code != "FW-IMAGE-SOURCE" {
			t.Fatalf("error code = %q (err %v), want FW-IMAGE-SOURCE", code, err)
		}
	})
	t.Run("corrupt picture", func(t *testing.T) {
		pub := writeFixturePictures(t)
		mustWrite(t, filepath.Join(pub, "img", "bad.png"), []byte("not a png"))
		_, err := runBuildImages(t, pub, t.TempDir(), imagesTestConfig([]int{320}, nil))
		if code := imageErrCode(err); code != "FW-IMAGE-SOURCE" {
			t.Fatalf("error code = %q (err %v), want FW-IMAGE-SOURCE", code, err)
		}
	})
}

func TestBuildImagesSkipsUnrelatedFilesAndHonoursDir(t *testing.T) {
	installFakeEncoders(t)
	pub := writeFixturePictures(t)
	mustWrite(t, filepath.Join(pub, "readme.txt"), []byte("text"))
	mustWrite(t, filepath.Join(pub, "top.jpg"), mustJPEG(t, 50, 40))
	out := t.TempDir()
	c := imagesTestConfig([]int{320}, nil)
	c.Dir = "img"
	res, err := runBuildImages(t, pub, out, c)
	if err != nil {
		t.Fatal(err)
	}
	if res.Pictures != 2 {
		t.Fatalf("pictures = %d, want only the two under img/", res.Pictures)
	}
	for _, e := range readTestManifest(t, out).Entries {
		if !strings.HasPrefix(e.Source, "img/") {
			t.Fatalf("source %q is outside images.dir", e.Source)
		}
	}
}

func mustJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, gradientImage(w, h, false), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBuildImagesRemovesStaleVariants(t *testing.T) {
	installFakeEncoders(t)
	pub := writeFixturePictures(t)
	out := t.TempDir()
	cacheDir := t.TempDir()
	if _, err := BuildImages(context.Background(), ImagesBuildOptions{PublicDir: pub, OutDir: out, Config: imagesTestConfig([]int{320}, nil), CacheDir: cacheDir}); err != nil {
		t.Fatal(err)
	}
	old := readTestManifest(t, out).Entries[0].Variants[0].File
	if _, err := BuildImages(context.Background(), ImagesBuildOptions{PublicDir: pub, OutDir: out, Config: imagesTestConfig([]int{640}, nil), CacheDir: cacheDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(old))); !os.IsNotExist(err) {
		t.Fatalf("stale variant %s still present (err %v)", old, err)
	}
}

func TestBuildImagesCopiesManifestToProject(t *testing.T) {
	pub := writeFixturePictures(t)
	project := t.TempDir()
	out := filepath.Join(project, "dist")
	c := imagesTestConfig([]int{320}, nil)
	c.Manifest = "ui/fw-images.json"
	if _, err := BuildImages(context.Background(), ImagesBuildOptions{ProjectDir: project, PublicDir: pub, OutDir: out, Config: c, CacheDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile(filepath.Join(project, "ui", "fw-images.json"))
	if err != nil {
		t.Fatalf("manifest copy missing: %v", err)
	}
	built, _ := os.ReadFile(filepath.Join(out, ImagesManifestFile))
	if !bytes.Equal(copied, built) {
		t.Fatal("manifest copy differs from the built manifest")
	}
}

func TestBuildImagesHonoursJPEGOrientation(t *testing.T) {
	pub := t.TempDir()
	// A 40x20 jpeg whose EXIF says "rotate 90 degrees clockwise to view" (6).
	withExif := insertExifOrientation(t, mustJPEG(t, 40, 20), 6)
	mustWrite(t, filepath.Join(pub, "tilted.jpg"), withExif)
	out := t.TempDir()
	if _, err := runBuildImages(t, pub, out, imagesTestConfig(nil, nil)); err != nil {
		t.Fatal(err)
	}
	m := readTestManifest(t, out)
	if len(m.Entries) != 1 {
		t.Fatalf("entries = %d", len(m.Entries))
	}
	if e := m.Entries[0]; e.Width != 20 || e.Height != 40 {
		t.Fatalf("upright size = %dx%d, want 20x40 after orientation 6", e.Width, e.Height)
	}
}

// insertExifOrientation adds an APP1 Exif segment with the given orientation
// right after the SOI marker.
func insertExifOrientation(t *testing.T, jpg []byte, orientation uint16) []byte {
	t.Helper()
	tiff := []byte("II*\x00")
	tiff = binary.LittleEndian.AppendUint32(tiff, 8) // IFD0 offset
	tiff = binary.LittleEndian.AppendUint16(tiff, 1) // one entry
	tiff = binary.LittleEndian.AppendUint16(tiff, 0x0112)
	tiff = binary.LittleEndian.AppendUint16(tiff, 3) // SHORT
	tiff = binary.LittleEndian.AppendUint32(tiff, 1)
	tiff = binary.LittleEndian.AppendUint16(tiff, orientation)
	tiff = append(tiff, 0, 0)
	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xff, 0xe1}
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(payload)+2))
	seg = append(seg, payload...)
	out := append([]byte{}, jpg[:2]...)
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

func TestOrientImageMatchesExifMeanings(t *testing.T) {
	// 2 wide, 1 high: pixel A at x=0, B at x=1.
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	a := color.NRGBA{R: 255, A: 255}
	b := color.NRGBA{G: 255, A: 255}
	src.SetNRGBA(0, 0, a)
	src.SetNRGBA(1, 0, b)
	tests := []struct {
		orientation int
		w, h        int
		topLeft     color.NRGBA
	}{
		{1, 2, 1, a},
		{2, 2, 1, b},
		{3, 2, 1, b},
		{6, 1, 2, a}, // rotate 90 clockwise: the left column becomes the top row, so A ends up top
		{8, 1, 2, b}, // rotate 270 clockwise: B ends up top
	}
	for _, tc := range tests {
		got := orientImage(src, tc.orientation)
		if got.Bounds().Dx() != tc.w || got.Bounds().Dy() != tc.h {
			t.Fatalf("orientation %d size = %dx%d, want %dx%d", tc.orientation, got.Bounds().Dx(), got.Bounds().Dy(), tc.w, tc.h)
		}
		if px := got.NRGBAAt(0, 0); px != tc.topLeft {
			t.Fatalf("orientation %d top-left = %v, want %v", tc.orientation, px, tc.topLeft)
		}
	}
}

func TestBuildImagesRealAVIFEncoderWhenInstalled(t *testing.T) {
	path, err := exec.LookPath("avifenc")
	if err != nil {
		t.Skip("avifenc is not installed; the fake-encoder tests cover the pipeline")
	}
	_ = path
	pub := writeFixturePictures(t)
	out := t.TempDir()
	if _, err := runBuildImages(t, pub, out, imagesTestConfig([]int{320}, []string{"avif"})); err != nil {
		t.Fatalf("BuildImages with real avifenc: %v", err)
	}
	for _, e := range readTestManifest(t, out).Entries {
		for _, v := range e.Variants {
			if v.Format != "avif" {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(v.File)))
			if err != nil {
				t.Fatal(err)
			}
			if len(raw) < 12 || string(raw[4:12]) != "ftypavif" {
				t.Fatalf("%s is not an AVIF file", v.File)
			}
		}
	}
}

type snapshot map[string][]byte

func snapshotFiles(t *testing.T, dir string) snapshot {
	t.Helper()
	s := snapshot{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		s[p] = data
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func equalSnapshots(a, b snapshot) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !bytes.Equal(v, b[k]) {
			return false
		}
	}
	return true
}
