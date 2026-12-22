//go:build js && wasm

package rpc

import (
	"context"
	"encoding/json"
	"io"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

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
	devhook.AssertNotInEventDispatch(ctx, "rpc.uploadTransport")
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
		if hdrs := applyOutgoingFWHeaders(nil, ctx); hdrs != nil {
			opts["headers"] = hdrs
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
		tr := transportResponse{
			StatusCode: status,
			Build:      readFetchHeader(resp, HeaderFWBuild),
			ReloadMax:  readFetchHeader(resp, HeaderFWReloadMax),
			Revalidate: readFetchHeader(resp, HeaderRevalidateTags),
			Body:       body,
		}
		inspectTransportResponse(ctx, tr)
		if tr.StatusCode < 200 || tr.StatusCode >= 300 {
			return decodeHTTPError(tr.StatusCode, tr.Body)
		}
		if outPtr != nil && len(tr.Body) > 0 {
			return json.Unmarshal(tr.Body, outPtr)
		}
		return nil
	}

	xhr := js.Global().Get("XMLHttpRequest").New()
	xhr.Call("open", "POST", path, true)
	xhr.Set("withCredentials", true)
	xhr.Set("responseType", "arraybuffer")
	if cb := clientBuildFromContext(ctx); cb != "" {
		xhr.Call("setRequestHeader", HeaderFWBuild, cb)
	}
	if cid := readCorrelationID(); cid != "" {
		xhr.Call("setRequestHeader", HeaderFWCorrelationID, cid)
	}

	type xhrResult struct {
		status     int
		build      string
		reloadMax  string
		revalidate string
		body       []byte
		err        error
	}
	ch := make(chan xhrResult, 1)
	// The task is made where the request is sent. The progress callback and the
	// completion run in it, so their async stacks show the upload.
	var task *devhook.Task
	if devhook.Enabled && devhook.TasksEnabled() {
		task = devhook.Schedule("rpc", "upload")
	}

	onProg := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Get("lengthComputable").Bool() {
			loaded := int64(args[0].Get("loaded").Float())
			total := int64(args[0].Get("total").Float())
			task.Run(func() { onProgress(loaded, total) })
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
		res := xhrResult{
			status:     status,
			build:      readXHRHeader(xhr, HeaderFWBuild),
			reloadMax:  readXHRHeader(xhr, HeaderFWReloadMax),
			revalidate: readXHRHeader(xhr, HeaderRevalidateTags),
			body:       body,
		}
		task.Run(func() {
			select {
			case ch <- res:
			default:
			}
		})
		return nil
	})
	onError := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		task.Run(func() {
			select {
			case ch <- xhrResult{err: errcode.New(errcode.RPCInternal, "upload network error", nil)}:
			default:
			}
		})
		return nil
	})
	onAbort := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		task.Run(func() {
			select {
			case ch <- xhrResult{err: errcode.New(errcode.RPCInternal, "upload aborted", nil)}:
			default:
			}
		})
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
		tr := transportResponse{
			StatusCode: res.status,
			Build:      res.build,
			ReloadMax:  res.reloadMax,
			Revalidate: res.revalidate,
			Body:       res.body,
		}
		inspectTransportResponse(ctx, tr)
		if tr.StatusCode < 200 || tr.StatusCode >= 300 {
			return decodeHTTPError(tr.StatusCode, tr.Body)
		}
		if outPtr != nil && len(tr.Body) > 0 {
			return json.Unmarshal(tr.Body, outPtr)
		}
		return nil
	}
}
