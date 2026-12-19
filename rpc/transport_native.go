//go:build !js || !wasm

package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type baseURLKey struct{}
type httpClientKey struct{}

// WithBaseURL configures the target base URL for native HTTP RPC client calls
// (e.g. httptest.Server.URL in tests or CLI clients).
func WithBaseURL(ctx context.Context, baseURL string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, baseURLKey{}, strings.TrimRight(baseURL, "/"))
}

// WithHTTPClient overrides the *http.Client used by native HTTP RPC client calls.
func WithHTTPClient(ctx context.Context, client *http.Client) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, httpClientKey{}, client)
}

func clientFromContext(ctx context.Context) *http.Client {
	if ctx != nil {
		if c, ok := ctx.Value(httpClientKey{}).(*http.Client); ok && c != nil {
			return c
		}
	}
	return http.DefaultClient
}

func baseURLFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	u, ok := ctx.Value(baseURLKey{}).(string)
	return u, ok && u != ""
}

func decodeNativeHTTPError(status int, body []byte) error {
	var se StatusError
	if len(body) > 0 && json.Unmarshal(body, &se) == nil && (se.Code != "" || se.Message != "") {
		if se.Status == 0 {
			se.Status = status
		}
		return &se
	}
	code := string(errcode.RPCInternal)
	switch status {
	case http.StatusBadRequest:
		code = string(errcode.RPCBadRequest)
	case http.StatusForbidden:
		code = string(errcode.RPCCSRF)
	case http.StatusRequestEntityTooLarge:
		code = string(errcode.RPCTooLarge)
	case http.StatusGatewayTimeout:
		code = string(errcode.RPCTimeout)
	}
	return &StatusError{
		Status:  status,
		Code:    code,
		Message: http.StatusText(status),
	}
}

func copyNativeHeaders(h http.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vals := range h {
		if len(vals) == 1 {
			out[k] = vals[0]
		} else if len(vals) > 1 {
			out[k] = strings.Join(vals, ", ")
		}
	}
	return out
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
	base, ok := baseURLFromContext(ctx)
	if !ok {
		return errcode.New(errcode.RPCBadRequest, "no rpc transport, SSR dispatcher, or base URL in context", nil)
	}
	baseEndpoint := base + "/_fw/rpc/" + m.name
	endpoint := baseEndpoint
	method := http.MethodPost

	if m.kind == KindQuery && m.allowGET {
		q := "in=" + url.QueryEscape(string(rawIn))
		if len(q) <= m.maxGETBytes {
			method = http.MethodGet
			endpoint += "?" + q
		}
	}

	var tr transportResponse
	interceptors := clientFromCtx(ctx).clientInterceptors()
	if len(interceptors) == 0 {
		var bodyReader io.Reader
		if method == http.MethodPost {
			bodyReader = bytes.NewReader(rawIn)
		}

		req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
		if err != nil {
			return err
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		if cb := clientBuildFromContext(ctx); cb != "" {
			req.Header.Set(HeaderFWBuild, cb)
		}

		resp, err := clientFromContext(ctx).Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		tr = transportResponse{
			StatusCode: resp.StatusCode,
			Build:      resp.Header.Get(HeaderFWBuild),
			ReloadMax:  resp.Header.Get(HeaderFWReloadMax),
			Revalidate: resp.Header.Get(HeaderRevalidateTags),
			Body:       body,
		}
	} else {
		hdrs := make(map[string]string, 2)
		if method == http.MethodPost {
			hdrs["Content-Type"] = "application/json"
		}
		if cb := clientBuildFromContext(ctx); cb != "" {
			hdrs[HeaderFWBuild] = cb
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
			var bodyReader io.Reader
			if reqMethod == http.MethodGet {
				targetURL += "?in=" + url.QueryEscape(string(r.Body))
			} else if len(r.Body) > 0 {
				bodyReader = bytes.NewReader(r.Body)
			}
			req, err := http.NewRequestWithContext(ictx, reqMethod, targetURL, bodyReader)
			if err != nil {
				return nil, err
			}
			for k, v := range r.Headers {
				if k != "" {
					req.Header.Set(k, v)
				}
			}
			resp, err := clientFromContext(ictx).Do(req)
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()

			body, err := io.ReadAll(resp.Body)
			if err != nil {
				return nil, err
			}
			return &ClientResponse{
				StatusCode: resp.StatusCode,
				Headers:    copyNativeHeaders(resp.Header),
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
		return decodeNativeHTTPError(tr.StatusCode, tr.Body)
	}
	if outPtr == nil || len(tr.Body) == 0 {
		return nil
	}
	if err := m.codec.Unmarshal(tr.Body, outPtr); err != nil {
		return errcode.New(errcode.RPCBadRequest, "failed to decode rpc response", err)
	}
	return nil
}

func subscribeTransport(ctx context.Context, m *procMeta, rawIn []byte, onRawMsg func([]byte), onErr func(error)) {
	base, ok := baseURLFromContext(ctx)
	if !ok {
		if onErr != nil {
			onErr(errcode.New(errcode.RPCBadRequest, "no rpc base URL in context for stream", nil))
		}
		return
	}

	interceptors := clientFromCtx(ctx).clientInterceptors()

	go func() {
		var (
			streamBody io.ReadCloser
			tr         transportResponse
		)

		if len(interceptors) == 0 {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/_fw/rpc/"+m.name, bytes.NewReader(rawIn))
			if err != nil {
				if ctx.Err() == nil && onErr != nil {
					onErr(err)
				}
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "text/event-stream")
			if cb := clientBuildFromContext(ctx); cb != "" {
				req.Header.Set(HeaderFWBuild, cb)
			}

			resp, err := clientFromContext(ctx).Do(req)
			if err != nil {
				if ctx.Err() == nil && onErr != nil {
					onErr(err)
				}
				return
			}
			streamBody = resp.Body
			tr = transportResponse{
				StatusCode: resp.StatusCode,
				Build:      resp.Header.Get(HeaderFWBuild),
				ReloadMax:  resp.Header.Get(HeaderFWReloadMax),
				Revalidate: resp.Header.Get(HeaderRevalidateTags),
			}
		} else {
			hdrs := map[string]string{
				"Content-Type": "application/json",
				"Accept":       "text/event-stream",
			}
			if cb := clientBuildFromContext(ctx); cb != "" {
				hdrs[HeaderFWBuild] = cb
			}
			creq := &ClientRequest{
				Procedure: m.name,
				Kind:      procedureKindString(m.kind),
				Method:    http.MethodPost,
				Headers:   hdrs,
				Body:      rawIn,
			}
			var lastResp *http.Response
			invoke := func(ictx context.Context, r *ClientRequest) (*ClientResponse, error) {
				if lastResp != nil {
					_ = lastResp.Body.Close()
					lastResp = nil
				}
				reqMethod := r.Method
				if reqMethod == "" {
					reqMethod = http.MethodPost
				}
				req, err := http.NewRequestWithContext(ictx, reqMethod, base+"/_fw/rpc/"+m.name, bytes.NewReader(r.Body))
				if err != nil {
					return nil, err
				}
				for k, v := range r.Headers {
					if k != "" {
						req.Header.Set(k, v)
					}
				}
				resp, err := clientFromContext(ictx).Do(req)
				if err != nil {
					return nil, err
				}
				if resp.StatusCode < 200 || resp.StatusCode >= 300 {
					body, _ := io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					return &ClientResponse{
						StatusCode: resp.StatusCode,
						Headers:    copyNativeHeaders(resp.Header),
						Body:       body,
					}, nil
				}
				lastResp = resp
				return &ClientResponse{
					StatusCode: resp.StatusCode,
					Headers:    copyNativeHeaders(resp.Header),
				}, nil
			}
			cresp, err := runClientInterceptors(ctx, interceptors, creq, invoke)
			if err != nil {
				if lastResp != nil {
					_ = lastResp.Body.Close()
				}
				if ctx.Err() == nil && onErr != nil {
					onErr(err)
				}
				return
			}
			if cresp == nil {
				if lastResp != nil {
					_ = lastResp.Body.Close()
				}
				if ctx.Err() == nil && onErr != nil {
					onErr(errcode.New(errcode.RPCInternal, "rpc interceptor returned nil response", nil))
				}
				return
			}
			tr = transportResponse{
				StatusCode: cresp.StatusCode,
				Build:      headerGetFold(cresp.Headers, HeaderFWBuild),
				ReloadMax:  headerGetFold(cresp.Headers, HeaderFWReloadMax),
				Revalidate: headerGetFold(cresp.Headers, HeaderRevalidateTags),
				Body:       cresp.Body,
			}
			if lastResp != nil && tr.StatusCode >= 200 && tr.StatusCode < 300 {
				streamBody = lastResp.Body
			} else {
				if lastResp != nil {
					_ = lastResp.Body.Close()
				}
				streamBody = io.NopCloser(bytes.NewReader(cresp.Body))
			}
		}
		defer streamBody.Close()

		inspectTransportResponse(ctx, tr)
		if tr.StatusCode < 200 || tr.StatusCode >= 300 {
			body := tr.Body
			if len(body) == 0 {
				body, _ = io.ReadAll(streamBody)
			}
			if ctx.Err() == nil && onErr != nil {
				onErr(decodeNativeHTTPError(tr.StatusCode, body))
			}
			return
		}

		scanner := bufio.NewScanner(streamBody)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

		var eventName string
		var dataLines []string

		flush := func() bool {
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
					onErr(decodeNativeHTTPError(http.StatusInternalServerError, []byte(payload)))
				}
			case "end":
				return true
			}
			return false
		}

		for scanner.Scan() {
			line := scanner.Text()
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
			}
		}
		if err := scanner.Err(); err != nil {
			if ctx.Err() == nil && onErr != nil {
				onErr(err)
			}
			return
		}
		// A stream may end without the blank line that terminates its last event;
		// deliver that event rather than dropping it at EOF.
		flush()
	}()
}

func uploadTransport(ctx context.Context, path string, fields map[string]string, files []MultipartFile, onProgress func(sent, total int64), outPtr any) error {
	target := path
	if !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		base, ok := baseURLFromContext(ctx)
		if !ok {
			return errcode.New(errcode.RPCBadRequest, "no rpc base URL in context for upload", nil)
		}
		target = base + path
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			return err
		}
	}
	for _, f := range files {
		if f.Body == nil {
			continue
		}
		ct := f.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", `form-data; name="`+escapeQuotes(f.Field)+`"; filename="`+escapeQuotes(f.Filename)+`"`)
		h.Set("Content-Type", ct)
		part, err := mw.CreatePart(h)
		if err != nil {
			return err
		}
		if _, err := io.Copy(part, f.Body); err != nil {
			return err
		}
	}
	if err := mw.Close(); err != nil {
		return err
	}

	total := int64(buf.Len())
	if onProgress != nil {
		onProgress(0, total)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if cb := clientBuildFromContext(ctx); cb != "" {
		req.Header.Set(HeaderFWBuild, cb)
	}

	resp, err := clientFromContext(ctx).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if onProgress != nil {
		onProgress(total, total)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	tr := transportResponse{
		StatusCode: resp.StatusCode,
		Build:      resp.Header.Get(HeaderFWBuild),
		ReloadMax:  resp.Header.Get(HeaderFWReloadMax),
		Revalidate: resp.Header.Get(HeaderRevalidateTags),
		Body:       body,
	}
	inspectTransportResponse(ctx, tr)
	if tr.StatusCode < 200 || tr.StatusCode >= 300 {
		return decodeNativeHTTPError(tr.StatusCode, tr.Body)
	}
	if outPtr != nil && len(tr.Body) > 0 {
		return json.Unmarshal(tr.Body, outPtr)
	}
	return nil
}

func escapeQuotes(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

func postBatchTransport(ctx context.Context, endpoint string, rawBody []byte) (transportResponse, error) {
	target := endpoint
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		base, ok := baseURLFromContext(ctx)
		if !ok {
			return transportResponse{}, errcode.New(errcode.RPCBadRequest, "no rpc base URL in context for batch", nil)
		}
		target = strings.TrimRight(base, "/") + "/" + strings.TrimLeft(endpoint, "/")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(rawBody))
	if err != nil {
		return transportResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cb := clientBuildFromContext(ctx); cb != "" {
		req.Header.Set(HeaderFWBuild, cb)
	}

	resp, err := clientFromContext(ctx).Do(req)
	if err != nil {
		return transportResponse{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return transportResponse{}, err
	}
	return transportResponse{
		StatusCode: resp.StatusCode,
		Build:      resp.Header.Get(HeaderFWBuild),
		ReloadMax:  resp.Header.Get(HeaderFWReloadMax),
		Revalidate: resp.Header.Get(HeaderRevalidateTags),
		Body:       body,
	}, nil
}

func syncRevalidateHeader(ctx context.Context, tags []string) {
	if ctx == nil || len(tags) == 0 {
		return
	}
	buf, _ := ctx.Value(ssrHeaderBufKey{}).(*SSRHeaderBuffer)
	if buf == nil {
		return
	}
	buf.mu.Lock()
	defer buf.mu.Unlock()
	if buf.flushed {
		return
	}
	existing := parseRevalidateTagsHeader(buf.headers.Get(HeaderRevalidateTags))
	merged := mergeSanitizedTags(existing, tags)
	if len(merged) > 0 {
		buf.headers.Set(HeaderRevalidateTags, strings.Join(merged, ","))
	}
}

func readSSRRevalidateTags(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	buf, _ := ctx.Value(ssrHeaderBufKey{}).(*SSRHeaderBuffer)
	if buf == nil {
		return nil
	}
	buf.mu.Lock()
	raw := buf.headers.Get(HeaderRevalidateTags)
	buf.mu.Unlock()
	return parseRevalidateTagsHeader(raw)
}
