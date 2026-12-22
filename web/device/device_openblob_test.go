//go:build !js || !wasm

package device_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

func TestOpenBlobTypeRules(t *testing.T) {
	const (
		png  = "\x89PNG\r\n\x1a\nrest"
		html = "<!doctype html><script>alert(1)</script>"
		avif = "\x00\x00\x00\x14ftypavif\x00\x00\x00\x00mif1rest"
	)
	for _, tc := range []struct {
		name string
		mime string
		data string
		ok   bool
	}{
		{"png", "image/png", png, true},
		{"jpeg", "image/jpeg", "\xff\xd8\xff\xe0rest", true},
		{"gif87a", "image/gif", "GIF87arest", true},
		{"gif89a", "image/gif", "GIF89arest", true},
		{"webp", "image/webp", "RIFF\x10\x00\x00\x00WEBPVP8 rest", true},
		{"avif major brand", "image/avif", avif, true},
		{"avif sequence", "image/avif", "\x00\x00\x00\x14ftypavis\x00\x00\x00\x00msf1", true},
		{"avif compatible brand", "image/avif", "\x00\x00\x00\x18ftypmif1\x00\x00\x00\x00miafavif", true},
		{"pdf", "application/pdf", "%PDF-1.7\n", true},

		{"html", "text/html", html, false},
		{"xhtml", "application/xhtml+xml", html, false},
		{"xml", "text/xml", "<?xml version='1.0'?>", false},
		{"svg", "image/svg+xml", "<svg xmlns='http://www.w3.org/2000/svg'/>", false},
		{"javascript", "text/javascript", "alert(1)", false},
		{"text", "text/plain", "hello", false},
		{"no type", "", png, false},

		{"parameter", "image/png;charset=utf-8", png, false},
		{"second type", "image/png,text/html", png, false},
		{"capitals", "IMAGE/PNG", png, false},
		{"leading space", " image/png", png, false},
		{"trailing space", "image/png ", png, false},
		{"newline", "image/png\n", png, false},
		{"NUL", "image/png\x00", png, false},
		{"alias", "image/jpg", "\xff\xd8\xff\xe0", false},

		{"html as png", "image/png", html, false},
		{"html as jpeg", "image/jpeg", html, false},
		{"html as gif", "image/gif", html, false},
		{"html as webp", "image/webp", html, false},
		{"html as avif", "image/avif", html, false},
		{"html as pdf", "application/pdf", html, false},
		{"svg as png", "image/png", "<svg onload='alert(1)'/>", false},
		{"png as jpeg", "image/jpeg", png, false},
		{"pdf after html", "application/pdf", html + "%PDF-1.7", false},
		{"wav as webp", "image/webp", "RIFF\x10\x00\x00\x00WAVEfmt rest", false},
		{"mp4 as avif", "image/avif", "\x00\x00\x00\x14ftypisom\x00\x00\x00\x00mp42", false},
		{"avif only in minor version", "image/avif", "\x00\x00\x00\x14ftypisom" + "avif" + "mp42", false},
		{"avif after the box", "image/avif", "\x00\x00\x00\x14ftypisom\x00\x00\x00\x00mp42avif", false},
		{"avif box too long", "image/avif", "\xff\xff\xff\xfcftypavif\x00\x00\x00\x00", false},
		{"avif box size zero", "image/avif", "\x00\x00\x00\x00ftypavif\x00\x00\x00\x00", false},
		{"empty", "image/png", "", false},
		{"cut short", "image/png", png[:7], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := device.NewMock()
			err := device.OpenBlob(device.WithMock(context.Background(), m), "f", tc.mime, []byte(tc.data))
			var want error
			if !tc.ok {
				want = device.ErrUnsupportedType
			}
			if !errors.Is(err, want) {
				t.Errorf("OpenBlob(%q) error = %v, want %v", tc.mime, err, want)
			}
			if got := len(m.OpenedBlobs) == 1; got != tc.ok {
				t.Errorf("opened = %v, want %v", got, tc.ok)
			}
		})
	}
}

func TestOpenBlobNative(t *testing.T) {
	data := []byte("%PDF-1.7")
	if err := device.OpenBlob(context.Background(), "a.pdf", "application/pdf", data); !errors.Is(err, device.ErrUnavailable) {
		t.Errorf("OpenBlob without a Mock error = %v, want ErrUnavailable", err)
	}
	m := device.NewMock()
	ctx, cancel := context.WithCancel(device.WithMock(context.Background(), m))
	if err := device.OpenBlob(ctx, "../a.pdf", "application/pdf", data); err != nil {
		t.Fatalf("OpenBlob() error = %v, want nil", err)
	}
	data[0] = 'x'
	got := m.OpenedBlobs[0]
	if got.Name != "a.pdf" || got.MimeType != "application/pdf" || !bytes.Equal(got.Data, []byte("%PDF-1.7")) {
		t.Errorf("recorded %+v, want a copy of a.pdf", got)
	}
	m.OpenErr = device.ErrBlocked
	if err := device.OpenBlob(ctx, "a", "application/pdf", got.Data); !errors.Is(err, device.ErrBlocked) {
		t.Errorf("OpenBlob() error = %v, want ErrBlocked", err)
	}
	cancel()
	if err := device.OpenBlob(ctx, "a", "application/pdf", got.Data); !errors.Is(err, context.Canceled) {
		t.Errorf("OpenBlob(canceled) error = %v, want context.Canceled", err)
	}
}

func TestPreviewBytesNativeIsZero(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	if !device.PreviewBytes(ctx, "image/png", []byte("\x89PNG\r\n\x1a\n")).IsZero() {
		t.Error("PreviewBytes on native is not zero, want zero")
	}
}
