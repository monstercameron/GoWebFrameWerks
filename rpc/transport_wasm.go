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
			if m := args[0].Get("message"); m.Type() == js.TypeString {
				msg = m.String()
			} else {
				msg = args[0].Call("toString").String()
			}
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

func callTransport(ctx context.Context, m *procMeta, rawIn []byte, outPtr any) error {
	if c := clientFromCtx(ctx); c != nil && c.cfg.batcher != nil && (m.kind == KindQuery || m.kind == KindAction) {
		body, err := c.cfg.batcher.enqueue(ctx, m.name, rawIn)
		if err != nil {
			return err
		}
		if outPtr == nil || len(body) == 0 {
			return nil
		}
		if err := m.codec.Unmarshal(body, outPtr); err != nil {
			return errcode.New(errcode.RPCBadRequest, "failed to decode rpc response", err)
		}
		return nil
	}
	baseEndpoint := "/_fw/rpc/" + m.name
	endpoint := baseEndpoint
	method := "POST"

	if m.kind == KindQuery && m.allowGET {
		q := "in=" + url.QueryEscape(string(rawIn))
		if len(q) <= m.maxGETBytes {
			method = "GET"
			endpoint += "?" + q
		}
	}

	if devhook.Enabled {
		startMs := devhook.NowMs()
		defer func() {
			devhook.TraceSpan("RPC", "rpc."+m.name, "secondary-light", startMs, method)
		}()
	}

	var tr transportResponse
	interceptors := clientFromCtx(ctx).clientInterceptors()
	if len(interceptors) == 0 {
		ac := js.Global().Get("AbortController").New()
		stop := context.AfterFunc(ctx, func() {
			ac.Call("abort")
		})
		defer stop()

		opts := map[string]any{
			"signal":      ac.Get("signal"),
			"credentials": "same-origin",
			"method":      method,
		}
		if method == "POST" {
			hdrs := applyOutgoingFWHeaders(map[string]any{
				"Content-Type": "application/json",
			}, ctx)
			opts["headers"] = hdrs
			opts["body"] = string(rawIn)
		} else if hdrs := applyOutgoingFWHeaders(nil, ctx); hdrs != nil {
			opts["headers"] = hdrs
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

		tr = transportResponse{
			StatusCode: status,
			Build:      readFetchHeader(resp, HeaderFWBuild),
			ReloadMax:  readFetchHeader(resp, HeaderFWReloadMax),
			Revalidate: readFetchHeader(resp, HeaderRevalidateTags),
			Body:       body,
		}
	} else {
		var hdrs map[string]string
		if method == "POST" {
			hdrs = applyOutgoingFWHeadersString(map[string]string{
				"Content-Type": "application/json",
			}, ctx)
		} else {
			hdrs = applyOutgoingFWHeadersString(nil, ctx)
		}
		creq := &ClientRequest{
			Procedure: m.name,
			Kind:      procedureKindString(m.kind),
			Method:    method,
			Headers:   hdrs,
			Body:      rawIn,
		}
		invoke := func(ictx context.Context, r *ClientRequest) (*ClientResponse, error) {
			reqMethod := r.Method
			if reqMethod == "" {
				reqMethod = method
			}
			targetURL := baseEndpoint
			if reqMethod == "GET" {
				targetURL += "?in=" + url.QueryEscape(string(r.Body))
			}

			ac := js.Global().Get("AbortController").New()
			stop := context.AfterFunc(ictx, func() {
				ac.Call("abort")
			})
			defer stop()

			opts := map[string]any{
				"signal":      ac.Get("signal"),
				"credentials": "same-origin",
				"method":      reqMethod,
			}
			if hm := stringMapToAnyMap(r.Headers); hm != nil {
				opts["headers"] = hm
			}
			if reqMethod != "GET" && len(r.Body) > 0 {
				opts["body"] = string(r.Body)
			}

			resp, err := awaitPromise(ictx, js.Global().Call("fetch", targetURL, opts))
			if err != nil {
				return nil, err
			}
			status := resp.Get("status").Int()
			body, err := readResponseBytes(ictx, resp)
			if err != nil {
				return nil, err
			}
			return &ClientResponse{
				StatusCode: status,
				Headers:    readFetchHeaders(resp),
				Body:       body,
			}, nil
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

	if outPtr == nil || len(tr.Body) == 0 {
		return nil
	}
	if err := m.codec.Unmarshal(tr.Body, outPtr); err != nil {
		return errcode.New(errcode.RPCBadRequest, "failed to decode rpc response", err)
	}
	return nil
}

func subscribeTransport(ctx context.Context, m *procMeta, rawIn []byte, st *streamState, onRawMsg func([]byte), onErr func(error)) {
	interceptors := clientFromCtx(ctx).clientInterceptors()

	go func() {
		// fail reports a failure that ends the subscription.
		fail := func(err error) {
			if ctx.Err() == nil && onErr != nil {
				onErr(err)
			}
			st.finish(ctx, StreamFailed, err)
		}
		ac := js.Global().Get("AbortController").New()
		stop := context.AfterFunc(ctx, func() {
			ac.Call("abort")
		})
		defer stop()

		var (
			resp js.Value
			tr   transportResponse
		)

		if len(interceptors) == 0 {
			hdrs := applyOutgoingFWHeaders(map[string]any{
				"Content-Type": "application/json",
				"Accept":       "text/event-stream",
			}, ctx)
			opts := map[string]any{
				"method":      "POST",
				"credentials": "same-origin",
				"signal":      ac.Get("signal"),
				"headers":     hdrs,
				"body":        string(rawIn),
			}

			var err error
			resp, err = awaitPromise(ctx, js.Global().Call("fetch", "/_fw/rpc/"+m.name, opts))
			if err != nil {
				fail(err)
				return
			}

			tr = transportResponse{
				StatusCode: resp.Get("status").Int(),
				Build:      readFetchHeader(resp, HeaderFWBuild),
				ReloadMax:  readFetchHeader(resp, HeaderFWReloadMax),
				Revalidate: readFetchHeader(resp, HeaderRevalidateTags),
			}
		} else {
			hdrs := applyOutgoingFWHeadersString(map[string]string{
				"Content-Type": "application/json",
				"Accept":       "text/event-stream",
			}, ctx)
			creq := &ClientRequest{
				Procedure: m.name,
				Kind:      procedureKindString(m.kind),
				Method:    "POST",
				Headers:   hdrs,
				Body:      rawIn,
			}
			var lastResp js.Value
			invoke := func(ictx context.Context, r *ClientRequest) (*ClientResponse, error) {
				if !lastResp.IsUndefined() && !lastResp.IsNull() {
					if b := lastResp.Get("body"); !b.IsUndefined() && !b.IsNull() {
						b.Call("cancel")
					}
					lastResp = js.Undefined()
				}
				reqMethod := r.Method
				if reqMethod == "" {
					reqMethod = "POST"
				}
				opts := map[string]any{
					"method":      reqMethod,
					"credentials": "same-origin",
					"signal":      ac.Get("signal"),
					"body":        string(r.Body),
				}
				if hm := stringMapToAnyMap(r.Headers); hm != nil {
					opts["headers"] = hm
				}
				rVal, err := awaitPromise(ictx, js.Global().Call("fetch", "/_fw/rpc/"+m.name, opts))
				if err != nil {
					return nil, err
				}
				status := rVal.Get("status").Int()
				if status < 200 || status >= 300 {
					body, _ := readResponseBytes(ictx, rVal)
					return &ClientResponse{
						StatusCode: status,
						Headers:    readFetchHeaders(rVal),
						Body:       body,
					}, nil
				}
				lastResp = rVal
				return &ClientResponse{
					StatusCode: status,
					Headers:    readFetchHeaders(rVal),
				}, nil
			}
			cresp, err := runClientInterceptors(ctx, interceptors, creq, invoke)
			if err != nil {
				fail(err)
				return
			}
			if cresp == nil {
				fail(errcode.New(errcode.RPCInternal, "rpc interceptor returned nil response", nil))
				return
			}
			resp = lastResp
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
			body := tr.Body
			if len(body) == 0 && !resp.IsUndefined() && !resp.IsNull() {
				body, _ = readResponseBytes(ctx, resp)
			}
			fail(decodeHTTPError(tr.StatusCode, body))
			return
		}
		if resp.IsUndefined() || resp.IsNull() {
			// Short-circuited 2xx response from an interceptor: parse SSE frames from tr.Body.
			var eventName, eventID string
			var dataLines []string
			flush := func() bool {
				if len(dataLines) == 0 && eventName == "" {
					return false
				}
				payload := strings.Join(dataLines, "\n")
				ev := eventName
				id := eventID
				eventName, eventID = "", ""
				dataLines = dataLines[:0]
				switch ev {
				case "", "data":
					if payload != "" && onRawMsg != nil && !st.duplicate(id) {
						onRawMsg([]byte(payload))
					}
				case "error":
					rerr := decodeHTTPError(500, []byte(payload))
					st.setRemote(rerr)
					if onErr != nil {
						onErr(rerr)
					}
				case "end":
					st.finish(ctx, StreamCompleted, nil)
					return true
				}
				return false
			}
			for _, line := range strings.Split(string(tr.Body), "\n") {
				line = strings.TrimRight(line, "\r")
				if line == "" {
					if flush() {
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
				} else if after, ok := strings.CutPrefix(line, "id:"); ok {
					// Why: an id containing NUL is ignored, as EventSource ignores it.
					if after = strings.TrimPrefix(after, " "); !strings.ContainsRune(after, 0) {
						eventID = after
					}
				}
			}
			flush()
			st.truncated(ctx, nil)
			return
		}

		bodyStream := resp.Get("body")
		if bodyStream.IsUndefined() || bodyStream.IsNull() {
			fail(errcode.New(errcode.RPCInternal, "stream response body missing", nil))
			return
		}

		reader := bodyStream.Call("getReader")
		defer func() {
			reader.Call("cancel")
		}()

		var buf bytes.Buffer
		var eventName, eventID string
		var dataLines []string

		flushFrame := func() bool {
			if len(dataLines) == 0 && eventName == "" {
				return false
			}
			payload := strings.Join(dataLines, "\n")
			ev := eventName
			id := eventID
			eventName, eventID = "", ""
			dataLines = dataLines[:0]

			switch ev {
			case "", "data":
				if payload != "" && onRawMsg != nil && !st.duplicate(id) {
					onRawMsg([]byte(payload))
				}
			case "error":
				rerr := decodeHTTPError(500, []byte(payload))
				st.setRemote(rerr)
				if onErr != nil {
					onErr(rerr)
				}
			case "end":
				st.finish(ctx, StreamCompleted, nil)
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
				st.truncated(ctx, err)
				return
			}
			if chunkObj.Get("done").Bool() {
				if flushFrame() {
					return
				}
				// The body ended before the end event: an unexpected EOF.
				if rerr := st.remoteErr(); rerr == nil && ctx.Err() == nil && onErr != nil {
					onErr(errcode.New(errcode.RPCInternal, "rpc stream closed before the end event", nil))
				}
				st.truncated(ctx, nil)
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
				} else if after, ok := strings.CutPrefix(line, "id:"); ok {
					// Why: an id containing NUL is ignored, as EventSource ignores it.
					if after = strings.TrimPrefix(after, " "); !strings.ContainsRune(after, 0) {
						eventID = after
					}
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
		case ch <- xhrResult{
			status:     status,
			build:      readXHRHeader(xhr, HeaderFWBuild),
			reloadMax:  readXHRHeader(xhr, HeaderFWReloadMax),
			revalidate: readXHRHeader(xhr, HeaderRevalidateTags),
			body:       body,
		}:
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

func postBatchTransport(ctx context.Context, endpoint string, rawBody []byte) (transportResponse, error) {
	ac := js.Global().Get("AbortController").New()
	stop := context.AfterFunc(ctx, func() {
		ac.Call("abort")
	})
	defer stop()

	hdrs := applyOutgoingFWHeaders(map[string]any{
		"Content-Type": "application/json",
	}, ctx)
	opts := map[string]any{
		"method":      "POST",
		"credentials": "same-origin",
		"signal":      ac.Get("signal"),
		"headers":     hdrs,
		"body":        string(rawBody),
	}

	resp, err := awaitPromise(ctx, js.Global().Call("fetch", endpoint, opts))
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

func syncRevalidateHeader(context.Context, []string) {}

func readSSRRevalidateTags(context.Context) []string { return nil }
