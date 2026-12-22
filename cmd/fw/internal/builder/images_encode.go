package builder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// imagesCacheVersion is mixed into every cache key. Bump it when the pipeline
// changes what bytes a given input produces.
const imagesCacheVersion = "fw-images/1"

// externalEncoder describes the command that encodes avif or webp. The Go
// standard library has no encoder for either format, so fw build runs the
// reference tool named here. It is looked up on PATH and run without a shell.
type externalEncoder struct {
	tool      string
	versionFl string
	args      func(quality int, in, out string) []string
}

var externalEncoders = map[string]externalEncoder{
	"avif": {
		tool:      "avifenc",
		versionFl: "--version",
		args: func(q int, in, out string) []string {
			return []string{"--jobs", "1", "--speed", "6", "--qcolor", strconv.Itoa(q), in, out}
		},
	},
	"webp": {
		tool:      "cwebp",
		versionFl: "-version",
		args: func(q int, in, out string) []string {
			return []string{"-quiet", "-q", strconv.Itoa(q), in, "-o", out}
		},
	},
}

// imageEncoderSet holds the resolved encoders for one build: their absolute
// paths and a version string that feeds the cache key.
type imageEncoderSet struct {
	paths    map[string]string
	versions map[string]string
}

// resolveEncoders finds every external encoder the formats need. A missing
// tool is an error before any picture is touched, so a build never produces a
// partial set of variants.
func resolveEncoders(ctx context.Context, formats []string) (imageEncoderSet, error) {
	set := imageEncoderSet{paths: map[string]string{}, versions: map[string]string{}}
	for _, f := range formats {
		enc, ok := externalEncoders[f]
		if !ok {
			continue
		}
		path, err := exec.LookPath(enc.tool)
		if err != nil {
			return set, &ImageBuildError{Code: "FW-IMAGE-ENCODER", Message: fmt.Sprintf("images.formats asks for %s, but %s is not on PATH", f, enc.tool), Hint: fmt.Sprintf("Install %s and put it on PATH, or remove %q from images.formats in fw.json.", enc.tool, f)}
		}
		out, err := exec.CommandContext(ctx, path, enc.versionFl).CombinedOutput()
		if err != nil {
			return set, &ImageBuildError{Code: "FW-IMAGE-ENCODER", Message: fmt.Sprintf("%s %s failed: %v", enc.tool, enc.versionFl, err), Hint: "Reinstall the encoder, or remove the format from images.formats."}
		}
		first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		set.paths[f] = path
		set.versions[f] = first
	}
	return set, nil
}

// encodeExternal writes img as PNG into a private temp directory, runs the
// encoder on it and returns the encoded bytes. The temp directory is removed
// before it returns.
func encodeExternal(ctx context.Context, format string, set imageEncoderSet, quality int, img image.Image) ([]byte, error) {
	enc := externalEncoders[format]
	dir, err := os.MkdirTemp("", "fw-images-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	in := filepath.Join(dir, "in.png")
	out := filepath.Join(dir, "out."+format)
	pngBytes, err := encodePNG(img)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(in, pngBytes, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, set.paths[format], enc.args(quality, in, out)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, &ImageBuildError{Code: "FW-IMAGE-ENCODER", Message: fmt.Sprintf("%s failed: %v: %s", enc.tool, err, strings.TrimSpace(stderr.String())), Hint: "Check the encoder's message, or change images.quality or images.formats in fw.json."}
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return nil, &ImageBuildError{Code: "FW-IMAGE-ENCODER", Message: fmt.Sprintf("%s wrote no %s file", enc.tool, format), Hint: "Check the encoder's version and output options."}
	}
	if len(data) == 0 {
		return nil, &ImageBuildError{Code: "FW-IMAGE-ENCODER", Message: enc.tool + " wrote an empty file", Hint: "Check the encoder's version and output options."}
	}
	return data, nil
}

// imageCache stores encoded variants by a key over every input that changes
// the output bytes. A nil *imageCache, or one with an empty dir, is disabled.
type imageCache struct {
	dir string
}

func cacheKey(parts ...string) string {
	h := sha256.New()
	h.Write([]byte(imagesCacheVersion))
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (c *imageCache) get(key string) ([]byte, bool) {
	if c == nil || c.dir == "" {
		return nil, false
	}
	data, err := os.ReadFile(filepath.Join(c.dir, key))
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

func (c *imageCache) put(key string, data []byte) {
	if c == nil || c.dir == "" {
		return
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return
	}
	// A cache write failure only costs a re-encode next time, so it is not fatal.
	_ = writeFileAtomicBytes(filepath.Join(c.dir, key), data)
}
