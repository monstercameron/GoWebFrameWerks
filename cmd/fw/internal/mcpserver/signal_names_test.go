package mcpserver

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const signalNamesSource = `package ui

import "github.com/monstercameron/GoWebFrameWerks/rx"

var theme = rx.New("light") // decl

type state struct {
	open, count *rx.Signal[int]
}

func build() {
	menuOpen := rx.New(false) // define
	var s state
	s.open = rx.New(1)                    // field
	a, b := rx.New(1), rx.New(2)          // pair
	lit := state{count: rx.New(3)}        // literal
	both := state{open: rx.New(1), count: rx.New(2)} // both
	typed := rx.New[int](4)               // generic
	eq := rx.NewEqual(
		[]int{}, nil) // equal
	wrapped := keep(rx.New(5))            // wrapped
	list[0] = rx.New(6)                   // index
	_ = rx.New(7)                         // blank
	if ok { x := rx.New(1); _ = x } else { y := rx.New(2); _ = y } // branches
	byName := map[string]any{"k": rx.New(8)} // mapkey
}
`

// TestSignalNamerRecoversVariableNames covers each way a signal is assigned,
// and the cases where the line does not say which variable holds it.
func TestSignalNamerRecoversVariableNames(t *testing.T) {
	root := t.TempDir()
	write := func(p, body string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ui/home.go", signalNamesSource)
	write("aliased.go", "package main\n\nimport r \"github.com/monstercameron/GoWebFrameWerks/rx\"\n\nvar top = r.New(1)\n")
	write("go.mod", "module example.com/shop\n")
	write("one/dup/x.go", signalNamesSource)
	write("two/dup/x.go", signalNamesSource)

	// line returns the line of the source that carries the marker comment.
	line := func(marker string) string {
		t.Helper()
		for i, l := range strings.Split(signalNamesSource, "\n") {
			if strings.HasSuffix(l, "// "+marker) {
				return strconv.Itoa(i + 1)
			}
		}
		t.Fatalf("no line marked %q", marker)
		return ""
	}
	at := func(marker string) string { return "ui/home.go:" + line(marker) }
	equalLine, _ := strconv.Atoi(line("equal"))

	s := New(Options{ProjectDir: root})
	for _, tc := range []struct{ key, want string }{
		{at("decl"), "theme"},
		{at("define"), "menuOpen"},
		{at("field"), "s.open"},
		{at("pair"), "a"},
		{at("pair") + "#2", "b"},
		{at("pair") + "#3", ""},
		{at("literal"), "count"},
		{at("both"), "open"},
		{at("both") + "#2", "count"},
		{at("generic"), "typed"},
		{"ui/home.go:" + strconv.Itoa(equalLine-1), "eq"},
		{at("wrapped"), ""},
		{at("index"), ""},
		{at("blank"), ""},
		{at("branches"), ""},
		{at("branches") + "#2", ""},
		{at("mapkey"), ""},
		{"ui/home.go:1", ""},
		{"ui/missing.go:3", ""},
		{"dup/x.go:" + line("define"), ""},
		{filepath.Base(root) + "/aliased.go:5", "top"},
		{"shop/aliased.go:5", "top"},
		{"menuOpen", ""},
	} {
		got := s.nameSignals([]SignalSnapshot{{Key: tc.key, Auto: true}})[0].Key
		want := tc.key
		if tc.want != "" {
			want += " " + tc.want
		}
		if got != want {
			t.Errorf("name of %q = %q, want %q", tc.key, got, want)
		}
	}

	explicit := s.nameSignals([]SignalSnapshot{{Key: at("define")}})[0].Key
	if explicit != at("define") {
		t.Errorf("explicit entry renamed to %q", explicit)
	}
}

// TestRuntimeSignalKeyStripsOnlyAppendedNames checks that fw_signal_set can be
// given the listed name and reaches the app under the name it registered.
func TestRuntimeSignalKeyStripsOnlyAppendedNames(t *testing.T) {
	for in, want := range map[string]string{
		"ui/home.go:95 menuOpen": "ui/home.go:95",
		"ui/home.go:95#2 s.open": "ui/home.go:95#2",
		"ui/home.go:95":          "ui/home.go:95",
		"my explicit key":        "my explicit key",
		"ui/home.go:x name":      "ui/home.go:x name",
	} {
		if got := runtimeSignalKey(in); got != want {
			t.Errorf("runtimeSignalKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRecoveredSecretNameIsRedacted checks that the variable name reaches the
// redaction rules, which a bare file:line name never matched.
func TestRecoveredSecretNameIsRedacted(t *testing.T) {
	got := redactSignal(SignalSnapshot{Key: "ui/home.go:9 apiToken", Value: "abc123", Auto: true})
	if got.Value == "abc123" {
		t.Errorf("value of a signal named apiToken was not redacted")
	}
}
