package device

import (
	"bytes"
	"errors"
)

// ErrBlocked reports that the browser did not let the page open a new tab.
// Browsers allow it for a few seconds after a press, so show a button that the
// person can press again.
var ErrBlocked = errors.New("device: the browser blocked the new tab")

// OpenedBlob records a file shown with OpenBlob on a Mock.
type OpenedBlob struct {
	Name     string
	MimeType string
	Data     []byte
}

// showable reports whether data may get a blob URL as mimeType. A blob URL has
// the app's own origin, so only types that browsers draw and never run pass.
// The type must match exactly: a parameter, a capital letter or a space makes
// it a different string, and refusing is safer than guessing how a browser will
// read it. The first bytes must belong to the type, so a page of HTML labelled
// as an image does not pass either.
func showable(mimeType string, data []byte, allowPDF bool) bool {
	switch mimeType {
	case "image/png":
		return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
	case "image/jpeg":
		return bytes.HasPrefix(data, []byte("\xff\xd8\xff"))
	case "image/gif":
		return bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))
	case "image/webp":
		return len(data) >= 14 && string(data[:4]) == "RIFF" && string(data[8:14]) == "WEBPVP"
	case "image/avif":
		return isAVIF(data)
	case "application/pdf":
		return allowPDF && bytes.HasPrefix(data, []byte("%PDF-"))
	}
	return false
}

// isAVIF reports whether data starts with an ISO media "ftyp" box that names an
// AVIF brand, either as the major brand or in the list of compatible brands.
func isAVIF(data []byte) bool {
	if len(data) < 16 || string(data[4:8]) != "ftyp" {
		return false
	}
	size := uint64(data[0])<<24 | uint64(data[1])<<16 | uint64(data[2])<<8 | uint64(data[3])
	if size < 16 || size%4 != 0 || size > uint64(len(data)) {
		return false
	}
	box := data[:size]
	for i := 8; i < len(box); i += 4 {
		if i == 12 {
			continue // the minor version is a number, not a brand
		}
		if b := string(box[i : i+4]); b == "avif" || b == "avis" {
			return true
		}
	}
	return false
}
