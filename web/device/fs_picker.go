package device

import (
	"context"
	"errors"
	"strings"
)

var (
	// ErrPickerCancelled indicates the user dismissed or cancelled a file picker dialog.
	ErrPickerCancelled = errors.New("device: file picker cancelled")
	// ErrPickerTooLarge indicates a selected file exceeds OpenFileOptions.MaxBytes.
	ErrPickerTooLarge = errors.New("device: picked file exceeds max bytes")
)

// FilePickerAccept describes an allowed file type group for OpenFile and SaveFile.
type FilePickerAccept struct {
	Description string
	MIMEType    string
	Extensions  []string
}

// OpenFileOptions configures OpenFile.
type OpenFileOptions struct {
	Multiple bool
	Accept   []FilePickerAccept
	MaxBytes int64
}

// SaveFileOptions configures SaveFile.
type SaveFileOptions struct {
	SuggestedName string
	Accept        []FilePickerAccept
	MIMEType      string
}

// PickedFile holds the metadata and contents of a file selected via OpenFile.
type PickedFile struct {
	Name string
	Type string
	Size int64
	Data []byte
}

// FilePickerProvider supplies file open and save picker implementations.
// Attach a mock implementation to a context via WithFilePickerProvider for
// deterministic headless tests.
type FilePickerProvider interface {
	OpenFile(ctx context.Context, opts OpenFileOptions) ([]PickedFile, error)
	SaveFile(ctx context.Context, data []byte, opts SaveFileOptions) error
}

type filePickerProviderCtxKey struct{}

// WithFilePickerProvider attaches p to ctx so OpenFile and SaveFile delegate
// to p. Passing a nil ctx starts from context.Background().
func WithFilePickerProvider(ctx context.Context, p FilePickerProvider) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, filePickerProviderCtxKey{}, p)
}

func filePickerProviderFromContext(ctx context.Context) FilePickerProvider {
	if ctx == nil {
		return nil
	}
	if p, ok := ctx.Value(filePickerProviderCtxKey{}).(FilePickerProvider); ok {
		return p
	}
	return nil
}

// SupportsFileSystemAccess reports whether the current browser runtime exposes
// the File System Access API (window.showOpenFilePicker and
// window.showSaveFilePicker). Always returns false on native builds.
func SupportsFileSystemAccess() bool {
	return supportsFileSystemAccessPlatform()
}

// OpenFile prompts the user to select one or more files.
//
// On js/wasm, OpenFile uses window.showOpenFilePicker when available and
// gracefully falls back to a temporary hidden <input type="file"> on browsers
// without File System Access API support (such as Firefox and Safari).
//
// On native builds, OpenFile delegates to the FilePickerProvider attached via
// WithFilePickerProvider or returns ErrUnavailable when none is set.
func OpenFile(ctx context.Context, opts OpenFileOptions) ([]PickedFile, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p := filePickerProviderFromContext(ctx); p != nil {
		files, err := p.OpenFile(ctx, opts)
		if err != nil {
			return nil, err
		}
		return validatePickedFiles(files, opts.MaxBytes)
	}
	files, err := openFilePlatform(ctx, opts)
	if err != nil {
		return nil, err
	}
	return validatePickedFiles(files, opts.MaxBytes)
}

// SaveFile prompts the user to save data to a file.
//
// On js/wasm, SaveFile uses window.showSaveFilePicker when available and
// gracefully falls back to DownloadBlob on browsers without File System Access
// API support.
//
// On native builds, SaveFile delegates to the FilePickerProvider attached via
// WithFilePickerProvider or returns ErrUnavailable when none is set.
func SaveFile(ctx context.Context, data []byte, opts SaveFileOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p := filePickerProviderFromContext(ctx); p != nil {
		var copied []byte
		if len(data) > 0 {
			copied = make([]byte, len(data))
			copy(copied, data)
		} else if data != nil {
			copied = []byte{}
		}
		return p.SaveFile(ctx, copied, opts)
	}
	return saveFilePlatform(ctx, data, opts)
}

// FormatAcceptAttribute formats accept groups into a comma-separated HTML
// <input type="file" accept="..."> attribute value, normalizing extensions
// to start with a leading dot and removing duplicate entries.
func FormatAcceptAttribute(accept []FilePickerAccept) string {
	if len(accept) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(accept)*2)
	tokens := make([]string, 0, len(accept)*2)
	add := func(tok string) {
		if tok == "" {
			return
		}
		key := strings.ToLower(tok)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		tokens = append(tokens, tok)
	}
	for _, a := range accept {
		if mime := normalizePickerMIMEType(a.MIMEType); mime != "" {
			add(mime)
		}
		for _, ext := range normalizePickerExtensions(a.Extensions) {
			add(ext)
		}
	}
	return strings.Join(tokens, ",")
}

func normalizePickerMIMEType(mime string) string {
	mime = strings.TrimSpace(mime)
	if idx := strings.IndexByte(mime, ';'); idx >= 0 {
		mime = strings.TrimSpace(mime[:idx])
	}
	return mime
}

func normalizePickerExtension(ext string) string {
	ext = strings.TrimSpace(ext)
	ext = strings.TrimPrefix(ext, "*")
	if ext == "" || ext == "." {
		return ""
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return ext
}

func normalizePickerExtensions(exts []string) []string {
	if len(exts) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(exts))
	out := make([]string, 0, len(exts))
	for _, raw := range exts {
		ext := normalizePickerExtension(raw)
		if ext == "" {
			continue
		}
		key := strings.ToLower(ext)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, ext)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func saveFallbackMIMEType(opts SaveFileOptions) string {
	if mime := normalizePickerMIMEType(opts.MIMEType); mime != "" {
		return mime
	}
	for _, a := range opts.Accept {
		if mime := normalizePickerMIMEType(a.MIMEType); mime != "" {
			return mime
		}
	}
	return ""
}

func validatePickedFiles(files []PickedFile, maxBytes int64) ([]PickedFile, error) {
	if len(files) == 0 {
		return nil, nil
	}
	out := make([]PickedFile, len(files))
	for i, f := range files {
		size := f.Size
		if int64(len(f.Data)) > size {
			size = int64(len(f.Data))
		}
		if maxBytes > 0 && size > maxBytes {
			return nil, ErrPickerTooLarge
		}
		var copied []byte
		if len(f.Data) > 0 {
			copied = make([]byte, len(f.Data))
			copy(copied, f.Data)
		} else if f.Data != nil {
			copied = []byte{}
		}
		f.Size = size
		f.Data = copied
		out[i] = f
	}
	return out, nil
}
