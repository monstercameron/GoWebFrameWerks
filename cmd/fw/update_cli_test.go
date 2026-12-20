package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUpdateReportsRevertedRewrites checks that fw update names
// FW-UPDATE-TYPECHECK, the file and the line of a reverted edit in text, JSON
// and dry-run output.
func TestUpdateReportsRevertedRewrites(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve checkout root: %v", err)
	}
	const src = `package main

import "github.com/monstercameron/GoWebFrameWerks/rx"

var _ rx.Signal[int]

type store struct{}

func (store) Insert(a, b int) {}

func fill(l *rx.KeyedList[int, string], s store) { l.Insert(1.5, 2); s.Insert(1, 2) }
`
	tests := []struct {
		name string
		args []string
		json bool
	}{
		{name: "text", args: []string{"update"}},
		{name: "text dry run", args: []string{"update", "--dry-run"}},
		{name: "json", args: []string{"--json", "update"}, json: true},
		{name: "json dry run", args: []string{"--json", "update", "--dry-run"}, json: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			mod := "module example.com/app\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\nreplace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(root) + "\n"
			for name, body := range map[string]string{"go.mod": mod, "main.go": src} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
					t.Fatalf("write %s: %v", name, err)
				}
			}
			t.Chdir(dir)
			var stdout, stderr bytes.Buffer
			if code := run(context.Background(), tc.args, &stdout, &stderr); code != exitOK {
				t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
			}
			if tc.json {
				var env struct {
					Data struct {
						Hints []struct {
							File string `json:"file"`
							Line int    `json:"line"`
							Rule string `json:"rule"`
							Msg  string `json:"message"`
						} `json:"hints"`
					} `json:"data"`
				}
				if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
					t.Fatalf("decode: %v\n%s", err, stdout.String())
				}
				for _, h := range env.Data.Hints {
					if h.Rule == "FW-UPDATE-TYPECHECK" && h.File == "main.go" && h.Line == 11 && strings.Contains(h.Msg, "InsertAt") {
						return
					}
				}
				t.Fatalf("no FW-UPDATE-TYPECHECK hint for main.go:11 in %+v", env.Data.Hints)
			}
			if want := "hint: main.go:11 FW-UPDATE-TYPECHECK"; !strings.Contains(stderr.String(), want) {
				t.Fatalf("stderr lacks %q:\n%s", want, stderr.String())
			}
		})
	}
}
