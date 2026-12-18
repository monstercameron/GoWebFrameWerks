//go:build !js || !wasm

package app

// TrustedTypesPolicyName is the W3C Trusted Types policy name created by the
// framework for internal template.innerHTML mounts.
const TrustedTypesPolicyName = "fw"
