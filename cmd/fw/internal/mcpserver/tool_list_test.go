package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files")

// TestToolListGolden fails when an MCP tool is added, removed, renamed or
// changes its input schema, so the change is reviewed as a diff. Regenerate
// with: go test ./internal/mcpserver -run TestToolListGolden -update
func TestToolListGolden(t *testing.T) {
	s := New(Options{ProjectDir: t.TempDir()})
	res, rpcErr := s.dispatch(context.Background(), "tools/list", nil)
	if rpcErr != nil {
		t.Fatalf("tools/list: %v", rpcErr)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CanonicalToolList(raw)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "mcp-tools.golden.json")
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden file (create it with -update): %v", err)
	}
	// Git may check the file out with CRLF endings.
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		gotLines, wantLines := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
		i := 0
		for i < len(gotLines) && i < len(wantLines) && gotLines[i] == wantLines[i] {
			i++
		}
		t.Errorf("tools/list differs from %s at line %d: got %q, want %q; run with -update and review the diff",
			path, i+1, lineAt(gotLines, i), lineAt(wantLines, i))
	}
}

func lineAt(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return "<end of file>"
}
