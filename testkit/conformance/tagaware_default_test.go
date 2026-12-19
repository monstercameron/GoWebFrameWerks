//go:build !production

package conformance_test

// conformanceProductionBuild is false in dev builds, where the dev guards panic.
const conformanceProductionBuild = false
