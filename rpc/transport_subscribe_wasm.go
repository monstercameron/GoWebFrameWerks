//go:build js && wasm

package rpc

import (
	"bytes"
	"context"
	"strings"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func subscribeTransport(ctx context.Context, m *procMeta, rawIn []byte, st *streamState, onRawMsg func([]byte), onErr func(error)) {
	endpoint := resolveProcEndpoint(ctx, m.name)
	interceptors := clientFromCtx(ctx).clientInterceptors()
	cur := &sseCursor{retry: defaultSSERetry, st: st}

	go func() {
		runSSE(ctx, cur, func() bool {
			return streamSSEAttempt(ctx, endpoint, m, rawIn, interceptors, cur, onRawMsg, onErr)
		}, sleepSSERetryWasm, onErr)
	}()
}

// sleepSSERetryWasm waits for the reconnection delay, returning false if ctx
// ends first. In browsers with addEventListener, an "online" event wakes the
// wait early so reconnects resume as soon as connectivity returns.
func sleepSSERetryWasm(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	t := time.NewTimer(d)
	defer t.Stop()

	var onlineCh chan struct{}
	g := js.Global()
	if g.Get("addEventListener").Type() == js.TypeFunction {
		onlineCh = make(chan struct{}, 1)
		cb := js.FuncOf(func(js.Value, []js.Value) any {
			select {
			case onlineCh <- struct{}{}:
			default:
			}
			return nil
		})
		g.Call("addEventListener", "online", cb)
		defer func() {
			if g.Get("removeEventListener").Type() == js.TypeFunction {
				g.Call("removeEventListener", "online", cb)
			}
			cb.Release()
		}()
	}

	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	case <-onlineCh:
		return ctx.Err() == nil
	}
}

// streamSSEAttempt opens one fetch() SSE request and delivers its events. It
// reports true when the stream dropped before its end event (a transient
// network rejection, read failure, or unexpected EOF), so runSSE reconnects
// with Last-Event-ID. An end event, non-2xx status, missing body, or cancelled
// ctx reports false.
func streamSSEAttempt(
	ctx context.Context,
	endpoint string,
	m *procMeta,
	rawIn []byte,
	interceptors []ClientInterceptor,
	cur *sseCursor,
	onRawMsg func([]byte),
	onErr func(error),
) bool {
	fail := func(err error) {
		if ctx.Err() == nil && onErr != nil {
			onErr(err)
		}
		cur.st.finish(ctx, StreamFailed, err)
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
		if cur.lastID != "" {
			hdrs["Last-Event-ID"] = cur.lastID
		}
		opts := map[string]any{
			"method":      "POST",
			"credentials": "same-origin",
			"signal":      ac.Get("signal"),
			"headers":     hdrs,
			"body":        string(rawIn),
		}

		var err error
		resp, err = awaitPromise(ctx, js.Global().Call("fetch", endpoint, opts))
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			cur.lastErr = err
			return true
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
		if cur.lastID != "" {
			hdrs["Last-Event-ID"] = cur.lastID
		}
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
			rVal, err := awaitPromise(ictx, js.Global().Call("fetch", endpoint, opts))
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
			if ctx.Err() != nil {
				return false
			}
			cur.lastErr = err
			return true
		}
		if cresp == nil {
			fail(errcode.New(errcode.RPCInternal, "rpc interceptor returned nil response", nil))
			return false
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
		return false
	}

	var eventName, eventID string
	var dataLines []string
	ended := false

	flush := func() bool {
		if len(dataLines) == 0 && eventName == "" {
			return false
		}
		cur.delivered = true
		payload := strings.Join(dataLines, "\n")
		ev := eventName
		id := eventID
		eventName, eventID = "", ""
		dataLines = dataLines[:0]

		switch ev {
		case "", "data":
			if payload != "" && onRawMsg != nil && !cur.st.duplicate(id) {
				onRawMsg([]byte(payload))
			}
		case "error":
			rerr := decodeHTTPError(500, []byte(payload))
			cur.st.setRemote(rerr)
			if onErr != nil {
				onErr(rerr)
			}
		case "end":
			ended = true
			cur.st.finish(ctx, StreamCompleted, nil)
			return true
		}
		return false
	}

	handleLine := func(line string) bool {
		if line == "" {
			return flush()
		}
		if strings.HasPrefix(line, ":") {
			return false
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			eventName = strings.TrimSpace(value)
		case "data":
			dataLines = append(dataLines, value)
		case "id":
			// Why: an id containing NUL is ignored, as EventSource ignores it.
			if !strings.ContainsRune(value, 0) {
				cur.lastID = value
				eventID = value
			}
		case "retry":
			if ms, ok := parseSSERetry(value); ok {
				cur.retry = ms
			}
		}
		return false
	}

	if resp.IsUndefined() || resp.IsNull() {
		// Short-circuited 2xx response from an interceptor: parse SSE frames from tr.Body.
		for _, line := range strings.Split(string(tr.Body), "\n") {
			if ctx.Err() != nil {
				return false
			}
			if handleLine(strings.TrimRight(line, "\r")) {
				return false
			}
		}
		if ctx.Err() != nil {
			return false
		}
		flush()
		if !ended && !cur.delivered {
			cur.lastErr = errcode.New(errcode.RPCInternal, "rpc stream closed without delivering events", nil)
		}
		return !ended
	}

	bodyStream := resp.Get("body")
	if bodyStream.IsUndefined() || bodyStream.IsNull() {
		fail(errcode.New(errcode.RPCInternal, "stream response body missing", nil))
		return false
	}

	reader := bodyStream.Call("getReader")
	defer func() {
		reader.Call("cancel")
	}()

	var buf bytes.Buffer
	for {
		chunkObj, err := awaitPromise(ctx, reader.Call("read"))
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			cur.lastErr = err
			return !ended
		}
		if chunkObj.Get("done").Bool() {
			if ctx.Err() != nil {
				return false
			}
			flush()
			if !ended && !cur.delivered {
				cur.lastErr = errcode.New(errcode.RPCInternal, "rpc stream closed without delivering events", nil)
			}
			return !ended
		}
		u8 := chunkObj.Get("value")
		n := u8.Get("byteLength").Int()
		if n > 0 {
			raw := make([]byte, n)
			js.CopyBytesToGo(raw, u8)
			buf.Write(raw)
		}

		for {
			if ctx.Err() != nil {
				return false
			}
			line, err := buf.ReadString('\n')
			if err != nil {
				// Put partial line back into buffer.
				buf.Reset()
				buf.WriteString(line)
				break
			}
			if handleLine(strings.TrimRight(line, "\r\n")) {
				return false
			}
		}
	}
}
