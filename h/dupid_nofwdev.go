//go:build !fwdev

package h

// warnDuplicateIDs is a no-op without -tags fwdev, so production builds pay nothing.
func warnDuplicateIDs(string, []Item) {}
