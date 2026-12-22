package builder

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fakeEncoderFail makes the fake encoders fail with a message on stderr.
const fakeEncoderFail = "FW_TEST_FAKE_ENCODER_FAIL"

// TestMain lets a copy of the test binary named avifenc or cwebp act as that
// encoder, so the encoder tests need no shell and run on every OS.
func TestMain(m *testing.M) {
	switch tool := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); tool {
	case "avifenc", "cwebp":
		os.Exit(fakeEncoder(tool, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fakeEncoder writes its quality flag into the output, so tests can see which
// quality the build asked for. It fails when the input PNG is missing or empty.
func fakeEncoder(tool string, args []string) int {
	if slices.Contains(args, "-version") || slices.Contains(args, "--version") {
		fmt.Printf("fake %s 1.0\n", tool)
		return 0
	}
	if os.Getenv(fakeEncoderFail) != "" {
		fmt.Fprintln(os.Stderr, "boom")
		return 7
	}
	qualityFlag, label := "--qcolor", "FAKE-AVIF"
	if tool == "cwebp" {
		qualityFlag, label = "-q", "FAKE-WEBP"
	}
	var quality, in, out string
	for i, a := range args {
		if i > 0 && args[i-1] == qualityFlag {
			quality = a
		}
		if strings.HasSuffix(a, ".png") {
			in = a
		}
		out = a // both encoders are called with the output path last
	}
	if info, err := os.Stat(in); err != nil || info.Size() == 0 {
		return 3
	}
	if err := os.WriteFile(out, fmt.Appendf(nil, "%s q=%s\n", label, quality), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 4
	}
	return 0
}

// installFakeEncoders puts fake avifenc and cwebp first on PATH for one test.
func installFakeEncoders(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, tool := range []string{"avifenc", "cwebp"} {
		if runtime.GOOS == "windows" {
			tool += ".exe"
		}
		if err := copyExecutable(self, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func copyExecutable(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}
