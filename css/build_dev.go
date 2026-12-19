//go:build !production

package css

// isProduction gates development-only checks in this package. In dev builds a
// class-name hash hit with different CSS text is reported as a coded error; the
// comparison is compiled out of -tags production builds.
const isProduction = false
