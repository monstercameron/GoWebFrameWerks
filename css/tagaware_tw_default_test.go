//go:build !production

package css_test

// twLenientClassParsing is false in dev builds, where tw.Class panics on
// malformed utility tokens (css/tw compileClassSheet).
const twLenientClassParsing = false
