//go:build production

package css_test

// twLenientClassParsing reports whether tw.Class drops unparsable utility
// tokens instead of panicking: production builds use the lenient parser
// (css/tw parseLenient), dev builds panic on the first malformed token.
const twLenientClassParsing = true
