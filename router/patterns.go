package router

// Patterns returns the registered route patterns, joined with their Prefix, in
// registration order. A build step uses it to list the pages an application
// serves: a pattern with no "{name}" wildcard other than "{$}" is one path.
func (m *Mux) Patterns() []string {
	if m == nil || m.root == nil {
		return nil
	}
	out := make([]string, 0, len(m.root.routes))
	for _, r := range m.root.routes {
		out = append(out, r.pattern.raw)
	}
	return out
}
