//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const defaultMaxUploadMemory int64 = 4 << 20 // 4 MiB

// HandleUpload registers a server-side handler for an UploadDef declared via
// UploadProc.
func HandleUpload[Out any](r Registrar, proc *UploadDef[Out], handler func(ctx context.Context, file UploadedFile) (Out, error)) {
	if r == nil || proc == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "invalid rpc.HandleUpload arguments", nil))
	}
	m := proc.meta()
	if b, ok := r.(*Binding); ok {
		b.bind(m, proc.Name(), func(t *procMeta) { attachUploadHandler(t, handler) })
		return
	}
	if m == nil || m.reg != r.RPCRegistry() {
		panic(errcode.New(errcode.RPCUnregistered, "upload procedure does not belong to target registry: "+proc.Name(), nil))
	}
	attachUploadHandler(m, handler)
}

func attachUploadHandler[Out any](m *procMeta, handler func(ctx context.Context, file UploadedFile) (Out, error)) {
	if m == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "invalid rpc upload handler", nil))
	}
	m.encode = func(out any) ([]byte, error) {
		if out == nil {
			var zero Out
			return m.codec.Marshal(zero)
		}
		return m.codec.Marshal(out.(Out))
	}
	m.handler = HandlerFunc(func(ctx context.Context, _ *Call, rawIn any) (any, error) {
		var uf UploadedFile
		if rawIn != nil {
			uf = rawIn.(UploadedFile)
		}
		return handler(ctx, uf)
	})
}

func parseNormalizedMediaType(ct string) string {
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mediaType = strings.TrimSpace(ct)
	}
	return strings.ToLower(mediaType)
}

func matchesAllowedContentType(actual string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	mediaType := parseNormalizedMediaType(actual)
	for _, pat := range allowed {
		p := parseNormalizedMediaType(pat)
		if p == "" {
			continue
		}
		if p == "*/*" || p == mediaType {
			return true
		}
		if prefix, ok := strings.CutSuffix(p, "/*"); ok && strings.HasPrefix(mediaType, prefix+"/") {
			return true
		}
	}
	return false
}

func isTextStructuredMediaType(mediaType string) bool {
	switch mediaType {
	case "application/json", "application/xml", "application/javascript",
		"text/csv", "text/css", "text/markdown", "text/xml", "text/javascript",
		"image/svg+xml":
		return true
	}
	return strings.HasSuffix(mediaType, "+json") || strings.HasSuffix(mediaType, "+xml")
}

func matchesSniffedContentType(declaredCT, sniffedCT string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	if matchesAllowedContentType(sniffedCT, allowed) {
		return true
	}
	declMedia := parseNormalizedMediaType(declaredCT)
	sniffMedia := parseNormalizedMediaType(sniffedCT)
	if sniffMedia == "text/plain" && isTextStructuredMediaType(declMedia) {
		return true
	}
	if sniffMedia == "text/xml" && (declMedia == "image/svg+xml" || declMedia == "application/xml" || strings.HasSuffix(declMedia, "+xml")) {
		return true
	}
	return false
}

type prefixReadCloser struct {
	r io.Reader
	c io.Closer
}

func (p *prefixReadCloser) Read(b []byte) (int, error) { return p.r.Read(b) }
func (p *prefixReadCloser) Close() error               { return p.c.Close() }

func serveUpload(
	w http.ResponseWriter,
	req *http.Request,
	m *procMeta,
	mws []Middleware,
	reqID string,
	errorLogger func(string, error),
	logger *slog.Logger,
	admission func(context.Context, *http.Request) error,
	resolvedPeer bool,
) {
	if req.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, &StatusError{
			Status:  http.StatusMethodNotAllowed,
			Code:    string(errcode.RPCBadRequest),
			Message: "method not allowed",
		})
		return
	}
	if admission != nil {
		if err := admission(req.Context(), req); err != nil {
			status := admissionStatus(err)
			writeJSONError(w, status, &StatusError{Status: status, Code: "forbidden", Message: "upload request denied"})
			return
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	mediaType, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		writeJSONError(w, http.StatusUnsupportedMediaType, &StatusError{
			Status:  http.StatusUnsupportedMediaType,
			Code:    string(errcode.RPCBadRequest),
			Message: "Content-Type must be multipart/form-data",
		})
		return
	}

	req.Body = http.MaxBytesReader(w, req.Body, m.maxBodyBytes)

	maxMem := m.maxUploadMemory
	if maxMem <= 0 {
		maxMem = defaultMaxUploadMemory
		if m.maxBodyBytes > 0 && m.maxBodyBytes < maxMem {
			maxMem = m.maxBodyBytes
		}
	}
	if err := req.ParseMultipartForm(maxMem); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			if logger != nil {
				logger.WarnContext(req.Context(), "rpc payload too large",
					"event", "payload_too_large",
					"code", string(errcode.RPCTooLarge),
					"procedure", m.name,
					"request_id", reqID,
				)
			}
			writeJSONError(w, http.StatusRequestEntityTooLarge, &StatusError{
				Status:  http.StatusRequestEntityTooLarge,
				Code:    string(errcode.RPCTooLarge),
				Message: "upload body exceeds limit",
			})
			return
		}
		writeJSONError(w, http.StatusBadRequest, &StatusError{
			Status:  http.StatusBadRequest,
			Code:    string(errcode.RPCBadRequest),
			Message: "malformed multipart upload",
		})
		return
	}
	if req.MultipartForm != nil {
		defer func() { _ = req.MultipartForm.RemoveAll() }()
	}

	var fields map[string]string
	if req.MultipartForm != nil && len(req.MultipartForm.Value) > 0 {
		fields = make(map[string]string, len(req.MultipartForm.Value))
		for k, vals := range req.MultipartForm.Value {
			if len(vals) > 0 {
				fields[k] = vals[0]
			}
		}
	}

	fieldName := ""
	if req.MultipartForm == nil || len(req.MultipartForm.File) == 0 {
		writeJSONError(w, http.StatusBadRequest, &StatusError{
			Status:  http.StatusBadRequest,
			Code:    string(errcode.RPCBadRequest),
			Message: "missing uploaded file",
		})
		return
	}

	if m.uploadField != "" {
		if list := req.MultipartForm.File[m.uploadField]; len(list) > 0 {
			fieldName = m.uploadField
		} else {
			writeJSONError(w, http.StatusBadRequest, &StatusError{
				Status:  http.StatusBadRequest,
				Code:    string(errcode.RPCBadRequest),
				Message: "missing required upload field: " + m.uploadField,
			})
			return
		}
	} else if list := req.MultipartForm.File["file"]; len(list) > 0 {
		fieldName = "file"
	} else {
		names := make([]string, 0, len(req.MultipartForm.File))
		for k := range req.MultipartForm.File {
			names = append(names, k)
		}
		slices.Sort(names)
		for _, k := range names {
			if len(req.MultipartForm.File[k]) > 0 {
				fieldName = k
				break
			}
		}
	}

	if fieldName == "" || len(req.MultipartForm.File[fieldName]) == 0 {
		writeJSONError(w, http.StatusBadRequest, &StatusError{
			Status:  http.StatusBadRequest,
			Code:    string(errcode.RPCBadRequest),
			Message: "missing uploaded file",
		})
		return
	}

	partHeader := req.MultipartForm.File[fieldName][0]
	partCT := partHeader.Header.Get("Content-Type")
	if partCT == "" {
		partCT = "application/octet-stream"
	}
	if !matchesAllowedContentType(partCT, m.allowedContentTypes) {
		writeJSONError(w, http.StatusUnsupportedMediaType, &StatusError{
			Status:  http.StatusUnsupportedMediaType,
			Code:    string(errcode.RPCBadRequest),
			Message: "unsupported file content type",
		})
		return
	}

	fileBody, err := partHeader.Open()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, &StatusError{
			Status:  http.StatusBadRequest,
			Code:    string(errcode.RPCBadRequest),
			Message: "failed to open uploaded file",
		})
		return
	}
	defer fileBody.Close()

	var sniffBuf [512]byte
	n, readErr := io.ReadFull(fileBody, sniffBuf[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		writeJSONError(w, http.StatusBadRequest, &StatusError{
			Status:  http.StatusBadRequest,
			Code:    string(errcode.RPCBadRequest),
			Message: "failed to read uploaded file",
		})
		return
	}

	if len(m.allowedContentTypes) > 0 && n > 0 {
		sniffedCT := http.DetectContentType(sniffBuf[:n])
		if !matchesSniffedContentType(partCT, sniffedCT, m.allowedContentTypes) {
			writeJSONError(w, http.StatusUnsupportedMediaType, &StatusError{
				Status:  http.StatusUnsupportedMediaType,
				Code:    string(errcode.RPCBadRequest),
				Message: "uploaded file content does not match allowed content types",
			})
			return
		}
	}

	replayedBody := &prefixReadCloser{
		r: io.MultiReader(bytes.NewReader(sniffBuf[:n]), fileBody),
		c: fileBody,
	}

	uploaded := UploadedFile{
		Field:       fieldName,
		Filename:    SanitizeFilename(partHeader.Filename),
		ContentType: partCT,
		Size:        partHeader.Size,
		Fields:      fields,
		Body:        replayedBody,
	}

	call := &Call{
		Name:       m.name,
		Kind:       KindUpload,
		IsSSR:      false,
		RequestID:  reqID,
		Headers:    req.Header.Clone(),
		RemoteAddr: req.RemoteAddr,
		ClientAddr: resolvedClientAddr(resolvedPeer, req),
	}

	hdrBuf := NewSSRHeaderBuffer()
	ctx, cancel := context.WithTimeout(WithSSRHeaders(req.Context(), hdrBuf, req.Host), m.timeout)
	defer cancel()

	out, err := invokeWithMiddleware(ctx, call, uploaded, m.handler.(HandlerFunc), mws)
	if err != nil {
		var se *StatusError
		if errors.As(err, &se) && se != nil {
			status := se.Status
			if status < 100 || status > 599 {
				status = http.StatusBadRequest
			}
			logStatusError(req.Context(), logger, se, status, m.name, reqID)
			hdrBuf.FlushTo(w.Header())
			writeJSONError(w, status, se)
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			writeSanitizedError(w, http.StatusGatewayTimeout, string(errcode.RPCTimeout), reqID)
			return
		}
		logInternalRPCError(req.Context(), logger, m.name, reqID, err)
		if errorLogger != nil {
			errorLogger(reqID, err)
		}
		writeSanitizedError(w, http.StatusInternalServerError, "internal_error", reqID)
		return
	}

	encodedOut, err := m.encode(out)
	if err != nil {
		logInternalRPCError(req.Context(), logger, m.name, reqID, err)
		if errorLogger != nil {
			errorLogger(reqID, err)
		}
		writeSanitizedError(w, http.StatusInternalServerError, "internal_error", reqID)
		return
	}

	hdrBuf.FlushTo(w.Header())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encodedOut)
}
