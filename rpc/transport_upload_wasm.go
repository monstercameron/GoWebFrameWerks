//go:build js && wasm

package rpc

import (
	"context"
	"encoding/json"
	"io"
	"strings"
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

func readXHRHeaders(xhr js.Value) map[string]string {
	fn := xhr.Get("getAllResponseHeaders")
	if fn.Type() == js.TypeFunction {
		v := xhr.Call("getAllResponseHeaders")
		if v.Type() == js.TypeString {
			raw := v.String()
			if raw != "" {
				out := make(map[string]string)
				for _, line := range strings.Split(raw, "\n") {
					line = strings.TrimRight(line, "\r")
					k, val, ok := strings.Cut(line, ":")
					if !ok {
						continue
					}
					k = strings.TrimSpace(k)
					if k != "" {
						out[k] = strings.TrimSpace(val)
					}
				}
				if len(out) > 0 {
					return out
				}
			}
		}
	}
	out := make(map[string]string, 3)
	if b := readXHRHeader(xhr, HeaderFWBuild); b != "" {
		out[HeaderFWBuild] = b
	}
	if rm := readXHRHeader(xhr, HeaderFWReloadMax); rm != "" {
		out[HeaderFWReloadMax] = rm
	}
	if rv := readXHRHeader(xhr, HeaderRevalidateTags); rv != "" {
		out[HeaderRevalidateTags] = rv
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func uploadTransport(ctx context.Context, procName, path string, fields map[string]string, files []MultipartFile, onProgress func(sent, total int64), outPtr any) error {
	devhook.AssertNotInEventDispatch(ctx, "rpc.uploadTransport")
	target, _ := resolveTargetURL(ctx, path)
	fd, err := buildFormData(fields, files)
	if err != nil {
		return err
	}

	if devhook.Enabled {
		startMs := devhook.NowMs()
		defer func() {
			devhook.TraceSpan("RPC", "rpc."+procName, "secondary-light", startMs, "POST")
		}()
	}

	var tr transportResponse
	interceptors := clientFromCtx(ctx).clientInterceptors()
	if len(interceptors) == 0 {
		if onProgress == nil {
			tr, err = uploadViaFetch(ctx, target, "POST", fd, applyOutgoingFWHeaders(nil, ctx))
			if err != nil {
				return err
			}
		} else {
			tr, err = uploadViaXHR(ctx, target, "POST", fd, applyOutgoingFWHeadersString(nil, ctx), onProgress)
			if err != nil {
				return err
			}
		}
	} else {
		creq := &ClientRequest{
			Procedure: procName,
			Kind:      procedureKindString(KindUpload),
			Method:    "POST",
			Headers:   applyOutgoingFWHeadersString(nil, ctx),
		}
		invoke := func(ictx context.Context, r *ClientRequest) (*ClientResponse, error) {
			reqMethod := r.Method
			if reqMethod == "" {
				reqMethod = "POST"
			}
			if onProgress == nil {
				return uploadViaFetchClientResponse(ictx, target, reqMethod, fd, stringMapToAnyMap(r.Headers))
			}
			return uploadViaXHRClientResponse(ictx, target, reqMethod, fd, r.Headers, onProgress)
		}
		cresp, err := runClientInterceptors(ctx, interceptors, creq, invoke)
		if err != nil {
			return err
		}
		if cresp == nil {
			return errcode.New(errcode.RPCInternal, "rpc interceptor returned nil response", nil)
		}
		tr = transportResponse{
			StatusCode: cresp.StatusCode,
			Build:      headerGetFold(cresp.Headers, HeaderFWBuild),
			ReloadMax:  headerGetFold(cresp.Headers, HeaderFWReloadMax),
			Revalidate: headerGetFold(cresp.Headers, HeaderRevalidateTags),
			Body:       cresp.Body,
		}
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

func uploadViaFetch(ctx context.Context, target, method string, fd js.Value, hdrs map[string]any) (transportResponse, error) {
	ac := js.Global().Get("AbortController").New()
	stop := context.AfterFunc(ctx, func() {
		ac.Call("abort")
	})
	defer stop()

	opts := map[string]any{
		"method":      method,
		"body":        fd,
		"signal":      ac.Get("signal"),
		"credentials": "same-origin",
	}
	if hdrs != nil {
		opts["headers"] = hdrs
	}
	resp, err := awaitPromise(ctx, js.Global().Call("fetch", target, opts))
	if err != nil {
		return transportResponse{}, err
	}
	status := resp.Get("status").Int()
	body, err := readResponseBytes(ctx, resp)
	if err != nil {
		return transportResponse{}, err
	}
	return transportResponse{
		StatusCode: status,
		Build:      readFetchHeader(resp, HeaderFWBuild),
		ReloadMax:  readFetchHeader(resp, HeaderFWReloadMax),
		Revalidate: readFetchHeader(resp, HeaderRevalidateTags),
		Body:       body,
	}, nil
}

func uploadViaFetchClientResponse(ctx context.Context, target, method string, fd js.Value, hdrs map[string]any) (*ClientResponse, error) {
	ac := js.Global().Get("AbortController").New()
	stop := context.AfterFunc(ctx, func() {
		ac.Call("abort")
	})
	defer stop()

	opts := map[string]any{
		"method":      method,
		"body":        fd,
		"signal":      ac.Get("signal"),
		"credentials": "same-origin",
	}
	if hdrs != nil {
		opts["headers"] = hdrs
	}
	resp, err := awaitPromise(ctx, js.Global().Call("fetch", target, opts))
	if err != nil {
		return nil, err
	}
	status := resp.Get("status").Int()
	body, err := readResponseBytes(ctx, resp)
	if err != nil {
		return nil, err
	}
	return &ClientResponse{
		StatusCode: status,
		Headers:    readFetchHeaders(resp),
		Body:       body,
	}, nil
}

func uploadViaXHR(ctx context.Context, target, method string, fd js.Value, hdrs map[string]string, onProgress func(sent, total int64)) (transportResponse, error) {
	cresp, err := uploadViaXHRClientResponse(ctx, target, method, fd, hdrs, onProgress)
	if err != nil {
		return transportResponse{}, err
	}
	return transportResponse{
		StatusCode: cresp.StatusCode,
		Build:      headerGetFold(cresp.Headers, HeaderFWBuild),
		ReloadMax:  headerGetFold(cresp.Headers, HeaderFWReloadMax),
		Revalidate: headerGetFold(cresp.Headers, HeaderRevalidateTags),
		Body:       cresp.Body,
	}, nil
}

func uploadViaXHRClientResponse(ctx context.Context, target, method string, fd js.Value, hdrs map[string]string, onProgress func(sent, total int64)) (*ClientResponse, error) {
	xhr := js.Global().Get("XMLHttpRequest").New()
	xhr.Call("open", method, target, true)
	xhr.Set("withCredentials", true)
	xhr.Set("responseType", "arraybuffer")
	for k, v := range hdrs {
		if k != "" {
			xhr.Call("setRequestHeader", k, v)
		}
	}

	type xhrResult struct {
		status  int
		headers map[string]string
		body    []byte
		err     error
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
			status:  status,
			headers: readXHRHeaders(xhr),
			body:    body,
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
		return nil, ctx.Err()
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		return &ClientResponse{
			StatusCode: res.status,
			Headers:    res.headers,
			Body:       res.body,
		}, nil
	}
}
