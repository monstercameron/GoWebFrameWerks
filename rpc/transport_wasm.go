//go:build js && wasm

package rpc

import (
	"context"
	"net/url"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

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
	baseEndpoint := resolveProcEndpoint(ctx, m.name)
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

		target, _ := resolveTargetURL(ctx, endpoint)
		resp, err := awaitPromise(ctx, js.Global().Call("fetch", target, opts))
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

	target, _ := resolveTargetURL(ctx, endpoint)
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
