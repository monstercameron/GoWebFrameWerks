//go:build !js || !wasm

package device_test

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// TestClipboardWriteTextAsyncCompletesOnce checks the mock path, which completes
// synchronously. done must run exactly once with the same outcome as
// ClipboardWriteText, and a nil done must be accepted.
func TestClipboardWriteTextAsyncCompletesOnce(t *testing.T) {
	wantErr := errors.New("clipboard locked")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	cases := []struct {
		name     string
		ctx      func(mock *device.Mock) context.Context
		mockErr  error
		wantErr  error
		wantText string
	}{
		{
			name:     "mock accepts the write",
			ctx:      func(m *device.Mock) context.Context { return device.WithMock(context.Background(), m) },
			wantText: "copied",
		},
		{
			name:    "mock reports a denied clipboard",
			ctx:     func(m *device.Mock) context.Context { return device.WithMock(context.Background(), m) },
			mockErr: wantErr,
			wantErr: wantErr,
		},
		{
			name:    "no clipboard in context",
			ctx:     func(*device.Mock) context.Context { return context.Background() },
			wantErr: device.ErrUnavailable,
		},
		{
			name:    "canceled context does not write",
			ctx:     func(m *device.Mock) context.Context { return device.WithMock(canceled, m) },
			wantErr: context.Canceled,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := device.NewMock()
			mock.ClipboardErr = tc.mockErr
			var calls int
			var got error
			device.ClipboardWriteTextAsync(tc.ctx(mock), "copied", func(err error) {
				calls++
				got = err
			})
			if calls != 1 {
				t.Fatalf("done called %d times, want 1", calls)
			}
			if !errors.Is(got, tc.wantErr) {
				t.Fatalf("done error = %v, want %v", got, tc.wantErr)
			}
			if tc.wantText != "" {
				text, err := device.ClipboardReadText(device.WithMock(context.Background(), mock))
				if err != nil || text != tc.wantText {
					t.Fatalf("clipboard = %q (%v), want %q", text, err, tc.wantText)
				}
			}
		})
	}
}

// TestClipboardWriteTextAsyncNilDone checks that a missing callback is allowed.
func TestClipboardWriteTextAsyncNilDone(t *testing.T) {
	mock := device.NewMock()
	device.ClipboardWriteTextAsync(device.WithMock(context.Background(), mock), "x", nil)
	text, err := device.ClipboardReadText(device.WithMock(context.Background(), mock))
	if err != nil || text != "x" {
		t.Fatalf("clipboard = %q (%v), want %q", text, err, "x")
	}
}
