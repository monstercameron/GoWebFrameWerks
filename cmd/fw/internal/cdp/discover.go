package cdp

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// FindBrowser locates a local Chrome, Chromium or Edge executable and returns
// "" when there is none. FW_CHROME overrides discovery, then CHROME_BIN (the
// name Playwright-style tooling uses), then PATH, the Playwright cache and the
// usual install locations. fw soak and the managed browsers share this lookup.
func FindBrowser() string {
	for _, env := range []string{"FW_CHROME", "CHROME_BIN"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p
			}
		}
	}

	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "chrome", "msedge"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}

	if p := findInPlaywrightCache(); p != "" {
		return p
	}

	var candidates []string
	switch runtime.GOOS {
	case "windows":
		candidates = []string{
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		}
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
	default:
		candidates = []string{
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/google-chrome",
			"/usr/bin/microsoft-edge",
		}
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// findInPlaywrightCache looks for a browser Playwright downloaded, newest first.
func findInPlaywrightCache() string {
	var roots []string
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		roots = append(roots, filepath.Join(la, "ms-playwright"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots,
			filepath.Join(home, ".cache", "ms-playwright"),
			filepath.Join(home, "Library", "Caches", "ms-playwright"),
		)
	}
	patterns := []string{
		filepath.Join("chromium-*", "chrome-*", "chrome.exe"),
		filepath.Join("chromium-*", "chrome-*", "chrome"),
		filepath.Join("chromium-*", "chrome-mac*", "Chromium.app", "Contents", "MacOS", "Chromium"),
		filepath.Join("chromium_headless_shell-*", "chrome-headless-shell-*", "chrome-headless-shell.exe"),
		filepath.Join("chromium_headless_shell-*", "chrome-headless-shell-*", "chrome-headless-shell"),
	}
	for _, root := range roots {
		for _, pattern := range patterns {
			matches, _ := filepath.Glob(filepath.Join(root, pattern))
			sort.Sort(sort.Reverse(sort.StringSlice(matches)))
			for _, m := range matches {
				if info, err := os.Stat(m); err == nil && !info.IsDir() {
					return m
				}
			}
		}
	}
	return ""
}
