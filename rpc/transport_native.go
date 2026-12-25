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
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type httpClientKey struct{}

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

func decodeNativeHTTPError(status int, body []byte) error {
	var se StatusError
	if len(body) > 0 && json.Unmarshal(body, &se) == nil && (se.Code != "" || se.Message != "") {
		if se.Status == 0 {
			se.Status = status
		}
		return &se
	}
	return &StatusError{
		Status:  status,
		Code:    httpStatusErrorCode(status),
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
	base, ok := resolveBaseURL(ctx)
	if !ok {
		return errcode.New(errcode.RPCBadRequest, "no rpc transport, SSR dispatcher, or base URL in context", nil)
	}
	baseEndpoint := base + resolvePathPrefix(ctx) + m.name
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

		body, err := readBodyWithHint(resp.Body, resp.ContentLength, 0)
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

			body, err := readBodyWithHint(resp.Body, resp.ContentLength, 0)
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

// defaultSSERetry is the reconnection delay used until the server sends a
// retry: field, matching the delay browsers use for EventSource.
const defaultSSERetry = 3 * time.Second

const (
	// minSSERetry floors the reconnection delay so a server that sends
	// retry: 0 and closes cannot make the client reconnect in a tight loop.
	minSSERetry = 100 * time.Millisecond
	// maxSSEBackoff caps the exponential backoff after connections that
	// delivered no event.
	maxSSEBackoff = 30 * time.Second
	// maxSSEEmptyConns is how many consecutive connections may end without
	// delivering an event before the subscription gives up.
	maxSSEEmptyConns = 8
)

// sseCursor is the SSE state one subscription keeps across reconnects: the
// last id: field seen (sent back as Last-Event-ID) and the reconnection delay
// from the last retry: field. Only the subscription's goroutine touches it.
type sseCursor struct {
	lastID string
	retry  time.Duration
	// delivered reports whether the current connection delivered an event;
	// lastErr is why the current connection ended without an end event.
	delivered bool
	lastErr   error
	// st reports the subscription's terminal outcome; nil in tests.
	st *streamState
}

// sseReconnectDelay returns how long to wait before reconnecting after a
// connection that ended with empty consecutive event-less connections so far
// (counting that one). The wait starts at the retry delay, floored at
// minSSERetry, doubles for each further empty connection and is capped at
// maxSSEBackoff.
func sseReconnectDelay(retry time.Duration, empty int) time.Duration {
	d := max(retry, minSSERetry)
	for i := 1; i < empty && d < maxSSEBackoff; i++ {
		d *= 2
	}
	return min(d, maxSSEBackoff)
}

// runSSE drives reconnects: attempt opens one connection and reports whether
// to reconnect; sleep waits and reports false when ctx ended. After
// maxSSEEmptyConns consecutive connections that delivered nothing it stops and
// reports the last error through onErr.
func runSSE(ctx context.Context, cur *sseCursor, attempt func() bool, sleep func(context.Context, time.Duration) bool, onErr func(error)) {
	empty := 0
	for {
		cur.delivered = false
		cur.lastErr = nil
		if !attempt() {
			return
		}
		if cur.st.singleAttempt() {
			// Why: non-resumable work must not start a second generation.
			if ctx.Err() == nil && onErr != nil && cur.st.remoteErr() == nil {
				onErr(cur.lastErrOrClosed())
			}
			cur.st.truncated(ctx, cur.lastErr)
			return
		}
		if cur.delivered {
			empty = 0
		} else {
			empty++
			if empty >= maxSSEEmptyConns {
				if ctx.Err() == nil && onErr != nil {
					err := cur.lastErr
					if err == nil {
						err = errcode.New(errcode.RPCInternal, "rpc stream closed without delivering events", nil)
					}
					onErr(err)
				}
				cur.st.truncated(ctx, cur.lastErrOrClosed())
				return
			}
		}
		if !sleep(ctx, sseReconnectDelay(cur.retry, empty)) {
			return
		}
	}
}

func subscribeTransport(ctx context.Context, m *procMeta, rawIn []byte, st *streamState, onRawMsg func([]byte), onErr func(error)) {
	base, ok := resolveBaseURL(ctx)
	if !ok {
		err := errcode.New(errcode.RPCBadRequest, "no rpc base URL in context for stream", nil)
		if onErr != nil {
			onErr(err)
		}
		st.finish(ctx, StreamFailed, err)
		return
	}
	endpoint := base + resolvePathPrefix(ctx) + m.name

	interceptors := clientFromCtx(ctx).clientInterceptors()
	cur := &sseCursor{retry: defaultSSERetry, st: st}

	go func() {
		runSSE(ctx, cur, func() bool {
			return streamSSEAttempt(ctx, endpoint, m, rawIn, interceptors, cur, onRawMsg, onErr)
		}, sleepSSERetry, onErr)
	}()
}

// sleepSSERetry waits for the reconnection delay. It reports false when ctx
// ends first, so a cancelled subscription never reconnects.
func sleepSSERetry(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// streamSSEAttempt opens one SSE request and delivers its events. It reports
// true when the stream dropped before its end event (a transport failure), so
// the caller reconnects with Last-Event-ID. A stream that ends with an end
// event, a failed status, or a cancelled ctx reports false and is finished.
func streamSSEAttempt(
	ctx context.Context,
	endpoint string,
	m *procMeta,
	rawIn []byte,
	interceptors []ClientInterceptor,
	cur *sseCursor,
	onRawMsg func([]byte),
	onErr func(error),
) (reconnect bool) {
	// fail reports a failure that ends the subscription without reconnecting.
	fail := func(err error) {
		if ctx.Err() == nil && onErr != nil {
			onErr(err)
		}
		cur.st.finish(ctx, StreamFailed, err)
	}
	var (
		streamBody io.ReadCloser
		tr         transportResponse
	)

	if len(interceptors) == 0 {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawIn))
		if err != nil {
			fail(err)
			return false
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		if cur.lastID != "" {
			req.Header.Set("Last-Event-ID", cur.lastID)
		}
		if cb := clientBuildFromContext(ctx); cb != "" {
			req.Header.Set(HeaderFWBuild, cb)
		}

		resp, err := clientFromContext(ctx).Do(req)
		if err != nil {
			fail(err)
			return false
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
		if cur.lastID != "" {
			hdrs["Last-Event-ID"] = cur.lastID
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
			req, err := http.NewRequestWithContext(ictx, reqMethod, endpoint, bytes.NewReader(r.Body))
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
				body, _ := readBodyWithHint(resp.Body, resp.ContentLength, 0)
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
			fail(err)
			return false
		}
		if cresp == nil {
			if lastResp != nil {
				_ = lastResp.Body.Close()
			}
			fail(errcode.New(errcode.RPCInternal, "rpc interceptor returned nil response", nil))
			return false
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
		fail(decodeNativeHTTPError(tr.StatusCode, body))
		return false
	}

	scanner := bufio.NewScanner(streamBody)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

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
			rerr := decodeNativeHTTPError(http.StatusInternalServerError, []byte(payload))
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

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if flush() {
				return false
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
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
	}
	if ctx.Err() != nil {
		return false
	}
	if err := scanner.Err(); err != nil {
		// A read failure is a dropped connection: reconnect, as EventSource does.
		cur.lastErr = err
		return !ended
	}
	// A stream may end without the blank line that terminates its last event;
	// deliver that event rather than dropping it at EOF.
	flush()
	if !ended && !cur.delivered {
		cur.lastErr = errcode.New(errcode.RPCInternal, "rpc stream closed without delivering events", nil)
	}
	return !ended
}

// parseSSERetry parses a retry: value, which must be all ASCII digits, into a
// delay. Anything else is ignored, as the EventSource algorithm requires.
func parseSSERetry(v string) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil || ms > int64(time.Hour/time.Millisecond) {
		return 0, false
	}
	return time.Duration(ms) * time.Millisecond, true
}

func uploadTransport(ctx context.Context, procName, path string, fields map[string]string, files []MultipartFile, onProgress func(sent, total int64), outPtr any) error {
	target, ok := resolveTargetURL(ctx, path)
	if !ok {
		return errcode.New(errcode.RPCBadRequest, "no rpc base URL in context for upload", nil)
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
	formDataCT := mw.FormDataContentType()
	rawMultipart := buf.Bytes()

	var tr transportResponse
	interceptors := clientFromCtx(ctx).clientInterceptors()
	if len(interceptors) == 0 {
		if onProgress != nil {
			onProgress(0, total)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(rawMultipart))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", formDataCT)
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

		body, err := readBodyWithHint(resp.Body, resp.ContentLength, 0)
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
		hdrs := map[string]string{
			"Content-Type": formDataCT,
		}
		if cb := clientBuildFromContext(ctx); cb != "" {
			hdrs[HeaderFWBuild] = cb
		}
		creq := &ClientRequest{
			Procedure: procName,
			Kind:      procedureKindString(KindUpload),
			Method:    http.MethodPost,
			Headers:   hdrs,
		}
		invoke := func(ictx context.Context, r *ClientRequest) (*ClientResponse, error) {
			reqMethod := r.Method
			if reqMethod == "" {
				reqMethod = http.MethodPost
			}
			if onProgress != nil {
				onProgress(0, total)
			}
			req, err := http.NewRequestWithContext(ictx, reqMethod, target, bytes.NewReader(rawMultipart))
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

			if onProgress != nil {
				onProgress(total, total)
			}

			body, err := readBodyWithHint(resp.Body, resp.ContentLength, 0)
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
	if outPtr != nil && len(tr.Body) > 0 {
		return json.Unmarshal(tr.Body, outPtr)
	}
	return nil
}

func escapeQuotes(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

func postBatchTransport(ctx context.Context, endpoint string, rawBody []byte) (transportResponse, error) {
	target, ok := resolveTargetURL(ctx, endpoint)
	if !ok {
		return transportResponse{}, errcode.New(errcode.RPCBadRequest, "no rpc base URL in context for batch", nil)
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

	body, err := readBodyWithHint(resp.Body, resp.ContentLength, 0)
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

// lastErrOrClosed returns why the connection ended, or a generic closed error
// when it ended cleanly at the transport level but without an end event.
func (c *sseCursor) lastErrOrClosed() error {
	if c.lastErr != nil {
		return c.lastErr
	}
	return errcode.New(errcode.RPCInternal, "rpc stream closed before the end event", nil)
}
