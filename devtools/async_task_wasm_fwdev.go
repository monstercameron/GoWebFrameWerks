//go:build fwdev && js && wasm

package devtools

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// asyncStacksOff is the page flag window.__FW_ASYNC_STACKS. Setting it to false before
// the app starts turns the wrapping off, so a test can show that the async stack
// depends on the hook. Any other value, or none, keeps it on.
const asyncStacksOff = "__FW_ASYNC_STACKS"

func init() {
	devhook.SetTaskRunner(runAsyncTask)
}

// runAsyncTask runs fn inside a console.createTask task labelled kind:name. The task
// records the stack where it is created, so work that fn schedules (timers, promises,
// later effects) shows that stack as its async parent in DevTools. Chrome has
// createTask; where it is missing, or the page turned the hook off, fn runs directly.
func runAsyncTask(kind, name string, fn func()) {
	global := js.Global()
	if v := global.Get(asyncStacksOff); v.Type() == js.TypeBoolean && !v.Bool() {
		fn()
		return
	}
	console := global.Get("console")
	if !isJSObject(console) || console.Get("createTask").Type() != js.TypeFunction {
		fn()
		return
	}
	label := kind
	if name != "" {
		label = kind + ":" + name
	}
	task := console.Call("createTask", label)
	// task.run calls f before it returns, which the browser test (async-stacks.e2e) checks:
	// the effect's task appears under the event's task. The Chrome page does not state
	// that run is synchronous, so do not depend on it without that test. The Func is
	// released after run returns, so it cannot be called after it is released.
	f := js.FuncOf(func(js.Value, []js.Value) any {
		fn()
		return nil
	})
	defer f.Release()
	task.Call("run", f)
}
