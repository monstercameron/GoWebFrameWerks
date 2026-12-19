//go:build !production

package app

// xssBlockedSinksPanic reports whether h drops blocked HTML sinks by panicking
// (dev builds) rather than silently replacing them (production builds).
const xssBlockedSinksPanic = true
