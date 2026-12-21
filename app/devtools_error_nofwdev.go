//go:build !fwdev

package app

// recordDevtoolsError is a no-op outside -tags fwdev builds.
func recordDevtoolsError(error) {}
