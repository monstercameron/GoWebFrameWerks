//go:build windows

package cdp

// runningAsRoot is always false on Windows.
func runningAsRoot() bool { return false }
