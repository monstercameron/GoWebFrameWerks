//go:build js && wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"strings"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func awaitPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch("rpc.awaitPromise")
	type result struct {
		val js.Value
		err error
	}
	ch := make(chan result, 1)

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
		select {
		case ch <- result{val: v}:
		default:
		}
		return nil
	})
	onReject = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer release()
		msg := "js promise rejected"
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			if m := args[0].Get("message"); m.Type() == js.TypeString {
				msg = m.String()
			} else {
				msg = args[0].Call("toString").String()
			}
		}
		select {
		case ch <- result{err: errcode.New(errcode.RPCInternal, msg, nil)}:
		default:
		}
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

func callTransport(ctx context.Context, m *procMeta, rawIn []byte, outPtr any) error {
	endpoint := "/_fw/rpc/" + m.name
	method := "POST"

	ac := js.Global().Get("AbortController").New()
	stop := context.AfterFunc(ctx, func() {
		ac.Call("abort")
	})
	defer stop()

	opts := map[string]any{
		"signal":      ac.Get("signal"),
		"credentials": "same-origin",
	}

	if m.kind == KindQuery && m.allowGET {
		q := "in=" + url.QueryEscape(string(rawIn))
		if len(q) <= m.maxGETBytes {
			method = "GET"
			endpoint += "?" + q
		}
	}

	opts["method"] = method
	if method == "POST" {
		opts["headers"] = map[string]any{
			"Content-Type": "application/json",
		}
		opts["body"] = string(rawIn)
	}

	if devhook.Enabled {
		startMs := devhook.NowMs()
		defer func() {
			devhook.TraceSpan("RPC", "rpc."+m.name, "secondary-light", startMs, method)
		}()
	}

	resp, err := awaitPromise(ctx, js.Global().Call("fetch", endpoint, opts))
	if err != nil {
		return err
	}

	status := resp.Get("status").Int()
	body, err := readResponseBytes(ctx, resp)
	if err != nil {
		return err
	}

	if status < 200 || status >= 300 {
		return decodeHTTPError(status, body)
	}

	if outPtr == nil || len(body) == 0 {
		return nil
	}
	if err := m.codec.Unmarshal(body, outPtr); err != nil {
		return errcode.New(errcode.RPCBadRequest, "failed to decode rpc response", err)
	}
	return nil
}

func subscribeTransport(ctx context.Context, m *procMeta, rawIn []byte, onRawMsg func([]byte), onErr func(error)) {
	go func() {
		ac := js.Global().Get("AbortController").New()
		stop := context.AfterFunc(ctx, func() {
			ac.Call("abort")
		})
		defer stop()

		opts := map[string]any{
			"method":      "POST",
			"credentials": "same-origin",
			"signal":      ac.Get("signal"),
			"headers": map[string]any{
				"Content-Type": "application/json",
				"Accept":       "text/event-stream",
			},
			"body": string(rawIn),
		}

		resp, err := awaitPromise(ctx, js.Global().Call("fetch", "/_fw/rpc/"+m.name, opts))
		if err != nil {
			if ctx.Err() == nil && onErr != nil {
				onErr(err)
			}
			return
		}

		status := resp.Get("status").Int()
		if status < 200 || status >= 300 {
			body, _ := readResponseBytes(ctx, resp)
			if ctx.Err() == nil && onErr != nil {
				onErr(decodeHTTPError(status, body))
			}
			return
		}

		bodyStream := resp.Get("body")
		if bodyStream.IsUndefined() || bodyStream.IsNull() {
			if ctx.Err() == nil && onErr != nil {
				onErr(errcode.New(errcode.RPCInternal, "stream response body missing", nil))
			}
			return
		}

		reader := bodyStream.Call("getReader")
		defer func() {
			reader.Call("cancel")
		}()

		var buf bytes.Buffer
		var eventName string
		var dataLines []string

		flushFrame := func() bool {
			if len(dataLines) == 0 && eventName == "" {
				return false
			}
			payload := strings.Join(dataLines, "\n")
			ev := eventName
			eventName = ""
			dataLines = dataLines[:0]

			switch ev {
			case "", "data":
				if payload != "" && onRawMsg != nil {
					onRawMsg([]byte(payload))
				}
			case "error":
				if onErr != nil {
					onErr(decodeHTTPError(500, []byte(payload)))
				}
			case "end":
				return true
			}
			return false
		}

		for {
			chunkObj, err := awaitPromise(ctx, reader.Call("read"))
			if err != nil {
				if ctx.Err() == nil && onErr != nil {
					onErr(err)
				}
				return
			}
			if chunkObj.Get("done").Bool() {
				flushFrame()
				return
			}
			u8 := chunkObj.Get("value")
			n := u8.Get("byteLength").Int()
			if n > 0 {
				raw := make([]byte, n)
				js.CopyBytesToGo(raw, u8)
				buf.Write(raw)
			}

			for {
				line, err := buf.ReadString('\n')
				if err != nil {
					// Put partial line back into buffer.
					buf.Reset()
					buf.WriteString(line)
					break
				}
				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					if flushFrame() {
						return
					}
					continue
				}
				if strings.HasPrefix(line, ":") {
					continue
				}
				if after, ok := strings.CutPrefix(line, "event:"); ok {
					eventName = strings.TrimSpace(after)
				} else if after, ok := strings.CutPrefix(line, "data:"); ok {
					dataLines = append(dataLines, strings.TrimPrefix(after, " "))
				}
			}
		}
	}()
}

func buildFormData(fields map[string]string, files []MultipartFile) (js.Value, error) {
	fd := js.Global().Get("FormData").New()
	for k, v := range fields {
		fd.Call("append", k, v)
	}
	u8Ctor := js.Global().Get("Uint8Array")
	blobCtor := js.Global().Get("Blob")
	for _, f := range files {
		if blobAny, ok := f.JSBlob(); ok {
			if jv, isJS := blobAny.(js.Value); isJS && !jv.IsUndefined() && !jv.IsNull() {
				fd.Call("append", f.Field, jv, f.Filename)
				continue
			}
		}
		if f.Body == nil {
			continue
		}
		raw, err := io.ReadAll(f.Body)
		if err != nil {
			return js.Undefined(), err
		}
		u8 := u8Ctor.New(len(raw))
		if len(raw) > 0 {
			js.CopyBytesToJS(u8, raw)
		}
		ct := f.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		blob := blobCtor.New([]any{u8}, map[string]any{"type": ct})
		fd.Call("append", f.Field, blob, f.Filename)
	}
	return fd, nil
}

func uploadTransport(ctx context.Context, path string, fields map[string]string, files []MultipartFile, onProgress func(sent, total int64), outPtr any) error {
	devhook.AssertNotInEventDispatch("rpc.uploadTransport")
	fd, err := buildFormData(fields, files)
	if err != nil {
		return err
	}

	if devhook.Enabled {
		startMs := devhook.NowMs()
		defer func() {
			devhook.TraceSpan("RPC", "rpc."+path, "secondary-light", startMs, "POST")
		}()
	}

	if onProgress == nil {
		ac := js.Global().Get("AbortController").New()
		stop := context.AfterFunc(ctx, func() {
			ac.Call("abort")
		})
		defer stop()

		opts := map[string]any{
			"method":      "POST",
			"body":        fd,
			"signal":      ac.Get("signal"),
			"credentials": "same-origin",
		}
		resp, err := awaitPromise(ctx, js.Global().Call("fetch", path, opts))
		if err != nil {
			return err
		}
		status := resp.Get("status").Int()
		body, err := readResponseBytes(ctx, resp)
		if err != nil {
			return err
		}
		if status < 200 || status >= 300 {
			return decodeHTTPError(status, body)
		}
		if outPtr != nil && len(body) > 0 {
			return json.Unmarshal(body, outPtr)
		}
		return nil
	}

	xhr := js.Global().Get("XMLHttpRequest").New()
	xhr.Call("open", "POST", path, true)
	xhr.Set("withCredentials", true)
	xhr.Set("responseType", "arraybuffer")

	type xhrResult struct {
		status int
		body   []byte
		err    error
	}
	ch := make(chan xhrResult, 1)

	onProg := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Get("lengthComputable").Bool() {
			loaded := int64(args[0].Get("loaded").Float())
			total := int64(args[0].Get("total").Float())
			onProgress(loaded, total)
		}
		return nil
	})
	onLoad := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		status := xhr.Get("status").Int()
		var body []byte
		if resp := xhr.Get("response"); !resp.IsUndefined() && !resp.IsNull() {
			u8 := js.Global().Get("Uint8Array").New(resp)
			n := u8.Get("byteLength").Int()
			body = make([]byte, n)
			if n > 0 {
				js.CopyBytesToGo(body, u8)
			}
		}
		select {
		case ch <- xhrResult{status: status, body: body}:
		default:
		}
		return nil
	})
	onError := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		select {
		case ch <- xhrResult{err: errcode.New(errcode.RPCInternal, "upload network error", nil)}:
		default:
		}
		return nil
	})
	onAbort := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		select {
		case ch <- xhrResult{err: errcode.New(errcode.RPCInternal, "upload aborted", nil)}:
		default:
		}
		return nil
	})

	upload := xhr.Get("upload")
	hasUpload := !upload.IsUndefined() && !upload.IsNull()
	if hasUpload {
		upload.Call("addEventListener", "progress", onProg)
	}
	xhr.Call("addEventListener", "load", onLoad)
	xhr.Call("addEventListener", "error", onError)
	xhr.Call("addEventListener", "abort", onAbort)

	stop := context.AfterFunc(ctx, func() {
		xhr.Call("abort")
	})
	defer func() {
		stop()
		if hasUpload {
			upload.Call("removeEventListener", "progress", onProg)
		}
		xhr.Call("removeEventListener", "load", onLoad)
		xhr.Call("removeEventListener", "error", onError)
		xhr.Call("removeEventListener", "abort", onAbort)
		onProg.Release()
		onLoad.Release()
		onError.Release()
		onAbort.Release()
	}()

	xhr.Call("send", fd)

	select {
	case <-ctx.Done():
		if stop() {
			xhr.Call("abort")
		}
		return ctx.Err()
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if res.status < 200 || res.status >= 300 {
			return decodeHTTPError(res.status, res.body)
		}
		if outPtr != nil && len(res.body) > 0 {
			return json.Unmarshal(res.body, outPtr)
		}
		return nil
	}
}
