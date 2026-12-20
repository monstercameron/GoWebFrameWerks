package h

import (
	"context"
	"errors"
)

// ErrEventFileBlob is returned by EventFile.Bytes for a browser file: its
// content is read asynchronously, so read it through device.FilesFromDrop.
var ErrEventFileBlob = errors.New("h: browser file content is read through web/device")

// EventFile describes one file carried by a drop, paste or file-input change
// event. It holds a reference, not a copy of the content.
type EventFile struct {
	Name         string
	Type         string
	Size         int64
	LastModified int64

	data []byte
	blob any
}

// Bytes returns a copy of the file's contents for a file a test harness
// supplied. A browser file returns ErrEventFileBlob; read it with
// device.FilesFromDrop and File.Bytes, which honour contexts and event dispatch.
func (f EventFile) Bytes(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.blob != nil {
		return nil, ErrEventFileBlob
	}
	return append([]byte{}, f.data...), nil
}

// JSBlob returns the underlying js.Value File on js/wasm, or (nil, false) for
// a file a test harness supplied.
func (f EventFile) JSBlob() (any, bool) {
	return f.blob, f.blob != nil
}

// Files returns the files a drop, paste or file-input change event carries, in
// order, or nil when it carries none. In the browser it reads
// dataTransfer.files, clipboardData.files or target.files without reading any
// content; natively it returns the files a test harness such as testkit
// attached.
func (e Event) Files() []EventFile { return eventFiles(e) }
