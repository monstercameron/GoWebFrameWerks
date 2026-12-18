// Package tw provides GoWebFrameWerks's zero-dependency, strict-CSP
// Tailwind-esque utility CSS system built directly on top of package css.
//
// It offers two ergonomic styles that compile down to deterministic,
// content-hashed @layer CSS rules with zero runtime style-attribute injection:
//
//  1. Compile-checked Go utility rules via [Use], [When], and typed helpers
//     such as [Flex], [ItemsCenter], [P4], [BgBlue600], [Hover], and [Md].
//  2. A pure-Go Tailwind utility class parser via [Parse], [Class], and
//     [ClassWhen] supporting stacked responsive and state variants
//     (e.g. "dark:md:hover:bg-blue-600/80").
//
// Package tw uses only the Go standard library with zero reflection, fmt,
// regexp, or net/http imports so it compiles cleanly and compactly for both
// native and js/wasm targets.
package tw
