//go:build !fwdev

package devhook

// RunTask runs fn directly. Under -tags fwdev it runs fn as a console.createTask task,
// so DevTools async stack traces show the event or effect that scheduled the work.
// Without the tag it inlines to a call of fn and adds nothing to the binary.
func RunTask(kind, name string, fn func()) {
	fn()
}

// SetTaskRunner is a no-op without -tags fwdev; devtools installs the runner only there.
func SetTaskRunner(_ func(kind, name string, fn func())) {}

// TasksEnabled reports whether RunTask wraps its function in a task. Without -tags fwdev
// it is a constant false, so a caller's closure is dropped from the build.
func TasksEnabled() bool {
	return false
}

// TakeTaskPanicStack is always nil without -tags fwdev.
func TakeTaskPanicStack() []byte { return nil }
