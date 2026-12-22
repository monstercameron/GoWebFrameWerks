package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCLIDevReportsFailedBuild runs fw dev on an app that does not compile. The
// plain run prints the error on stderr, and with --json every line of stdout is
// one JSON value (issue #214).
func TestCLIDevReportsFailedBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	const want = "cmd/client/main.go"
	for _, jsonOut := range []bool{false, true} {
		name := "text"
		if jsonOut {
			name = "json"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, body := range map[string]string{
				"go.mod":             "module devfail\n\ngo 1.25.0\n",
				"fw.json":            `{"schemaVersion":1,"dev":{"addr":"127.0.0.1:0"}}`,
				"cmd/client/main.go": "package main\n\nfunc main() { missingName() }\n",
			} {
				p := filepath.Join(dir, filepath.FromSlash(file))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(dir)

			pr, pw := io.Pipe()
			var other bytes.Buffer
			args, stdout, stderr := []string{"dev"}, io.Writer(&other), io.Writer(pw)
			if jsonOut {
				args, stdout, stderr = []string{"dev", "--json"}, pw, &other
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			code := make(chan int, 1)
			go func() {
				code <- run(ctx, args, stdout, stderr)
				_ = pw.Close()
			}()

			found := false
			sc := bufio.NewScanner(pr)
			for sc.Scan() {
				line := sc.Text()
				if jsonOut && !json.Valid([]byte(line)) {
					t.Errorf("stdout line is not JSON: %q", line)
				}
				if strings.Contains(line, want) && strings.Contains(line, "undefined: missingName") {
					found = true
					cancel()
				}
			}
			if got := <-code; got != exitOK {
				t.Errorf("exit code = %d, want %d; other output:\n%s", got, exitOK, other.String())
			}
			if !found {
				t.Errorf("fw %s never reported the compile error; other output:\n%s", strings.Join(args, " "), other.String())
			}
			if other.Len() != 0 {
				t.Errorf("unexpected output on the other stream:\n%s", other.String())
			}
		})
	}
}
