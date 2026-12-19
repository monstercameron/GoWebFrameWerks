//go:build !fwdev

package rx

type compDevMeta struct{}

func compDevKey(_ *compNode) string       { return "" }
func setCompDevKey(_ *compNode, _ string) {}
