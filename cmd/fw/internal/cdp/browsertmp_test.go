package cdp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// longRoot returns a profile root whose profiles are too deep for a Unix socket.
func longRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), strings.Repeat("deep-project-dir-", 5))
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	return root
}

func TestFitsSocket(t *testing.T) {
	tests := []struct {
		name string
		n    int
		want bool
	}{
		{"short", 20, true},
		{"at the budget", socketPathBudget - socketTail, true},
		{"one over", socketPathBudget - socketTail + 1, false},
		{"long", 200, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := fitsSocket(tc.n); got != tc.want {
				t.Errorf("fitsSocket(%d) = %v, want %v", tc.n, got, tc.want)
			}
		})
	}
}

func TestPickOutsideTemp(t *testing.T) {
	// macOS's own temp directory is about 49 bytes and does not leave room.
	mac := "/var/folders/zz/zyxvpxvq6csfxvn_n0000000000000/T"
	tests := []struct {
		name  string
		bases []string
		want  string
	}{
		{"first fits", []string{"/tmp", "/var/tmp"}, "/tmp"},
		{"first too long falls back", []string{mac, "/tmp"}, "/tmp"},
		{"none fits", []string{strings.Repeat("x", 90)}, ""},
		{"empty skipped", []string{"", "/tmp"}, "/tmp"},
		{"no bases", nil, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := pickOutsideTemp(tc.bases); got != tc.want {
				t.Errorf("pickOutsideTemp(%v) = %q, want %q", tc.bases, got, tc.want)
			}
		})
	}
}

func TestMakeBrowserTemp(t *testing.T) {
	t.Run("short profile keeps the temp directory inside", func(t *testing.T) {
		tmp, outside, err := makeBrowserTemp("p-1") // a short path; nothing is created for it
		if tmp != "" || outside != "" || err != nil {
			t.Errorf("got %q, %q, %v; want no outside directory", tmp, outside, err)
		}
	})
	t.Run("long profile gets a short owned directory", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows has no socket path limit and keeps the temp directory in the profile")
		}
		profile := filepath.Join(longRoot(t), "p-123456789")
		tmp, outside, err := makeBrowserTemp(profile)
		if err != nil {
			t.Fatalf("makeBrowserTemp: %v", err)
		}
		t.Cleanup(func() { removeOutsideTemp(outside) })
		if tmp == "" || tmp != outside {
			t.Fatalf("got tmp %q outside %q, want one short directory", tmp, outside)
		}
		if !fitsSocket(len(tmp)) {
			t.Errorf("directory %q (%d bytes) does not fit the socket budget", tmp, len(tmp))
		}
		if st, err := os.Stat(tmp); err != nil || !st.IsDir() {
			t.Errorf("directory %q was not created: %v", tmp, err)
		}
		removeOutsideTemp(outside)
		if _, err := os.Stat(tmp); !os.IsNotExist(err) {
			t.Errorf("directory %q still exists after removeOutsideTemp (stat err %v)", tmp, err)
		}
	})
	t.Run("windows is never moved", func(t *testing.T) {
		if runtime.GOOS != "windows" {
			t.Skip("Windows only")
		}
		_, outside, err := makeBrowserTemp(filepath.Join(longRoot(t), "p-1"))
		if outside != "" || err != nil {
			t.Errorf("got outside %q, %v; want none", outside, err)
		}
	})
}

func TestRemoveOutsideTempRefusesForeignDirectories(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keep-me")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	removeOutsideTemp(dir)
	removeOutsideTemp("")
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("a directory without the fwb- prefix was removed: %v", err)
	}
	// A prefixed directory outside the temp bases is refused too.
	nested := filepath.Join(t.TempDir(), outsideTempPrefix+"999")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	removeOutsideTemp(nested)
	if _, err := os.Stat(nested); err != nil {
		t.Errorf("a fwb- directory outside the temp bases was removed: %v", err)
	}
}

func TestCleanStaleProfilesRemovesOutsideTemp(t *testing.T) {
	root := t.TempDir()
	outside, err := os.MkdirTemp(os.TempDir(), outsideTempPrefix)
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(outside) })
	dir := filepath.Join(root, "p-crashed")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := writeProfileLock(dir, profileLock{OwnerPID: deadPID(t), TmpDir: outside}); err != nil {
		t.Fatalf("writeProfileLock: %v", err)
	}
	if got := CleanStaleProfiles(root); got != 1 {
		t.Fatalf("CleanStaleProfiles removed %d, want 1", got)
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Errorf("outside temp directory %s still exists (stat err %v)", outside, err)
	}
}

// A launch under a root too deep for the browser's singleton socket moves the
// browser's temp directory, and Stop removes it with the profile.
func TestLaunchLongRootOwnsAndRemovesTemp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps the temp directory in the profile")
	}
	opts := useFakeBrowser(t)
	opts.Mode = ModePort
	opts.ProfileRoot = longRoot(t)
	b, err := Launch(context.Background(), opts)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	if b.tmp == "" || !fitsSocket(len(b.tmp)) {
		t.Fatalf("got outside temp %q, want a short directory", b.tmp)
	}
	if lock, ok := readProfileLock(b.ProfileDir()); !ok || lock.TmpDir != b.tmp {
		t.Errorf("got lock %+v ok=%v, want TmpDir %q", lock, ok, b.tmp)
	}
	if err := b.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	for _, p := range []string{b.tmp, b.ProfileDir()} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists after Stop (stat err %v)", p, err)
		}
	}
}

// A failed launch under a long root leaves no short directory behind.
func TestLaunchFailureUnderLongRootLeavesNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps the temp directory in the profile")
	}
	opts := useFakeBrowser(t)
	opts.Mode = ModePort
	opts.ProfileRoot = longRoot(t)
	opts.Executable = filepath.Join(t.TempDir(), "missing-browser")
	tmpBase := t.TempDir()
	t.Setenv("TMPDIR", tmpBase)
	if _, err := Launch(context.Background(), opts); err == nil {
		t.Fatal("Launch of a missing executable succeeded, want an error")
	}
	if left := profilesIn(t, opts.ProfileRoot); len(left) != 0 {
		t.Errorf("profile root holds %v after a failed launch, want nothing", left)
	}
	entries, _ := os.ReadDir(tmpBase)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), outsideTempPrefix) {
			t.Errorf("short temp directory %s left after a failed launch", e.Name())
		}
	}
}

// With a real browser, a root too deep for the singleton socket must launch.
func TestRealBrowserLongProfileRoot(t *testing.T) {
	exe := FindBrowser()
	if exe == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := Launch(ctx, LaunchOptions{Executable: exe, ProfileRoot: longRoot(t)})
	if err != nil {
		t.Fatalf("Launch under a long root: %v", err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	tmp := b.tmp
	if err := b.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if tmp != "" {
		if _, err := os.Stat(tmp); !os.IsNotExist(err) {
			t.Errorf("short temp directory %s still exists after Stop (stat err %v)", tmp, err)
		}
	}
}
