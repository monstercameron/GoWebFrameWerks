package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestInspectFrameworkFeedFixture(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate test source")
	}
	projectDir := filepath.Join(filepath.Dir(source), "testdata", "framework-feed")
	got := inspectFramework(projectDir)
	want := FrameworkCheck{
		Version:    "v1.10.1",
		Procedures: []string{"feed.list", "feed.publish"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{`"version":"v1.10.1"`, `"feed.list"`, `"feed.publish"`} {
		if !strings.Contains(string(encoded), value) {
			t.Errorf("check report %s missing %s", encoded, value)
		}
	}
}

func TestInspectFrameworkIgnoresTestBindings(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n\nrequire github.com/monstercameron/GoWebFrameWerks v1.2.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package app\nfunc bind() { rpc.Query[In, Out](client, \"feed.list\", handler) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main_test.go"), []byte("package app\nfunc testOnly() { rpc.Action[In, Out](client, \"hidden\", handler) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := inspectFramework(dir)
	if !reflect.DeepEqual(got.Procedures, []string{"feed.list"}) {
		t.Fatalf("got %v, want %v", got.Procedures, []string{"feed.list"})
	}
}
