//go:build js && wasm

package rpc

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func awaitPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch(ctx, "rpc.awaitPromise")
	type result struct {
		val js.Value
		err error
	}
	ch := make(chan result, 1)
	// The task is made here, where the request is sent, and runs when the browser settles
	// the promise. Only the non-blocking send below runs in it: the wait is outside.
	var task *devhook.Task
	if devhook.Enabled && devhook.TasksEnabled() {
		task = devhook.Schedule("rpc", "awaitPromise")
	}

	var onFulfill, onReject js.Func
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			onFulfill.Release()
			onReject.Release()
		})
	}
	onFulfill = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer release()
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		task.Run(func() {
			select {
			case ch <- result{val: v}:
			default:
			}
		})
		return nil
	})
	onReject = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer release()
		msg := "js promise rejected"
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			msg = rejectionMessage(args[0])
		}
		task.Run(func() {
			select {
			case ch <- result{err: errcode.New(errcode.RPCInternal, msg, nil)}:
			default:
			}
		})
		return nil
	})

	p.Call("then", onFulfill, onReject)

	select {
	case <-ctx.Done():
		return js.Undefined(), ctx.Err()
	case res := <-ch:
		return res.val, res.err
	}
}

// rejectionMessage describes a promise rejection. A replaced fetch can reject
// with any value: a string has no properties to read, and an object need not
// have a message or a toString.
func rejectionMessage(reason js.Value) (msg string) {
	if t := reason.Type(); t == js.TypeObject || t == js.TypeFunction {
		if m := reason.Get("message"); m.Type() == js.TypeString {
			return m.String()
		}
	}
	defer func() {
		if recover() != nil {
			msg = "js promise rejected"
		}
	}()
	return js.Global().Get("String").Invoke(reason).String()
}

func readResponseBytes(ctx context.Context, resp js.Value) ([]byte, error) {
	bufVal, err := awaitPromise(ctx, resp.Call("arrayBuffer"))
	if err != nil {
		return nil, err
	}
	u8 := js.Global().Get("Uint8Array").New(bufVal)
	n := u8.Get("byteLength").Int()
	out := make([]byte, n)
	if n > 0 {
		js.CopyBytesToGo(out, u8)
	}
	return out, nil
}

func decodeHTTPError(status int, body []byte) error {
	var se StatusError
	if len(body) > 0 && json.Unmarshal(body, &se) == nil && (se.Code != "" || se.Message != "") {
		if se.Status == 0 {
			se.Status = status
		}
		return &se
	}
	code := string(errcode.RPCInternal)
	switch status {
	case 400:
		code = string(errcode.RPCBadRequest)
	case 403:
		code = string(errcode.RPCCSRF)
	case 413:
		code = string(errcode.RPCTooLarge)
	case 504:
		code = string(errcode.RPCTimeout)
	}
	return &StatusError{
		Status:  status,
		Code:    code,
		Message: "rpc request failed",
	}
}

func readFetchHeader(resp js.Value, name string) string {
	hdrs := resp.Get("headers")
	if hdrs.IsUndefined() || hdrs.IsNull() {
		return ""
	}
	getFn := hdrs.Get("get")
	if getFn.Type() != js.TypeFunction {
		return ""
	}
	v := hdrs.Call("get", name)
	if v.IsUndefined() || v.IsNull() || v.Type() != js.TypeString {
		return ""
	}
	return v.String()
}

func readXHRHeader(xhr js.Value, name string) string {
	getFn := xhr.Get("getResponseHeader")
	if getFn.Type() != js.TypeFunction {
		return ""
	}
	v := xhr.Call("getResponseHeader", name)
	if v.IsUndefined() || v.IsNull() || v.Type() != js.TypeString {
		return ""
	}
	return v.String()
}

var (
	corrIDMu      sync.Mutex
	corrIDCached  string
	corrIDChecked bool
)

func readCorrelationID() string {
	corrIDMu.Lock()
	if corrIDChecked {
		id := corrIDCached
		corrIDMu.Unlock()
		return id
	}
	corrIDMu.Unlock()

	var id string
	docComplete := false
	func() {
		defer func() { _ = recover() }()
		doc := js.Global().Get("document")
		if doc.IsUndefined() || doc.IsNull() {
			return
		}
		if rs := doc.Get("readyState"); rs.Type() == js.TypeString && rs.String() == "complete" {
			docComplete = true
		}
		el := doc.Call("querySelector", `meta[name="fw-request-id"]`)
		if el.IsUndefined() || el.IsNull() {
			return
		}
		c := el.Get("content")
		if c.Type() == js.TypeString {
			id = strings.TrimSpace(c.String())
		}
	}()

	if id != "" || docComplete {
		corrIDMu.Lock()
		corrIDCached = id
		corrIDChecked = true
		corrIDMu.Unlock()
	}
	return id
}

func applyOutgoingFWHeaders(hdrs map[string]any, ctx context.Context) map[string]any {
	if cb := clientBuildFromContext(ctx); cb != "" {
		if hdrs == nil {
			hdrs = make(map[string]any, 2)
		}
		hdrs[HeaderFWBuild] = cb
	}
	if cid := readCorrelationID(); cid != "" {
		if hdrs == nil {
			hdrs = make(map[string]any, 1)
		}
		hdrs[HeaderFWCorrelationID] = cid
	}
	return hdrs
}

func readFetchHeaders(resp js.Value) map[string]string {
	hdrs := resp.Get("headers")
	if hdrs.IsUndefined() || hdrs.IsNull() {
		return nil
	}
	forEachFn := hdrs.Get("forEach")
	if forEachFn.Type() != js.TypeFunction {
		out := make(map[string]string, 2)
		if b := readFetchHeader(resp, HeaderFWBuild); b != "" {
			out[HeaderFWBuild] = b
		}
		if rm := readFetchHeader(resp, HeaderFWReloadMax); rm != "" {
			out[HeaderFWReloadMax] = rm
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	out := make(map[string]string)
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 && args[0].Type() == js.TypeString && args[1].Type() == js.TypeString {
			out[args[1].String()] = args[0].String()
		}
		return nil
	})
	defer cb.Release()
	hdrs.Call("forEach", cb)
	if len(out) == 0 {
		return nil
	}
	return out
}

func stringMapToAnyMap(in map[string]string) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if k != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func applyOutgoingFWHeadersString(hdrs map[string]string, ctx context.Context) map[string]string {
	if cb := clientBuildFromContext(ctx); cb != "" {
		if hdrs == nil {
			hdrs = make(map[string]string, 2)
		}
		hdrs[HeaderFWBuild] = cb
	}
	if cid := readCorrelationID(); cid != "" {
		if hdrs == nil {
			hdrs = make(map[string]string, 1)
		}
		hdrs[HeaderFWCorrelationID] = cid
	}
	return hdrs
}

func syncRevalidateHeader(context.Context, []string) {}

func readSSRRevalidateTags(context.Context) []string { return nil }
