//go:build production

package css

// isProduction gates development-only checks in this package. With -tags
// production the collision comparison is compiled out, so first-seen-wins
// dedupe costs no extra code or time.
const isProduction = true
