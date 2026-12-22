//go:build !fwdev

package devhook

import "time"

// Task is a stub without -tags fwdev. Its methods run the function directly.
type Task struct{}

// Schedule returns nil without -tags fwdev: there is no task to create.
func Schedule(kind, name string) *Task { return nil }

// Run calls fn directly.
func (t *Task) Run(fn func()) { fn() }

// RunTask runs fn directly. Under -tags fwdev it runs fn as a console.createTask task,
// so DevTools async stack traces show the event or effect that scheduled the work.
// Without the tag it inlines to a call of fn and adds nothing to the binary.
func RunTask(kind, name string, fn func()) {
	fn()
}

// AfterFunc is time.AfterFunc without -tags fwdev.
func AfterFunc(d time.Duration, kind, name string, fn func()) *time.Timer {
	return time.AfterFunc(d, fn)
}

// SetTaskRunner is a no-op without -tags fwdev; devtools installs the runner only there.
func SetTaskRunner(_ func(kind, name string) any, _ func(handle any, fn func())) {}

// TasksEnabled reports whether tasks wrap their functions. Without -tags fwdev it is a
// constant false, so a caller's closure is dropped from the build.
func TasksEnabled() bool {
	return false
}

// TakeTaskPanicStack is always nil without -tags fwdev.
func TakeTaskPanicStack() []byte { return nil }
