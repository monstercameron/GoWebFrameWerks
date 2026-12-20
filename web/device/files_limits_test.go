//go:build !js || !wasm

package device_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// fakeTransfer is a native event payload carrying files, as testkit's is.
type fakeTransfer []device.File

func (f fakeTransfer) EventFileList() []view.EventFileData {
	out := make([]view.EventFileData, len(f))
	for i, file := range f {
		data, _ := file.Bytes(context.Background())
		out[i] = view.EventFileData{Name: file.Name, Type: file.Type, Size: file.Size, Data: data}
	}
	return out
}

func sizedFile(name string, n int) device.File {
	return device.NewMemoryFile(name, "text/plain", []byte(strings.Repeat("x", n)))
}

func TestFilesFromDropWithLimits(t *testing.T) {
	files := []device.File{sizedFile("a", 10), sizedFile("b", 50), sizedFile("c", 20), sizedFile("d", 0)}
	tests := []struct {
		name         string
		limits       device.FileLimits
		wantAccepted []string
		wantRejected map[string]device.RejectReason
	}{
		{name: "zero means no limit", wantAccepted: []string{"a", "b", "c", "d"}},
		{name: "count", limits: device.FileLimits{MaxFiles: 2}, wantAccepted: []string{"a", "b"},
			wantRejected: map[string]device.RejectReason{"c": device.RejectTooMany, "d": device.RejectTooMany}},
		{name: "per file", limits: device.FileLimits{MaxFileSize: 20}, wantAccepted: []string{"a", "c", "d"},
			wantRejected: map[string]device.RejectReason{"b": device.RejectTooLarge}},
		{name: "per file boundary is inclusive", limits: device.FileLimits{MaxFileSize: 50}, wantAccepted: []string{"a", "b", "c", "d"}},
		{name: "total", limits: device.FileLimits{MaxTotalSize: 40}, wantAccepted: []string{"a", "c", "d"},
			wantRejected: map[string]device.RejectReason{"b": device.RejectTotalTooLarge}},
		{name: "total across files", limits: device.FileLimits{MaxTotalSize: 25}, wantAccepted: []string{"a", "d"},
			wantRejected: map[string]device.RejectReason{"b": device.RejectTotalTooLarge, "c": device.RejectTotalTooLarge}},
		{name: "rejected file not counted in total", limits: device.FileLimits{MaxFileSize: 20, MaxTotalSize: 30}, wantAccepted: []string{"a", "c", "d"},
			wantRejected: map[string]device.RejectReason{"b": device.RejectTooLarge}},
		{name: "all limits", limits: device.FileLimits{MaxFiles: 1, MaxFileSize: 20, MaxTotalSize: 5}, wantAccepted: []string{"d"},
			wantRejected: map[string]device.RejectReason{"a": device.RejectTotalTooLarge, "b": device.RejectTooLarge, "c": device.RejectTotalTooLarge}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ev := h.NewEvent(view.EventData{RawVal: fakeTransfer(files)})
			got, err := device.FilesFromDropWith(ev, tc.limits)
			var names []string
			for _, f := range got {
				names = append(names, f.Name)
			}
			if strings.Join(names, ",") != strings.Join(tc.wantAccepted, ",") {
				t.Errorf("accepted = %v, want %v", names, tc.wantAccepted)
			}
			if len(tc.wantRejected) == 0 {
				if err != nil {
					t.Errorf("err = %v, want nil", err)
				}
				return
			}
			var le *device.FileLimitError
			if !errors.As(err, &le) || !errors.Is(err, device.ErrFileLimit) {
				t.Fatalf("err = %v, want *FileLimitError matching ErrFileLimit", err)
			}
			if len(le.Rejected) != len(tc.wantRejected) {
				t.Fatalf("rejected = %d files, want %d", len(le.Rejected), len(tc.wantRejected))
			}
			for _, r := range le.Rejected {
				if tc.wantRejected[r.File.Name] != r.Reason {
					t.Errorf("rejected %q reason = %q, want %q", r.File.Name, r.Reason, tc.wantRejected[r.File.Name])
				}
			}
		})
	}
}

func TestFilesFromDropWithNoFiles(t *testing.T) {
	got, err := device.FilesFromDropWith(h.NewEvent(view.EventData{}), device.FileLimits{MaxFiles: 1})
	if got != nil || err != nil {
		t.Fatalf("got (%v, %v), want (nil, nil)", got, err)
	}
}
