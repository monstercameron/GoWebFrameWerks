//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/hex"
	"hash/fnv"
	"io/fs"
	"net/http"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

// serveExternalCSS answers /_fw/assets/<name> for the external sheet. It reuses
// the asset path, so the sheet gets the same ETag, immutable Cache-Control,
// Vary and gzip negotiation as the build's own files. It reports false when rel
// is not the sheet's name, so other asset requests fall through unchanged.
func (a *App) serveExternalCSS(w http.ResponseWriter, r *http.Request, rel string) bool {
	sh := a.externalCSS()
	if sh == nil || rel != sh.name {
		return false
	}
	serveAssetFromFS(w, r, sh.assets(), sh.name)
	return true
}

// assets returns the sheet as a read-only file system holding the plain file
// and its gzip variant. The gzip bytes are built once, on the first request.
func (sh *externalSheet) assets() fs.FS {
	sh.gzOnce.Do(func() {
		var buf bytes.Buffer
		zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if err != nil {
			return
		}
		if _, err := zw.Write([]byte(sh.body)); err != nil {
			return
		}
		if err := zw.Close(); err != nil {
			return
		}
		sh.gz = buf.Bytes()
	})
	return memAssetFS{
		sh.name:         memAssetFile{data: []byte(sh.body)},
		sh.name + ".gz": memAssetFile{data: sh.gz},
	}
}

// memAssetFS is a fixed set of in-memory files. It implements fs.FS for the
// asset server, which only opens exact names.
type memAssetFS map[string]memAssetFile

// Open implements fs.FS.
func (m memAssetFS) Open(name string) (fs.File, error) {
	f, ok := m[name]
	if !ok || len(f.data) == 0 {
		return nil, fs.ErrNotExist
	}
	return &memAssetHandle{Reader: bytes.NewReader(f.data), name: name, size: int64(len(f.data))}, nil
}

// memAssetFile is one in-memory file.
type memAssetFile struct {
	data []byte
}

// memAssetHandle is an open memAssetFS file. It is an io.ReadSeeker, so the
// asset server serves it with http.ServeContent.
type memAssetHandle struct {
	*bytes.Reader
	name string
	size int64
}

// Stat implements fs.File.
func (f *memAssetHandle) Stat() (fs.FileInfo, error) { return memAssetInfo{f}, nil }

// Close implements fs.File.
func (f *memAssetHandle) Close() error { return nil }

// memAssetInfo describes a memAssetHandle. The modification time is zero:
// content is named by its hash, so no time is needed for revalidation.
type memAssetInfo struct {
	f *memAssetHandle
}

func (i memAssetInfo) Name() string       { return i.f.name }
func (i memAssetInfo) Size() int64        { return i.f.size }
func (i memAssetInfo) Mode() fs.FileMode  { return 0o444 }
func (i memAssetInfo) ModTime() time.Time { return time.Time{} }
func (i memAssetInfo) IsDir() bool        { return false }
func (i memAssetInfo) Sys() any           { return nil }

// externalCSS returns the external sheet, or nil when the option is off, when
// there are no global rules, or when the sheet is below the threshold. The
// rules are fixed once New returns, so the sheet is built once per App.
func (a *App) externalCSS() *externalSheet {
	if a == nil || a.cssExt == nil {
		return nil
	}
	a.cssExt.once.Do(func() {
		a.cssExt.sheet = buildExternalSheet(a.documentGlobalCSS(), a.cssExt.minBytes)
	})
	return a.cssExt.sheet
}

// buildExternalSheet renders globals into an external sheet, or returns nil when
// there is nothing to move or the sheet is smaller than minBytes.
func buildExternalSheet(globals []css.GlobalRule, minBytes int) *externalSheet {
	if len(globals) == 0 {
		return nil
	}
	// Why: the prelude declares the layer order. It must come first in the
	// external sheet, because that sheet is the first to name these layers.
	body := css.LayerPrelude + css.RenderGlobalCSS(globals)
	if minBytes > 0 && len(body) < minBytes {
		return nil
	}
	f := fnv.New64a()
	_, _ = f.Write([]byte(body)) // hash.Hash.Write never returns an error
	var sum [8]byte
	binary.BigEndian.PutUint64(sum[:], f.Sum64())
	return &externalSheet{name: "app." + hex.EncodeToString(sum[:]) + ".css", body: body}
}

// inlineGlobalCSS returns the global rules that a document must inline. With the
// external sheet on, they come from the sheet and are left out, so no rule is
// sent twice.
func (a *App) inlineGlobalCSS() []css.GlobalRule {
	if a.externalCSS() != nil {
		return nil
	}
	return a.documentGlobalCSS()
}

// externalStylesheetNode returns the render-blocking link to the external sheet,
// or nil when the sheet is off. The link precedes the inline <style> in the
// head, so the browser loads the global rules before it paints anything.
func (a *App) externalStylesheetNode() h.Node {
	sh := a.externalCSS()
	if sh == nil {
		return nil
	}
	return h.Elem("link",
		h.Rel("stylesheet"),
		h.Href(externalCSSPrefix+sh.name),
		h.Data("fw-css-ext", ""),
	)
}
