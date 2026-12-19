// Package racedetect reports whether the binary was built with the Go race
// detector.
//
// It exists for tests only: the race detector changes escape analysis and
// instruments memory accesses, so testing.AllocsPerRun counts under -race are
// not comparable to production builds and allocation-ceiling assertions must
// skip when Enabled is true. Production code must not import this package.
package racedetect
