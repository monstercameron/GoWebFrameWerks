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

// asyncConsole caches the console object that createTask is read from. It is looked up
// once, on the first task, so each later task does not repeat the lookup.
var (
	asyncConsole        js.Value
	asyncConsoleChecked bool
	asyncConsoleOK      bool
)

func init() {
	devhook.SetTaskRunner(createAsyncTask, runAsyncTask)
}

// createAsyncTask creates a console.createTask task labelled kind:name where work is
// scheduled. The task records the stack of that call, so the work it runs (a timer, an RPC
// completion, a later effect) shows that stack as its async parent in DevTools. It returns
// nil, which runs the work unwrapped, when Chrome has no createTask or the page turned the
// hook off.
func createAsyncTask(kind, name string) any {
	if v := js.Global().Get(asyncStacksOff); v.Type() == js.TypeBoolean && !v.Bool() {
		return nil
	}
	if !asyncConsoleChecked {
		asyncConsoleChecked = true
		c := js.Global().Get("console")
		asyncConsoleOK = isJSObject(c) && c.Get("createTask").Type() == js.TypeFunction
		if asyncConsoleOK {
			asyncConsole = c
		}
	}
	if !asyncConsoleOK {
		return nil
	}
	label := kind
	if name != "" {
		label = kind + ":" + name
	}
	return asyncConsole.Call("createTask", label)
}

// runAsyncTask runs fn inside the task that createAsyncTask made. Without a task it calls
// fn directly.
func runAsyncTask(handle any, fn func()) {
	task, ok := handle.(js.Value)
	if !ok {
		fn()
		return
	}
	// task.run calls f before it returns, which the browser tests check: the timer and
	// effect tasks appear under the scheduling task. The Chrome page does not state that
	// run is synchronous, so do not depend on it without those tests. The Func is released
	// after run returns, so it cannot be called after it is released.
	f := js.FuncOf(func(js.Value, []js.Value) any {
		fn()
		return nil
	})
	defer f.Release()
	task.Call("run", f)
}
