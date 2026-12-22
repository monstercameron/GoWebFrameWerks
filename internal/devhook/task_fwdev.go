//go:build fwdev

package devhook

// taskRunner is installed by devtools at init under js/wasm. It is nil on native builds
// and in tests, where RunTask just calls fn. It is written once, before the app starts.
var taskRunner func(kind, name string, fn func())

// SetTaskRunner installs the function RunTask uses to create a console.createTask task.
// devtools calls it from init; a nil runner restores the direct call.
func SetTaskRunner(r func(kind, name string, fn func())) {
	taskRunner = r
}

// RunTask runs fn through the installed task runner, or directly when none is installed.
// The runner must run fn exactly once, before it returns.
func RunTask(kind, name string, fn func()) {
	if r := taskRunner; r != nil {
		r(kind, name, fn)
		return
	}
	fn()
}

// TasksEnabled reports whether a task runner is installed. Callers use it to skip building
// the closure they pass to RunTask, so a build without a runner allocates nothing extra.
func TasksEnabled() bool {
	return taskRunner != nil
}
