//go:build production || fwdev

package app

// warnDevChecks is false in production and fw dev builds, which expect the
// development checks.
const warnDevChecks = false
