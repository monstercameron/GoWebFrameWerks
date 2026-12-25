package rpc

import (
	"context"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	maxUploadFilenameBytes = 255
	defaultUploadFilename  = "upload"
)

// UploadedFile represents a single uploaded file and accompanying form fields
// received by a typed upload procedure registered on *Registry.
//
// Filename is automatically sanitized with SanitizeFilename on the server
// (stripping directory traversal paths, control characters, NUL bytes, and
// unsafe characters, and capping length to 255 bytes) before the handler runs.
type UploadedFile struct {
	Field       string
	Filename    string
	ContentType string
	Size        int64
	Fields      map[string]string
	Body        io.ReadCloser
}

// SanitizeFilename normalizes an untrusted client-supplied upload filename by
// stripping directory path components (both '/' and '\'), removing NUL bytes
// and control characters, replacing filesystem-unsafe characters, rejecting
// empty or "."/".." names, and capping the result to 255 UTF-8 bytes.
func SanitizeFilename(name string) string {
	if idx := strings.LastIndexAny(name, `/\`); idx >= 0 {
		name = name[idx+1:]
	}

	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		// Strip C0/C1 control characters, DEL, and Unicode line/paragraph
		// separators (U+2028, U+2029) to prevent log/header line-splitting
		// and ensure single-pass idempotent trimming.
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == '\u2028' || r == '\u2029' {
			continue
		}
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}

	// Trim dots and all Unicode whitespace together in one pass so leading or
	// trailing dots wrapping Unicode spaces cannot break idempotency.
	cleaned := strings.TrimFunc(b.String(), isFilenameTrimRune)
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return defaultUploadFilename
	}

	if len(cleaned) > maxUploadFilenameBytes {
		cleaned = truncateFilenameUTF8(cleaned, maxUploadFilenameBytes)
		cleaned = strings.TrimFunc(cleaned, isFilenameTrimRune)
		if cleaned == "" || cleaned == "." || cleaned == ".." {
			return defaultUploadFilename
		}
	}
	return cleaned
}

func isFilenameTrimRune(r rune) bool {
	return r == '.' || unicode.IsSpace(r)
}

func truncateFilenameUTF8(name string, maxBytes int) string {
	if len(name) <= maxBytes {
		return name
	}
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		ext := name[dot:]
		if len(ext) > 1 && len(ext) <= 32 && len(ext) < maxBytes {
			stem := strings.TrimRightFunc(truncateUTF8Bytes(name[:dot], maxBytes-len(ext)), isFilenameTrimRune)
			if stem != "" {
				return stem + ext
			}
		}
	}
	return truncateUTF8Bytes(name, maxBytes)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for i, r := range s {
		end := i + utf8.RuneLen(r)
		if end > maxBytes {
			break
		}
		n = end
	}
	return s[:n]
}

// UploadOption configures a typed UploadDef procedure.
type UploadOption interface {
	uploadOption(*procConfig)
}

type uploadOptFn func(*procConfig)

func (f uploadOptFn) uploadOption(c *procConfig) { f(c) }

// WithMaxUploadBytes overrides the default 10 MiB multipart request body limit
// for an UploadDef procedure.
func WithMaxUploadBytes(n int64) UploadOption {
	return uploadOptFn(func(c *procConfig) {
		if n > 0 {
			c.maxBodyBytes = n
		}
	})
}

// WithMaxUploadMemory sets the memory threshold passed to Request.ParseMultipartForm
// before uploaded parts spill to temporary files.
func WithMaxUploadMemory(n int64) UploadOption {
	return uploadOptFn(func(c *procConfig) {
		if n > 0 {
			c.maxUploadMemory = n
		}
	})
}

// WithUploadField requires the uploaded file to arrive under the specified
// multipart form field name (and uses it as the default client field name).
func WithUploadField(field string) UploadOption {
	return uploadOptFn(func(c *procConfig) {
		c.uploadField = strings.TrimSpace(field)
	})
}

// WithAllowedContentTypes restricts accepted file MIME types for an UploadDef
// procedure. Entries may be exact media types (e.g. "image/png") or type
// wildcards (e.g. "image/*").
func WithAllowedContentTypes(types ...string) UploadOption {
	return uploadOptFn(func(c *procConfig) {
		for _, ct := range types {
			if s := strings.ToLower(strings.TrimSpace(ct)); s != "" {
				c.allowedContentTypes = append(c.allowedContentTypes, s)
			}
		}
	})
}

// UploadDef is a typed multipart file upload RPC procedure contract registered
// on a *Registry.
type UploadDef[Out any] struct {
	m *procMeta
}

// Name returns the registered upload procedure name.
func (u *UploadDef[Out]) Name() string    { return u.m.name }
func (u *UploadDef[Out]) meta() *procMeta { return u.m }

// UploadProc declares a typed UploadDef contract on reg without attaching a
// server handler (for shared client/server packages). Attach the server handler
// with HandleUpload on !wasm builds.
func UploadProc[Out any](reg *Registry, name string, opts ...UploadOption) *UploadDef[Out] {
	var cfg procConfig
	for _, opt := range opts {
		if opt != nil {
			opt.uploadOption(&cfg)
		}
	}
	m := reg.register(name, KindUpload, cfg)
	return &UploadDef[Out]{m: m}
}

// RegisterUpload declares a typed upload procedure on reg, attaches its server
// handler (on native builds), and returns a typed *UploadDef[Out] client handle.
// Registered upload procedures are served at POST /_fw/rpc/<name> (or the
// prefix configured via WithPathPrefix / WithEndpoint) and inherit registry
// CSRF protection, middleware, logging, tracing, metrics, and client
// interceptors.
func RegisterUpload[Out any](
	reg *Registry,
	name string,
	handler func(ctx context.Context, file UploadedFile) (Out, error),
	opts ...UploadOption,
) *UploadDef[Out] {
	def := UploadProc[Out](reg, name, opts...)
	attachUploadHandler(def.m, handler)
	return def
}

// Call uploads file (plus optional form fields and progress callback) to this
// registered upload procedure and decodes the typed response Out.
func (u *UploadDef[Out]) Call(
	ctx context.Context,
	file MultipartFile,
	fields map[string]string,
	onProgress func(sent, total int64),
) (Out, error) {
	var zero Out
	if u == nil || u.m == nil {
		return zero, errcode.New(errcode.RPCUnregistered, "upload procedure is nil", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if IsSSR(ctx) {
		return zero, errcode.New(errcode.RPCActionInSSR, "rpc.Upload called during SSR GET: "+u.m.name, nil)
	}

	if file.Field == "" {
		if u.m.uploadField != "" {
			file.Field = u.m.uploadField
		} else {
			file.Field = "file"
		}
	}

	if fn, ok := transportFromContext(ctx); ok {
		var startMs float64
		if devhook.Enabled {
			startMs = devhook.NowMs()
		}
		var out Out
		err := fn(ctx, u.m.name, KindUpload, u.m.codec, file, &out)
		if devhook.Enabled {
			devhook.TraceSpan("RPC", "rpc."+u.m.name, "secondary-light", startMs, "POST")
		}
		if err != nil {
			return zero, err
		}
		return out, nil
	}

	var out Out
	if err := uploadTransport(ctx, u.m.name, resolvePathPrefix(ctx)+u.m.name, fields, []MultipartFile{file}, onProgress, &out); err != nil {
		return zero, err
	}
	return out, nil
}

// Send is a convenience wrapper around Call for single-file uploads without
// extra form fields or a progress callback.
func (u *UploadDef[Out]) Send(ctx context.Context, file MultipartFile) (Out, error) {
	return u.Call(ctx, file, nil, nil)
}
