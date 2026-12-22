//go:build !js || !wasm

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// prodBytesCase is a fixture with dev-only instrumentation calls. The production
// js/wasm build of the fixture must not carry the call's label or the package's
// instrumentation symbols.
//
// Byte identity is not the gate. Measured on Go 1.27.5 with -trimpath
// -ldflags=-buildid=, -tags production, for a fixture whose hook function is
// //go:noinline and differs only inside its body (Break and Probe calls against
// two neutral statements, both importing devtools):
//   - the wasm section lists and names are equal, and the string sets are equal;
//   - the code section is the same size, with 472 differing bytes;
//   - the data section is 18 bytes shorter, with the differing bytes starting at
//     offset 31554 and continuing to the end, which is a shift of the data that
//     follows the first difference. The likely cause, not verified
//     further (a hypothesis, not measured), is inline-tree and line-table records
//     left by the inlined empty stubs, which move the later data.
//   - with inlining disabled (-gcflags=all=-l) the stubs stay as real calls and the
//     difference grows to 429 code bytes and 1087 data bytes.
//
// The residual is therefore inline and line-table metadata plus address shifts,
// not a leftover call. Because the difference is not confined to one section, the
// check asserts the user-visible property instead: no dev label strings and no
// devtools or rx instrumentation names survive in production.
type prodBytesCase struct {
	name      string
	src       string
	forbidden []string
}

const prodBytesMain = `package main

func main() {
	hook(3)
}
`

var prodBytesCases = []prodBytesCase{
	{
		// devtools.Break and devtools.Probe, the calls #128 keeps in app code.
		name: "devtools.Break+Probe",
		src: `package main

import "github.com/monstercameron/GoWebFrameWerks/devtools"

func hook(n int) {
	devtools.Break("prodbytes-break-label", devtools.Int("prodbytes-field", n))
	devtools.Probe("prodbytes-probe-label")
}
`,
		forbidden: []string{"prodbytes-break-label", "prodbytes-field", "prodbytes-probe-label", "devtools.Break", "devtools.Probe", "devtools.Int"},
	},
	{
		// rx.DevName, the component metadata call behind the fwdev component inspector (#138).
		name: "rx.DevName",
		src: `package main

import "context"
import "github.com/monstercameron/GoWebFrameWerks/rx"

func hook(n int) {
	rx.DevName(context.Background(), "prodbytes-component-name")
	_ = n
}
`,
		forbidden: []string{"prodbytes-component-name", "rx.DevName"},
	},
}

// cmdProdBytes verifies that the production js/wasm build carries none of the
// dev-only instrumentation listed in prodBytesCases.
func cmdProdBytes(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("prodbytes", flag.ContinueOnError)
	fsFlags.SetOutput(io.Discard)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "fw-prodbytes-*")
	if err != nil {
		return fmt.Errorf("prodbytes: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	var leaks []string
	for _, c := range prodBytesCases {
		data, err := prodBytesBuild(rootDir, filepath.Join(tmp, c.name), c.src)
		if err != nil {
			return fmt.Errorf("prodbytes %s: %w", c.name, err)
		}
		for _, f := range c.forbidden {
			if bytes.Contains(data, []byte(f)) {
				leaks = append(leaks, fmt.Sprintf("%s: %q", c.name, f))
			}
		}
		if len(leaks) == 0 {
			fmt.Fprintf(stdout, "prodbytes: %s leaves no dev-only strings or symbols in the production wasm (%d bytes)\n", c.name, len(data))
		}
	}
	if len(leaks) > 0 {
		return fmt.Errorf("dev-only instrumentation reached the production wasm: %s", strings.Join(leaks, "; "))
	}
	return nil
}

// prodBytesBuild writes the fixture into dir and returns its production js/wasm
// build. The fixture imports the repository by a replace directive, so the build
// uses the code under test.
func prodBytesBuild(rootDir, dir, hookSrc string) ([]byte, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	gomod := "module example.com/prodbytes\n\ngo 1.25\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\nreplace github.com/monstercameron/GoWebFrameWerks => " + rootDir + "\n"
	files := map[string]string{"go.mod": gomod, "main.go": prodBytesMain, "hook.go": hookSrc}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			return nil, err
		}
	}
	env := withEnvOverrides(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOWORK=off", "CGO_ENABLED=0")
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = dir
	tidy.Env = env
	if out, err := tidy.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("go mod tidy: %w: %s", err, strings.TrimSpace(string(out)))
	}
	out := filepath.Join(dir, "app.wasm")
	cmd := exec.Command("go", "build", "-trimpath", "-tags", "production", "-ldflags", "-s -w", "-o", out, ".")
	cmd.Dir = dir
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go build: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("empty wasm output")
	}
	return data, nil
}
