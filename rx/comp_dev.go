//go:build !fwdev

package rx

type compDevMeta struct{}

func compDevKey(_ *compNode) string { return "" }
func resetCompDev(_ *compNode)      {}

// recordCompRun is a no-op without the fwdev tag.
func recordCompRun(_ *compNode, _, _ float64) {}

// setMemoDevPeek and forgetMemoDev are no-ops without the fwdev tag.
func setMemoDevPeek(_ *memoCore, _ func() any) {}
func forgetMemoDev(_ *memoCore)                {}
