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

func callTransport(ctx context.Context, m *procMeta, rawIn []byte, outPtr any) error {
	base, ok := baseURLFromContext(ctx)
	if !ok {
		return errcode.New(errcode.RPCBadRequest, "no rpc transport, SSR dispatcher, or base URL in context", nil)
	}
	endpoint := base + "/_fw/rpc/" + m.name
	method := http.MethodPost
	var bodyReader io.Reader

	if m.kind == KindQuery && m.allowGET {
		q := "in=" + url.QueryEscape(string(rawIn))
		if len(q) <= m.maxGETBytes {
			method = http.MethodGet
			endpoint += "?" + q
		}
	}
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
	tr := transportResponse{
		StatusCode: resp.StatusCode,
		Build:      resp.Header.Get(HeaderFWBuild),
		ReloadMax:  resp.Header.Get(HeaderFWReloadMax),
		Body:       body,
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

	go func() {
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
		defer resp.Body.Close()

		tr := transportResponse{
			StatusCode: resp.StatusCode,
			Build:      resp.Header.Get(HeaderFWBuild),
			ReloadMax:  resp.Header.Get(HeaderFWReloadMax),
		}
		inspectTransportResponse(ctx, tr)
		if tr.StatusCode < 200 || tr.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			if ctx.Err() == nil && onErr != nil {
				onErr(decodeNativeHTTPError(tr.StatusCode, body))
			}
			return
		}

		scanner := bufio.NewScanner(resp.Body)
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
		if err := scanner.Err(); err != nil && ctx.Err() == nil && onErr != nil {
			onErr(err)
		}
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
