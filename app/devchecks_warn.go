//go:build !production && !fwdev

package app

// warnDevChecks is true in a server build without -tags=production, where
// development checks such as the widgets dev warnings stay on.
const warnDevChecks = true
