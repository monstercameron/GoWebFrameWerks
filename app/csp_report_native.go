//go:build !js || !wasm

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const maxCSPReportBodyBytes = 64 << 10 // 64 KiB

type cspRequestIDContextKey struct{}

// CSPViolationReport represents a normalized Content Security Policy violation
// parsed from either the legacy application/csp-report format or the W3C
// Reporting API v1 application/reports+json format.
type CSPViolationReport struct {
	DocumentURI        string
	BlockedURI         string
	ViolatedDirective  string
	EffectiveDirective string
	OriginalPolicy     string
	Disposition        string
	StatusCode         int
	SourceFile         string
	LineNumber         int
	ColumnNumber       int
	RequestID          string
	UserAgent          string
}

type legacyCSPEnvelope struct {
	CSPReport *legacyCSPBody `json:"csp-report"`
}

type legacyCSPBody struct {
	DocumentURI        string `json:"document-uri"`
	BlockedURI         string `json:"blocked-uri"`
	ViolatedDirective  string `json:"violated-directive"`
	EffectiveDirective string `json:"effective-directive"`
	OriginalPolicy     string `json:"original-policy"`
	Disposition        string `json:"disposition"`
	StatusCode         int    `json:"status-code"`
	SourceFile         string `json:"source-file"`
	LineNumber         int    `json:"line-number"`
	ColumnNumber       int    `json:"column-number"`
}

type reportingAPIEnvelope struct {
	Type      string          `json:"type"`
	URL       string          `json:"url"`
	UserAgent string          `json:"user_agent"`
	Body      json.RawMessage `json:"body"`
}

type reportingAPICSPBody struct {
	DocumentURL        string `json:"documentURL"`
	DocumentURI        string `json:"documentURI"`
	BlockedURL         string `json:"blockedURL"`
	BlockedURI         string `json:"blockedURI"`
	ViolatedDirective  string `json:"violatedDirective"`
	EffectiveDirective string `json:"effectiveDirective"`
	OriginalPolicy     string `json:"originalPolicy"`
	Disposition        string `json:"disposition"`
	StatusCode         int    `json:"statusCode"`
	SourceFile         string `json:"sourceFile"`
	LineNumber         int    `json:"lineNumber"`
	ColumnNumber       int    `json:"columnNumber"`
}

// CSPReportHandler returns an http.Handler that ingests browser CSP violation
// reports in both legacy {"csp-report":{...}} (application/csp-report) and
// Reporting API v1 [{"type":"csp-violation","body":{...}}]
// (application/reports+json) formats.
//
// Only POST requests are accepted (other methods receive 405 Method Not Allowed).
// Request bodies are capped at 64 KiB via http.MaxBytesReader (overflows receive
// 413 Request Entity Too Large). Each parsed report is enriched with RequestID
// and UserAgent, passed to onReport, and acknowledged with 204 No Content.
func CSPReportHandler(onReport func(ctx context.Context, report CSPViolationReport)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if r.Body == nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxCSPReportBodyBytes)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}

		reqID := extractCSPRequestID(r)
		ua := r.UserAgent()

		reports, err := parseCSPReportPayload(raw, reqID, ua)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}

		if onReport != nil {
			ctx := r.Context()
			for _, rep := range reports {
				onReport(ctx, rep)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func extractCSPRequestID(r *http.Request) string {
	if r == nil {
		return ""
	}
	if id := strings.TrimSpace(r.Header.Get("X-Request-Id")); id != "" {
		return id
	}
	ctx := r.Context()
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(cspRequestIDContextKey{}).(string); ok {
		if id := strings.TrimSpace(v); id != "" {
			return id
		}
	}
	return ""
}

func parseCSPReportPayload(raw []byte, reqID, userAgent string) ([]CSPViolationReport, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errcode.New(errcode.SecCSPViolation, "empty csp report body", nil)
	}

	switch trimmed[0] {
	case '{':
		var env legacyCSPEnvelope
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return nil, err
		}
		if env.CSPReport == nil {
			return nil, errcode.New(errcode.SecCSPViolation, "missing csp-report object", nil)
		}
		b := env.CSPReport
		return []CSPViolationReport{
			{
				DocumentURI:        b.DocumentURI,
				BlockedURI:         b.BlockedURI,
				ViolatedDirective:  b.ViolatedDirective,
				EffectiveDirective: b.EffectiveDirective,
				OriginalPolicy:     b.OriginalPolicy,
				Disposition:        b.Disposition,
				StatusCode:         b.StatusCode,
				SourceFile:         b.SourceFile,
				LineNumber:         b.LineNumber,
				ColumnNumber:       b.ColumnNumber,
				RequestID:          reqID,
				UserAgent:          userAgent,
			},
		}, nil

	case '[':
		var envs []reportingAPIEnvelope
		if err := json.Unmarshal(trimmed, &envs); err != nil {
			return nil, err
		}
		reports := make([]CSPViolationReport, 0, len(envs))
		for _, item := range envs {
			if item.Type != "csp-violation" {
				continue
			}
			var b reportingAPICSPBody
			if err := json.Unmarshal(item.Body, &b); err != nil {
				return nil, err
			}
			docURI := b.DocumentURL
			if docURI == "" {
				docURI = b.DocumentURI
			}
			if docURI == "" {
				docURI = item.URL
			}
			blockedURI := b.BlockedURL
			if blockedURI == "" {
				blockedURI = b.BlockedURI
			}
			ua := userAgent
			if ua == "" {
				ua = item.UserAgent
			}
			reports = append(reports, CSPViolationReport{
				DocumentURI:        docURI,
				BlockedURI:         blockedURI,
				ViolatedDirective:  b.ViolatedDirective,
				EffectiveDirective: b.EffectiveDirective,
				OriginalPolicy:     b.OriginalPolicy,
				Disposition:        b.Disposition,
				StatusCode:         b.StatusCode,
				SourceFile:         b.SourceFile,
				LineNumber:         b.LineNumber,
				ColumnNumber:       b.ColumnNumber,
				RequestID:          reqID,
				UserAgent:          ua,
			})
		}
		return reports, nil

	default:
		return nil, errcode.New(errcode.SecCSPViolation, "invalid csp report JSON root", nil)
	}
}
