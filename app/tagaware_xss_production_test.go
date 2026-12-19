//go:build production

package app

// xssBlockedSinksPanic is false in production: h.Elem, h.Attr, h.Data and
// h.Aria drop blocked tags and attributes without panicking (see h/elements.go
// and h/attrs.go).
const xssBlockedSinksPanic = false
