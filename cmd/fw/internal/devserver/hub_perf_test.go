package devserver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecordingPathKeepsTheNewestFiles(t *testing.T) {
	root := t.TempDir()
	h := &AgentHub{browsers: NewBrowserManager(BrowserManagerOptions{ProjectDir: root})}
	dir := filepath.Join(root, ".fw", "traces")
	var first, last string
	for i := range keptRecordings + 3 {
		path, err := h.recordingPath("traces", ".json")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = path
		}
		last = path
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != keptRecordings {
		t.Errorf("got %d recordings, want %d", len(entries), keptRecordings)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Errorf("got %v for the oldest recording, want it removed", err)
	}
	if _, err := os.Stat(last); err != nil {
		t.Errorf("got %v for the newest recording, want it kept", err)
	}
}

func TestModuleNames(t *testing.T) {
	dir := t.TempDir()
	mod := "module example.com/shop\n\ngo 1.25.0\n\nrequire example.com/one v1.0.0\n\nrequire (\n\texample.com/two v0.2.0 // indirect\n)\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	got := moduleNames(dir)
	if got.AppModule != "example.com/shop" || len(got.Modules) != 3 {
		t.Errorf("got %+v, want module example.com/shop and the framework plus two requirements", got)
	}
}
