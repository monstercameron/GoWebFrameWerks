//go:build !fwdev

package rx

type compDevMeta struct{}

func (m *compDevMeta) getDevKey() string  { return "" }
func (m *compDevMeta) setDevKey(_ string) {}
