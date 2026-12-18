//go:build fwdev

package rx

type compDevMeta struct {
	devKey string
}

func (m *compDevMeta) getDevKey() string  { return m.devKey }
func (m *compDevMeta) setDevKey(k string) { m.devKey = k }
