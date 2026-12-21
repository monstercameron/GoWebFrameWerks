//go:build !js || !wasm

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNoSleepViolations(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "plain sleep is flagged",
			src: `package x

import (
	"testing"
	"time"
)

func TestA(t *testing.T) {
	time.Sleep(time.Millisecond)
}
`,
			want: []string{"x_test.go:9: time.Sleep in a test that does not use testing/synctest"},
		},
		{
			name: "synctest import exempts the file",
			src: `package x

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestA(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { time.Sleep(time.Second) })
}
`,
		},
		{
			name: "marker on the line above with a reason",
			src: `package x

import "time"

func f() {
	// fw:realtime waits on a real child process
	time.Sleep(time.Millisecond)
}
`,
		},
		{
			name: "marker on the same line with a reason",
			src: `package x

import "time"

func f() {
	time.Sleep(time.Millisecond) // fw:realtime kernel timer granularity
}
`,
		},
		{
			name: "marker without a reason is reported",
			src: `package x

import "time"

func f() {
	// fw:realtime
	time.Sleep(time.Millisecond)
}
`,
			want: []string{"x_test.go:6: fw:realtime needs a reason after the marker"},
		},
		{
			name: "marker two lines above does not count",
			src: `package x

import "time"

func f() {
	// fw:realtime waits on a real child process

	time.Sleep(time.Millisecond)
}
`,
			want: []string{"x_test.go:8: time.Sleep in a test that does not use testing/synctest"},
		},
		{
			name: "sleep inside a string fixture is not a call",
			src:  "package x\n\nimport \"time\"\n\nvar _ = time.Second\n\nconst fixture = `\nfunc f() { time.Sleep(1) }\n`\n\n// time.Sleep(1) in a comment is not a call either\n",
		},
		{
			name: "aliased time import is followed",
			src: `package x

import tm "time"

func f() { tm.Sleep(1) }
`,
			want: []string{"x_test.go:5: time.Sleep in a test that does not use testing/synctest"},
		},
		{
			name: "another package's Sleep is ignored",
			src: `package x

import "time"

type clock struct{}

func (clock) Sleep(time.Duration) {}

func f(c clock) { c.Sleep(time.Second) }
`,
		},
		{
			name: "file without a time import is ignored",
			src: `package x

func f(time interface{ Sleep(int) }) { time.Sleep(1) }
`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := noSleepViolations("x_test.go", []byte(tc.src))
			if err != nil {
				t.Fatalf("noSleepViolations: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNoSleepViolationsRejectsBrokenSource(t *testing.T) {
	if _, err := noSleepViolations("x_test.go", []byte("package x\nfunc (")); err == nil {
		t.Fatal("got nil error, want a parse error")
	}
}

func writeNoSleepFixture(t *testing.T, root, rel, src string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func TestCmdNoSleepWalksTheTree(t *testing.T) {
	const sleeper = "package x\n\nimport \"time\"\n\nfunc f() { time.Sleep(1) }\n"
	tests := []struct {
		name    string
		files   map[string]string
		wantErr bool
		wantOut string
	}{
		{
			name:    "clean tree passes",
			files:   map[string]string{"a/a_test.go": "package a\n"},
			wantOut: "no-sleep: PASS (1 test files scanned)",
		},
		{
			name: "non-test files, testdata and node_modules are skipped",
			files: map[string]string{
				"a/a.go":                       sleeper,
				"a/testdata/b_test.go":         sleeper,
				"node_modules/m/m_test.go":     sleeper,
				"nested/module/ok_test.go":     "package ok\n",
				"nested/module/go.mod":         "module m\n",
				"nested/module/helper_test.go": "package ok\n",
			},
			wantOut: "no-sleep: PASS (2 test files scanned)",
		},
		{
			name: "nested module violation fails with its path",
			files: map[string]string{
				"nested/module/bad_test.go": sleeper,
				"nested/module/go.mod":      "module m\n",
			},
			wantErr: true,
			wantOut: "nested/module/bad_test.go:5: time.Sleep in a test that does not use testing/synctest",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, src := range tc.files {
				writeNoSleepFixture(t, root, rel, src)
			}
			var out bytes.Buffer
			err := cmdNoSleep([]string{"--root=" + root}, &out)
			if (err != nil) != tc.wantErr {
				t.Fatalf("got err %v, want error=%v\n%s", err, tc.wantErr, out.String())
			}
			if !strings.Contains(out.String(), tc.wantOut) {
				t.Fatalf("got output %q, want it to contain %q", out.String(), tc.wantOut)
			}
		})
	}
}

func TestNoSleepRegisteredInCLI(t *testing.T) {
	root := t.TempDir()
	var out, errOut bytes.Buffer
	if err := runCLI([]string{"no-sleep", "--root=" + root}, &out, &errOut); err != nil {
		t.Fatalf("runCLI no-sleep: got err %v, want nil", err)
	}
}
