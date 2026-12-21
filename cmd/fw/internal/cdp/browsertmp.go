package cdp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// outsideTempPrefix names the short temp directories makeBrowserTemp creates
	// outside a profile.
	outsideTempPrefix = "fwb-"
	// socketTail is the longest part Chrome appends to its temp directory for the
	// singleton socket: "/com.google.Chrome.XXXXXX/SingletonSocket".
	socketTail = len("/com.google.Chrome.XXXXXX/SingletonSocket")
	// outsideTempName bounds the name os.MkdirTemp gives a directory: the prefix
	// and up to ten digits.
	outsideTempName = len(outsideTempPrefix) + 10
	// socketPathBudget is the longest socket path fw accepts. A Unix socket path
	// holds 107 bytes on Linux and 103 on macOS; the rest is margin.
	socketPathBudget = 100
)

// fitsSocket reports whether a browser temp directory of length n keeps the
// singleton socket path within socketPathBudget.
func fitsSocket(n int) bool { return n+socketTail <= socketPathBudget }

// pickOutsideTemp returns the first base from which a short temp directory fits
// the socket budget, or "" when none does.
func pickOutsideTemp(bases []string) string {
	for _, base := range bases {
		if base != "" && fitsSocket(len(base)+1+outsideTempName) {
			return base
		}
	}
	return ""
}

// makeBrowserTemp decides where the browser's temp files go. It returns the
// directory for TMPDIR and, when that directory is a short one outside the
// profile, its path again as outside so the Browser can remove it. When outside
// is "" the caller uses <profile>/tmp.
//
// Chrome on Linux and macOS binds a Unix socket at
// $TMPDIR/com.google.Chrome.XXXXXX/SingletonSocket and refuses to start when the
// path is too long, so a deep profile root needs a shorter directory. Windows
// has no such limit and always keeps the temp directory in the profile.
func makeBrowserTemp(profile string) (tmp, outside string, err error) {
	if runtime.GOOS == "windows" || fitsSocket(len(filepath.Join(profile, "tmp"))) {
		return "", "", nil
	}
	// /tmp is the fallback for macOS, whose own temp directory is about 49 bytes.
	base := pickOutsideTemp([]string{os.TempDir(), "/tmp"})
	if base == "" {
		return "", "", nil // nothing shorter exists; the launch reports the browser's error
	}
	dir, err := os.MkdirTemp(base, outsideTempPrefix)
	if err != nil {
		return "", "", err
	}
	return dir, dir, nil
}

// removeOutsideTemp deletes a directory makeBrowserTemp created. It refuses any
// path that does not carry the prefix or does not sit directly in one of the
// temp bases makeBrowserTemp uses, so a corrupt lock file cannot make it delete
// something else.
func removeOutsideTemp(dir string) {
	if dir == "" || !strings.HasPrefix(filepath.Base(dir), outsideTempPrefix) {
		return
	}
	parent := filepath.Clean(filepath.Dir(dir))
	if parent != filepath.Clean(os.TempDir()) && parent != "/tmp" {
		return
	}
	_ = os.RemoveAll(dir)
}
