//go:build production

package conformance_test

// conformanceProductionBuild is true under -tags production, where dev-only
// guards (duplicate keys, memo writes, blocked sinks) are compiled out.
const conformanceProductionBuild = true
