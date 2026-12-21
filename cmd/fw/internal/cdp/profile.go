package cdp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// profilePrefix names every profile directory this package creates.
	profilePrefix = "p-"
	// lockName is the file that proves a profile directory is ours.
	lockName = "fw-browser.lock"
)

// profileLock is written into each profile directory. A later run treats a
// directory as its own to delete only when this file names an owner that is no
// longer running.
type profileLock struct {
	OwnerPID   int    `json:"ownerPid"`
	BrowserPID int    `json:"browserPid"`
	StartedAt  string `json:"startedAt"`
	// TmpDir is the short temp directory outside the profile, when the browser
	// got one; the stale-profile cleanup removes it with the profile.
	TmpDir string `json:"tmpDir,omitempty"`
}

func writeProfileLock(dir string, l profileLock) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, lockName), raw, 0o600)
}

func readProfileLock(dir string) (profileLock, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, lockName))
	if err != nil {
		return profileLock{}, false
	}
	var l profileLock
	if json.Unmarshal(raw, &l) != nil || l.OwnerPID <= 0 {
		return profileLock{}, false
	}
	return l, true
}

// removeTries bounds removeProfile to about thirty seconds; a variable so tests
// can shorten it.
var removeTries = 300

// removeProfile deletes a profile directory. Windows keeps browser files open
// for a moment after the process exits, so a failed removal is retried.
func removeProfile(dir string) error {
	var err error
	for i := 0; i < removeTries; i++ {
		if err = os.RemoveAll(dir); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// CleanStaleProfiles removes profile directories under root that a crashed fw
// run left behind and returns how many it removed. A directory qualifies only
// when its lock file names an owner process that is no longer running. If the
// recorded browser process is still alive and its command line names this
// exact profile, that browser is stopped by PID first; anything else is left
// alone, so a live dev server's browsers and unrelated files are never touched.
func CleanStaleProfiles(root string) int {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), profilePrefix) {
			continue
		}
		dir := filepath.Join(root, e.Name())
		lock, ok := readProfileLock(dir)
		if !ok || isProcessAlive(lock.OwnerPID) {
			continue
		}
		if lock.BrowserPID > 0 && isProcessAlive(lock.BrowserPID) {
			cmdline, err := processCommandLine(lock.BrowserPID)
			if err != nil || !strings.Contains(cmdline, dir) {
				continue
			}
			killTree(lock.BrowserPID)
			if !waitGone(lock.BrowserPID, 5*time.Second) {
				continue
			}
		}
		if removeProfile(dir) == nil {
			removeOutsideTemp(lock.TmpDir)
			removed++
		}
	}
	return removed
}

// waitGone polls until pid has exited or the timeout passes.
func waitGone(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for isProcessAlive(pid) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
	return true
}
