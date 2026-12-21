//go:build !windows

package cdp

import "os"

// runningAsRoot reports whether the process is root, where Chromium refuses to
// start its sandbox.
func runningAsRoot() bool { return os.Geteuid() == 0 }
