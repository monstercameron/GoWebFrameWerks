//go:build !fwdev

package rx

// registerAutoName is a no-op without the fwdev tag. The constructors call it
// only under devhook.Enabled, which is a false constant here, so no call is
// compiled into a release build.
func (s *Signal[T]) registerAutoName(int) {}
