// Package css implements GoWebFrameWerks's compile-checked typed CSS system
// with a 7-layer cascade ladder, deterministic 64-bit FNV-1a rule hashing,
// collision-free sheet merging, strict-CSP reactive CSS custom properties,
// and a per-request deduplicating SSR stylesheet sink.
//
// Write a sheet as the CSS it produces with Decls, which takes a declaration
// list, checks every property name against a table and every value against the
// injection rules, and panics with a FW-* code on a mistake:
//
//	var card = css.Style(css.Decls("display: grid; gap: var(--s3)"), css.Hover(css.Decls("opacity: .8")))
//
// It uses only the Go standard library with zero reflection, fmt, regexp,
// or net/http imports so it stays minimal in both native and js/wasm builds.
package css

// LayerPrelude declares the canonical 7-layer CSS cascade order—including all
// pre-declared fw-when and fw-when-state priority sublayers (p0..p7) in
// ascending order—emitted at the top of every <style data-fw-css> block so
// runtime insertRule calls never lock sublayers in reverse cascade order.
const LayerPrelude = "@layer fw-reset, fw-tokens, fw-base, fw-base-state, " +
	"fw-when, fw-when.p0, fw-when.p1, fw-when.p2, fw-when.p3, fw-when.p4, fw-when.p5, fw-when.p6, fw-when.p7, " +
	"fw-when-state, fw-when-state.p0, fw-when-state.p1, fw-when-state.p2, fw-when-state.p3, fw-when-state.p4, fw-when-state.p5, fw-when-state.p6, fw-when-state.p7, " +
	"fw-disabled;"

// Layer identifies one of the 7 canonical CSS cascade layers.
type Layer uint8

const (
	// LayerReset is the lowest-precedence layer for element resets.
	LayerReset Layer = iota
	// LayerTokens holds root and theme CSS custom property definitions.
	LayerTokens
	// LayerBase holds static css.Style declarations.
	LayerBase
	// LayerBaseState holds pseudo-class, pseudo-element, media, and container variants of static styles.
	LayerBaseState
	// LayerWhen holds reactive css.When declarations.
	LayerWhen
	// LayerWhenState holds pseudo-state variants nested inside css.When.
	LayerWhenState
	// LayerDisabled is the highest-precedence layer for :disabled states.
	LayerDisabled
)

// String returns the canonical CSS @layer name for l, or "" if l is out of range.
func (l Layer) String() string {
	switch l {
	case LayerReset:
		return "fw-reset"
	case LayerTokens:
		return "fw-tokens"
	case LayerBase:
		return "fw-base"
	case LayerBaseState:
		return "fw-base-state"
	case LayerWhen:
		return "fw-when"
	case LayerWhenState:
		return "fw-when-state"
	case LayerDisabled:
		return "fw-disabled"
	default:
		return ""
	}
}
