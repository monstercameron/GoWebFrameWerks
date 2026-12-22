//go:build fwdev

package devhook

import (
	"runtime"
	"time"
)

// taskCreate and taskRun are installed by devtools at init under js/wasm. They are nil on
// native builds and in tests, where a task just runs its function. They are written once,
// before the app starts.
var (
	taskCreate func(kind, name string) any
	taskRun    func(handle any, fn func())
)

// SetTaskRunner installs the functions tasks use. create runs where work is scheduled and
// returns a handle for the task (it may return nil to skip wrapping); run runs fn inside
// the handle's task and must call fn exactly once, before it returns. Passing nil for both
// restores the direct call.
func SetTaskRunner(create func(kind, name string) any, run func(handle any, fn func())) {
	taskCreate = create
	taskRun = run
}

// taskPanicStack is the stack of the innermost task that panicked, until
// TakeTaskPanicStack reads it. Js/wasm runs one goroutine at a time.
var taskPanicStack []byte

// Task is work created where it is scheduled, such as a timer or an RPC request, and run
// when it fires, so the browser's async stack shows the code that scheduled it. A nil
// *Task runs its function directly.
type Task struct {
	handle any
}

// Schedule creates a task for work that is about to be scheduled. It returns nil when no
// runner is installed.
func Schedule(kind, name string) *Task {
	if taskCreate == nil {
		return nil
	}
	return &Task{handle: taskCreate(kind, name)}
}

// Run runs fn as the task's work and returns when fn does. A panic or Goexit inside fn
// behaves as it would without the task: see runTask.
func (t *Task) Run(fn func()) {
	if t == nil || taskRun == nil {
		fn()
		return
	}
	runTask(t.handle, fn)
}

// RunTask creates a task and runs fn in it at once.
func RunTask(kind, name string, fn func()) {
	Schedule(kind, name).Run(fn)
}

// AfterFunc is time.AfterFunc whose callback runs as a task created when the timer is set.
func AfterFunc(d time.Duration, kind, name string, fn func()) *time.Timer {
	t := Schedule(kind, name)
	if t == nil {
		return time.AfterFunc(d, fn)
	}
	return time.AfterFunc(d, func() { t.Run(fn) })
}

// runTask runs fn through the task runner. The runner calls fn from JavaScript, so fn has
// its own goroutine and a panic there would end the program instead of reaching the
// caller's recover. runTask therefore recovers it and raises the same value again on the
// caller's goroutine. A Goexit inside fn is repeated the same way.
func runTask(handle any, fn func()) {
	var ran, done bool
	var value any
	taskRun(handle, func() {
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

// TakeTaskPanicStack returns the stack of the panic a task last raised again, and
// forgets it. It is nil when the current panic did not cross a task.
func TakeTaskPanicStack() []byte {
	s := taskPanicStack
	taskPanicStack = nil
	return s
}

// TasksEnabled reports whether a task runner is installed. Callers use it to skip building
// the closure they pass to a task, so a build without a runner allocates nothing extra.
func TasksEnabled() bool {
	return taskCreate != nil
}
