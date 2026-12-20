//go:build !js || !wasm

package testkit_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// dropZone lists the names of the files dropped or pasted on it and the number
// the limits rejected.
func dropZone(limits device.FileLimits) func(context.Context) h.Node {
	return func(context.Context) h.Node {
		names := rx.New("")
		rejected := rx.New(0)
		onFiles := func(ev h.Event) {
			files, err := device.FilesFromDropWith(ev, limits)
			var le *device.FileLimitError
			n := 0
			if errors.As(err, &le) {
				n = len(le.Rejected)
			}
			list := make([]string, len(files))
			for i, f := range files {
				list[i] = f.Name
			}
			names.Set(strings.Join(list, ","))
			rejected.Set(n)
		}
		return h.Div(
			h.TestID("zone"),
			h.OnDrop(onFiles),
			h.OnPaste(onFiles),
			h.P(h.TestID("names"), h.Text(names.Get)),
			h.P(h.TestID("rejected"), h.TextInt(rejected.Get)),
		)
	}
}

func TestDropFilesAndPasteFiles(t *testing.T) {
	files := []device.File{
		device.NewMemoryFile("b.txt", "text/plain", []byte("bb")),
		device.NewMemoryFile("ünï.png", "", nil),
		device.NewMemoryFile("b.txt", "text/plain", []byte("again")),
		device.NewMemoryFile("big.bin", "application/octet-stream", make([]byte, 100)),
	}
	tests := []struct {
		name         string
		limits       device.FileLimits
		files        []device.File
		wantNames    string
		wantRejected string
	}{
		{name: "ordered with duplicates and empty", files: files[:3], wantNames: "b.txt,ünï.png,b.txt", wantRejected: "0"},
		{name: "per-file limit reports rejection", limits: device.FileLimits{MaxFileSize: 10}, files: files, wantNames: "b.txt,ünï.png,b.txt", wantRejected: "1"},
		{name: "count limit", limits: device.FileLimits{MaxFiles: 1}, files: files, wantNames: "b.txt", wantRejected: "3"},
		{name: "no files", files: nil, wantNames: "", wantRejected: "0"},
	}
	for _, kind := range []string{"drop", "paste"} {
		for _, tc := range tests {
			t.Run(kind+" "+tc.name, func(t *testing.T) {
				dom := testkit.Mount(t, dropZone(tc.limits))
				zone := dom.ByTestID("zone")
				if kind == "drop" {
					zone.DropFiles(tc.files...)
				} else {
					zone.PasteFiles(tc.files...)
				}
				if got := dom.ByTestID("names").Text(); got != tc.wantNames {
					t.Errorf("names = %q, want %q", got, tc.wantNames)
				}
				if got := dom.ByTestID("rejected").Text(); got != tc.wantRejected {
					t.Errorf("rejected = %q, want %q", got, tc.wantRejected)
				}
			})
		}
	}
}

func TestDropFilesBubblesFromChildAndKeepsContent(t *testing.T) {
	var got []device.File
	var count int
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(h.OnDrop(func(ev h.Event) {
			got = device.FilesFromDrop(ev)
			count = ev.FilesCount()
		}), h.Span(h.TestID("inner"), h.T("drop here")))
	})
	dom.ByTestID("inner").DropFiles(device.NewMemoryFile("n.txt", "text/plain", []byte("hello")))
	if len(got) != 1 || count != 1 {
		t.Fatalf("got %d files, FilesCount %d, want 1 and 1", len(got), count)
	}
	b, err := got[0].Bytes(context.Background())
	if err != nil || string(b) != "hello" || got[0].Type != "text/plain" || got[0].Size != 5 {
		t.Errorf("file = (%q, %v, %q, %d), want hello/text/plain/5", b, err, got[0].Type, got[0].Size)
	}
}

func TestDropFilesDisabledIgnored(t *testing.T) {
	called := false
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Button(h.TestID("b"), h.Disabled(true), h.OnDrop(func(h.Event) { called = true }))
	})
	dom.ByTestID("b").DropFiles(device.NewMemoryFile("x", "", nil))
	if called {
		t.Error("disabled element received drop, want ignored")
	}
}

func TestEventFilesFromTestkit(t *testing.T) {
	files := []device.File{
		device.NewMemoryFile("a.txt", "text/plain", []byte("hi")),
		device.NewMemoryFile("b", "", nil),
	}
	for _, kind := range []string{"drop", "paste", "change"} {
		t.Run(kind, func(t *testing.T) {
			var got []h.EventFile
			dom := testkit.Mount(t, func(context.Context) h.Node {
				fn := func(ev h.Event) { got = ev.Files() }
				return h.Input(h.Type("file"), h.TestID("z"), h.On(kind, fn))
			})
			el := dom.ByTestID("z")
			switch kind {
			case "drop":
				el.DropFiles(files...)
			case "paste":
				el.PasteFiles(files...)
			default:
				el.SelectFiles(files...)
			}
			if len(got) != 2 || got[0].Name != "a.txt" || got[0].Type != "text/plain" || got[0].Size != 2 || got[1].Name != "b" || got[1].Size != 0 {
				t.Fatalf("Files() = %+v, want a.txt then b", got)
			}
			if b, err := got[0].Bytes(context.Background()); err != nil || string(b) != "hi" {
				t.Errorf("Bytes() = %q, %v, want hi", b, err)
			}
		})
	}
}
