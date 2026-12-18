//go:build !fwdev

package h

// SourceAnnotationsEnabled reports whether data-fw-src source annotations are
// emitted into rendered element trees (enabled with -tags fwdev).
const SourceAnnotationsEnabled = false

// SrcLoc returns nil in non-fwdev builds so production Wasm incurs zero runtime
// overhead and zero caller-inspection code size.
// (Named SrcLoc to avoid colliding with the existing HTML h.Src(url) attribute builder.)
func SrcLoc() Item { return nil }

// SrcSkip returns nil in non-fwdev builds so production Wasm incurs zero
// runtime overhead and zero caller-inspection code size.
func SrcSkip(skip int) Item { return nil }

// Annotate returns node unchanged in non-fwdev builds.
func Annotate(node Node) Node { return node }
