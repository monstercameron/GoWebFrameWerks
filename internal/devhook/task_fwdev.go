//go:build fwdev

package devhook

import "runtime"

// taskRunner is installed by devtools at init under js/wasm. It is nil on native builds
// and in tests, where RunTask just calls fn. It is written once, before the app starts.
var taskRunner func(kind, name string, fn func())

// SetTaskRunner installs the function RunTask uses to create a console.createTask task.
// devtools calls it from init; a nil runner restores the direct call.
func SetTaskRunner(r func(kind, name string, fn func())) {
	taskRunner = r
}

// taskPanicStack is the stack of the innermost task that panicked, until
// TakeTaskPanicStack reads it. Js/wasm runs one goroutine at a time.
var taskPanicStack []byte

// RunTask runs fn through the installed task runner, or directly when none is installed.
// The runner must run fn exactly once, before it returns.
//
// The runner calls fn from JavaScript, so fn has its own goroutine and a panic there
// would end the program instead of reaching the caller's recover. RunTask therefore
// recovers it and raises the same value again on the caller's goroutine.
func RunTask(kind, name string, fn func()) {
	r := taskRunner
	if r == nil {
		fn()
		return
	}
	var ran, done bool
	var value any
	r(kind, name, func() {
		ran = true
		defer func() {
			if done {
				return
			}
			if value = recover(); value != nil && taskPanicStack == nil {
				buf := make([]byte, 4096)
				taskPanicStack = buf[:runtime.Stack(buf, false)]
			}
		}()
		fn()
		done = true
	})
	switch {
	case done:
	case !ran:
		fn()
	case value == nil:
		runtime.Goexit() // fn left through Goexit, not a panic
	default:
		panic(value)
	}
}

// TakeTaskPanicStack returns the stack of the panic RunTask last raised again, and
// forgets it. It is nil when the current panic did not cross a task.
func TakeTaskPanicStack() []byte {
	s := taskPanicStack
	taskPanicStack = nil
	return s
}

// TasksEnabled reports whether a task runner is installed. Callers use it to skip building
// the closure they pass to RunTask, so a build without a runner allocates nothing extra.
func TasksEnabled() bool {
	return taskRunner != nil
}
