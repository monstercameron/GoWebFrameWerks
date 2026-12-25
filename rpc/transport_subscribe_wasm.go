//go:build js && wasm

package rpc

import (
	"bytes"
	"context"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func subscribeTransport(ctx context.Context, m *procMeta, rawIn []byte, st *streamState, onRawMsg func([]byte), onErr func(error)) {
	endpoint := resolveProcEndpoint(ctx, m.name)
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
			resp, err = awaitPromise(ctx, js.Global().Call("fetch", endpoint, opts))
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
