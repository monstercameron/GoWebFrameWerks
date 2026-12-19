//go:build fwdev

package rx

type compDevMeta struct {
	devKey string
}

func compDevKey(c *compNode) string       { return c.devMeta.devKey }
func setCompDevKey(c *compNode, k string) { c.devMeta.devKey = k }
