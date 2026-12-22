package builder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// ImagesManifestFile is the name of the variant manifest written to outDir.
const ImagesManifestFile = "fw-images.json"

// ImagesBuildOptions configures BuildImages.
type ImagesBuildOptions struct {
	// ProjectDir anchors a relative images.manifest path. It may be empty when
	// no manifest copy is requested.
	ProjectDir string
	// PublicDir is app.publicDir, resolved to a directory on disk.
	PublicDir string
	// OutDir is the build output directory. Variants go under OutDir/images.
	OutDir string
	// Config is the images section of fw.json.
	Config config.ImagesConfig
	// CacheDir holds encoded variants keyed by their inputs. Empty disables
	// the cache.
	CacheDir string
}

// ImagesBuildResult summarises one BuildImages run.
type ImagesBuildResult struct {
	// ManifestFile is the manifest path relative to OutDir.
	ManifestFile string
	Pictures     int
	Variants     int
	CacheHits    int
	Warnings     []string
}

// ImageBuildError is a picture build failure that carries a FW-IMAGE-* code.
// BuildWasm turns it into a diagnostic.
type ImageBuildError struct {
	Code    string
	File    string
	Message string
	Hint    string
}

func (e *ImageBuildError) Error() string {
	if e.File != "" {
		return fmt.Sprintf("%s: %s: %s", e.Code, e.File, e.Message)
	}
	return e.Code + ": " + e.Message
}

// imagesSettings is the fw.json images section with defaults applied.
type imagesSettings struct {
	dir       string
	widths    []int
	formats   []string
	quality   map[string]int
	maxPixels int64
	manifest  string
}

var defaultImageQuality = map[string]int{"jpeg": 82, "webp": 80, "avif": 50}

func normalizeImagesSettings(c config.ImagesConfig) imagesSettings {
	s := imagesSettings{
		dir:       c.Dir,
		quality:   map[string]int{},
		maxPixels: c.MaxPixels,
		manifest:  c.Manifest,
	}
	if s.dir == "" {
		s.dir = "."
	}
	seen := map[int]bool{}
	for _, w := range c.Widths {
		if w > 0 && !seen[w] {
			seen[w] = true
			s.widths = append(s.widths, w)
		}
	}
	if len(s.widths) == 0 {
		s.widths = []int{640, 1280}
	}
	sort.Ints(s.widths)
	s.formats = append(s.formats, c.Formats...)
	sort.SliceStable(s.formats, func(i, j int) bool { return formatRank(s.formats[i]) < formatRank(s.formats[j]) })
	for k, v := range defaultImageQuality {
		s.quality[k] = v
	}
	for k, v := range c.Quality {
		s.quality[k] = v
	}
	if s.maxPixels <= 0 {
		s.maxPixels = imagesDefaultPixel
	}
	return s
}

// formatRank fixes the order of variants in the manifest: avif, then webp.
func formatRank(f string) int {
	switch f {
	case "avif":
		return 0
	case "webp":
		return 1
	}
	return 2
}

var imageFileExt = map[string]string{"avif": ".avif", "webp": ".webp", "jpeg": ".jpg", "png": ".png"}

// pictureVariant and pictureEntry mirror the fw-images.json schema that the
// h package reads.
type pictureVariant struct {
	Format string `json:"format"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	File   string `json:"file"`
	Bytes  int64  `json:"bytes"`
}

type pictureEntry struct {
	Source   string           `json:"source"`
	Width    int              `json:"width"`
	Height   int              `json:"height"`
	Alpha    bool             `json:"alpha"`
	Variants []pictureVariant `json:"variants"`
}

type picturesManifest struct {
	SchemaVersion int            `json:"schemaVersion"`
	Entries       []pictureEntry `json:"entries"`
}

// BuildImages converts the pictures under PublicDir/images.dir into the formats
// and widths in the config. It writes the variants under OutDir/images, writes
// OutDir/fw-images.json, and copies the manifest to images.manifest when that is
// set. Source pictures are only read. Outputs are named by the hash of their
// bytes, so a changed picture gets new names and the old variants are removed
// once the new manifest is written.
func BuildImages(ctx context.Context, opts ImagesBuildOptions) (ImagesBuildResult, error) {
	var res ImagesBuildResult
	s := normalizeImagesSettings(opts.Config)

	publicAbs, err := filepath.Abs(opts.PublicDir)
	if err != nil {
		return res, err
	}
	outAbs, err := filepath.Abs(opts.OutDir)
	if err != nil {
		return res, err
	}
	if within(outAbs, publicAbs) {
		return res, &ImageBuildError{Code: "FW-IMAGE-SOURCE", Message: "the build output directory is inside app.publicDir; pictures could be overwritten", Hint: "Set app.outDir outside app.publicDir."}
	}
	scanAbs := filepath.Join(publicAbs, filepath.FromSlash(s.dir))
	if info, err := os.Stat(scanAbs); err != nil || !info.IsDir() {
		return res, &ImageBuildError{Code: "FW-IMAGE-SOURCE", File: s.dir, Message: "images.dir does not exist under app.publicDir", Hint: "Create the directory, or fix images.dir in fw.json."}
	}

	encoders, err := resolveEncoders(ctx, s.formats)
	if err != nil {
		return res, err
	}
	cache := &imageCache{dir: opts.CacheDir}

	root, err := os.OpenRoot(scanAbs)
	if err != nil {
		return res, err
	}
	defer func() { _ = root.Close() }()

	var entries []pictureEntry
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return &ImageBuildError{Code: "FW-IMAGE-SOURCE", File: pathJoinSlash(s.dir, p), Message: "symbolic link in images.dir; fw build does not follow links", Hint: "Replace the link with a copy of the picture."}
		}
		if d.IsDir() {
			return nil
		}
		switch strings.ToLower(path.Ext(p)) {
		case ".jpg", ".jpeg", ".png":
		case ".webp":
			// The standard library has no WebP decoder, so such a source gets no
			// variants. Say so rather than skip it silently.
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: WebP sources are not converted; export it as PNG or JPEG to get variants", pathJoinSlash(s.dir, p)))
			return nil
		default:
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := fs.ReadFile(root.FS(), p)
		if err != nil {
			return &ImageBuildError{Code: "FW-IMAGE-SOURCE", File: pathJoinSlash(s.dir, p), Message: "cannot read picture: " + err.Error(), Hint: "Check the file's permissions."}
		}
		entry, hits, warns, err := buildPicture(ctx, buildPictureArgs{
			s:         s,
			encoders:  encoders,
			cache:     cache,
			outAbs:    outAbs,
			scanAbs:   scanAbs,
			sourceRel: pathJoinSlash(s.dir, p),
			data:      data,
		})
		if err != nil {
			return err
		}
		res.CacheHits += hits
		res.Warnings = append(res.Warnings, warns...)
		entries = append(entries, entry)
		return nil
	})
	if err != nil {
		return res, err
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Source < entries[j].Source })
	for _, e := range entries {
		res.Variants += len(e.Variants)
	}
	res.Pictures = len(entries)

	manifest := picturesManifest{SchemaVersion: 1, Entries: entries}
	if manifest.Entries == nil {
		manifest.Entries = []pictureEntry{}
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return res, err
	}
	encoded = append(encoded, '\n')

	previous := readPictureManifest(outAbs)
	if err := removeStaleVariants(outAbs, previous, entries); err != nil {
		return res, err
	}
	if err := verifyVariants(outAbs, entries); err != nil {
		return res, err
	}
	manifestPath := filepath.Join(outAbs, ImagesManifestFile)
	if err := writeFileAtomicBytes(manifestPath, encoded); err != nil {
		return res, fmt.Errorf("write %s: %w", ImagesManifestFile, err)
	}
	res.ManifestFile = ImagesManifestFile

	if s.manifest != "" {
		dst := filepath.Join(opts.ProjectDir, filepath.FromSlash(s.manifest))
		if err := writeIfChanged(dst, encoded); err != nil {
			return res, fmt.Errorf("copy image manifest to %s: %w", s.manifest, err)
		}
	}
	return res, nil
}

type buildPictureArgs struct {
	s         imagesSettings
	encoders  imageEncoderSet
	cache     *imageCache
	outAbs    string
	scanAbs   string
	sourceRel string
	data      []byte
}

// buildPicture writes every variant of one picture and returns its manifest
// entry, the number of cache hits and any warnings.
func buildPicture(ctx context.Context, a buildPictureArgs) (pictureEntry, int, []string, error) {
	fail := func(msg, hint string) error {
		return &ImageBuildError{Code: "FW-IMAGE-SOURCE", File: a.sourceRel, Message: msg, Hint: hint}
	}
	_, format, err := checkImageHeader(a.data, a.s.maxPixels)
	if err != nil {
		return pictureEntry{}, 0, nil, fail(err.Error(), "Use a JPEG or PNG picture of a sane size, or raise images.maxPixels in fw.json.")
	}
	img, _, err := image.Decode(bytes.NewReader(a.data))
	if err != nil {
		return pictureEntry{}, 0, nil, fail("cannot decode picture: "+err.Error(), "Re-export the picture as a plain JPEG or PNG.")
	}
	var warns []string
	var full image.Image = img
	if format == "jpeg" {
		if o := jpegExifOrientation(a.data); o != 1 {
			full = orientImage(img, o)
		}
	}
	ow, oh := full.Bounds().Dx(), full.Bounds().Dy()
	alpha := hasAlpha(full)
	universal := "jpeg"
	if alpha {
		universal = "png"
	}
	formats := append(append([]string{}, a.s.formats...), universal)

	srcSum := sha256.Sum256(a.data)
	srcHex := hex.EncodeToString(srcSum[:])
	relDir := path.Dir(a.sourceRel)
	stem := strings.TrimSuffix(path.Base(a.sourceRel), path.Ext(a.sourceRel))

	widths := make([]int, 0, len(a.s.widths)+1)
	for _, w := range a.s.widths {
		if w < ow {
			widths = append(widths, w)
		}
	}
	widths = append(widths, ow)

	entry := pictureEntry{Source: a.sourceRel, Width: ow, Height: oh, Alpha: alpha, Variants: []pictureVariant{}}
	hits := 0
	for _, w := range widths {
		pix := full
		h := oh
		if w != ow {
			h = scaleHeight(ow, oh, w)
			pix = resizeBilinear(full, w, h)
		}
		for _, f := range formats {
			quality := a.s.quality[f]
			keyParts := []string{srcHex, f, fmt.Sprint(w), fmt.Sprint(quality)}
			if _, external := a.encoders.paths[f]; external {
				keyParts = append(keyParts, a.encoders.versions[f])
			}
			key := cacheKey(keyParts...)
			encoded, hit := a.cache.get(key)
			if hit {
				hits++
			} else {
				encoded, err = encodeVariant(ctx, f, a.encoders, quality, pix)
				if err != nil {
					return pictureEntry{}, hits, warns, err
				}
				a.cache.put(key, encoded)
			}
			sum := sha256.Sum256(encoded)
			name := fmt.Sprintf("%s-%dw.%s%s", stem, w, hex.EncodeToString(sum[:])[:12], imageFileExt[f])
			rel := path.Join("images", relDir, name)
			if relDir == "." {
				rel = path.Join("images", name)
			}
			dst := filepath.Join(a.outAbs, filepath.FromSlash(rel))
			if within(dst, a.scanAbs) {
				return pictureEntry{}, hits, warns, fail("output would land in images.dir and could overwrite a source picture", "Set app.outDir outside app.publicDir.")
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return pictureEntry{}, hits, warns, err
			}
			if err := writeFileAtomicBytes(dst, encoded); err != nil {
				return pictureEntry{}, hits, warns, err
			}
			entry.Variants = append(entry.Variants, pictureVariant{
				Format: f, Width: w, Height: h, File: rel, Bytes: int64(len(encoded)),
			})
		}
	}
	sort.SliceStable(entry.Variants, func(i, j int) bool {
		vi, vj := entry.Variants[i], entry.Variants[j]
		if formatRank(vi.Format) != formatRank(vj.Format) {
			return formatRank(vi.Format) < formatRank(vj.Format)
		}
		return vi.Width < vj.Width
	})
	return entry, hits, warns, nil
}

// encodeVariant encodes one variant with the stdlib (jpeg, png) or an external
// encoder (avif, webp).
func encodeVariant(ctx context.Context, format string, enc imageEncoderSet, quality int, img image.Image) ([]byte, error) {
	switch format {
	case "jpeg":
		return encodeJPEG(img, quality)
	case "png":
		return encodePNG(img)
	}
	return encodeExternal(ctx, format, enc, quality, img)
}

func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func pathJoinSlash(dir, p string) string {
	if dir == "." || dir == "" {
		return p
	}
	return path.Join(dir, p)
}

// readPictureManifest returns the manifest from the previous build, or nil.
func readPictureManifest(outAbs string) *picturesManifest {
	raw, err := os.ReadFile(filepath.Join(outAbs, ImagesManifestFile))
	if err != nil {
		return nil
	}
	var m picturesManifest
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return &m
}

// removeStaleVariants deletes variants the previous manifest listed that the
// new one does not. Only paths under images/ are touched.
func removeStaleVariants(outAbs string, previous *picturesManifest, current []pictureEntry) error {
	if previous == nil {
		return nil
	}
	keep := map[string]bool{}
	for _, e := range current {
		for _, v := range e.Variants {
			keep[v.File] = true
		}
	}
	for _, e := range previous.Entries {
		for _, v := range e.Variants {
			if keep[v.File] || !strings.HasPrefix(v.File, "images/") || strings.Contains(v.File, "..") {
				continue
			}
			err := os.Remove(filepath.Join(outAbs, filepath.FromSlash(v.File)))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// verifyVariants checks that every variant the manifest names exists with the
// recorded size. A miss is a build error, so no <picture> can point at a 404.
func verifyVariants(outAbs string, entries []pictureEntry) error {
	for _, e := range entries {
		for _, v := range e.Variants {
			info, err := os.Stat(filepath.Join(outAbs, filepath.FromSlash(v.File)))
			if err != nil {
				return &ImageBuildError{Code: "FW-IMAGE-VARIANT", File: v.File, Message: "variant is missing after the build: " + err.Error(), Hint: "Run fw build again."}
			}
			if info.Size() != v.Bytes {
				return &ImageBuildError{Code: "FW-IMAGE-VARIANT", File: v.File, Message: fmt.Sprintf("variant is %d bytes, the manifest says %d", info.Size(), v.Bytes), Hint: "Run fw build again."}
			}
		}
	}
	return nil
}

// writeFileAtomicBytes writes data to a temp file beside p and renames it over p.
func writeFileAtomicBytes(p string, data []byte) error {
	dir := filepath.Dir(p)
	tmp, err := os.CreateTemp(dir, ".fw-img-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, p); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// writeIfChanged writes data to p unless p already holds the same bytes.
func writeIfChanged(p string, data []byte) error {
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return writeFileAtomicBytes(p, data)
}

// runImagesBuild resolves the publicDir, the output directory and the cache
// for BuildWasm, then runs BuildImages.
func runImagesBuild(ctx context.Context, opts BuildOptions) (ImagesBuildResult, error) {
	publicDir := resolvePublicDir(opts.ProjectDir, opts.Config.App.PublicDir)
	cacheDir := ""
	if opts.ProjectDir != "" {
		cacheDir = filepath.Join(opts.ProjectDir, ".fw", "images-cache")
	}
	return BuildImages(ctx, ImagesBuildOptions{
		ProjectDir: opts.ProjectDir,
		PublicDir:  publicDir,
		OutDir:     opts.OutDir,
		Config:     *opts.Config.Images,
		CacheDir:   cacheDir,
	})
}

// diagnostic converts the error for the CLI's diagnostics list. The docs link
// follows the error-codes anchor scheme.
func (e *ImageBuildError) diagnostic() diag.Diagnostic {
	return diag.Diagnostic{
		Code:     e.Code,
		Severity: "error",
		File:     e.File,
		Message:  e.Message,
		Hint:     e.Hint,
		Docs:     "docs/error-codes.md#" + strings.ToLower(e.Code),
	}
}
