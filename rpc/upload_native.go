//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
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

func matchesAllowedContentType(actual string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(actual)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(actual))
	} else {
		mediaType = strings.ToLower(mediaType)
	}
	for _, pat := range allowed {
		p := strings.ToLower(strings.TrimSpace(pat))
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

func serveUpload(
	w http.ResponseWriter,
	req *http.Request,
	m *procMeta,
	mws []Middleware,
	reqID string,
	errorLogger func(string, error),
) {
	if req.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, &StatusError{
			Status:  http.StatusMethodNotAllowed,
			Code:    string(errcode.RPCBadRequest),
			Message: "method not allowed",
		})
		return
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

	uploaded := UploadedFile{
		Field:       fieldName,
		Filename:    partHeader.Filename,
		ContentType: partCT,
		Size:        partHeader.Size,
		Fields:      fields,
		Body:        fileBody,
	}

	call := &Call{
		Name:       m.name,
		Kind:       KindUpload,
		IsSSR:      false,
		RequestID:  reqID,
		Headers:    req.Header.Clone(),
		RemoteAddr: req.RemoteAddr,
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
			writeJSONError(w, status, se)
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			writeSanitizedError(w, http.StatusGatewayTimeout, string(errcode.RPCTimeout), reqID)
			return
		}
		if errorLogger != nil {
			errorLogger(reqID, err)
		}
		writeSanitizedError(w, http.StatusInternalServerError, "internal_error", reqID)
		return
	}

	encodedOut, err := m.encode(out)
	if err != nil {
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
