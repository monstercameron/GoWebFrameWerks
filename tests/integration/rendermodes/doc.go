// Package rendermodes contains server-side integration tests for
// GoWebFrameWerks render modes, CSP nonce enforcement, client and server
// islands, IslandRegistry lookup semantics, the Auto mode HTTP endpoint, and
// route-table static prerendering / PPR / ISR output.
//
// Scope limits (browser-only behavior that cannot be verified natively):
//   - Executing loader.<hash>.js and wasm_exec.<hash>.js to boot app.wasm
//   - Setting window.__FW_WASM_READY__ and verifying live Auto-to-Wasm handoff
//   - Partial island hydration triggers (IntersectionObserver for "visible",
//     requestIdleCallback for "idle", pointerdown/focusin/keydown for
//     "interaction") in a real DOM
//   - Browser Trusted Types enforcement when AutoBridgeScript (__FW_TT__),
//     ServerIslandScript (__fwTT), and fwTrustedHTMLPolicy all run on the same
//     document and attempt to create the "fw" policy name
//   - Real CSP securitypolicyviolation events and MutationObserver-driven
//     pre-Wasm streaming Suspense swaps
//   - Running cmd/fw/internal/builder.Export and WritePPRExport directly (they
//     live in the separate cmd/fw module behind internal/)
package rendermodes
