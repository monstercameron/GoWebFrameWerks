//go:build !js || !wasm

package app

import (
	"bufio"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// --- HTTP & RPC instrumentation middleware ---

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (sr *statusRecorder) WriteHeader(code int) {
	if isInformational(code) {
		sr.ResponseWriter.WriteHeader(code)
		return
	}
	if !sr.wroteHeader {
		sr.status = code
		sr.wroteHeader = true
	}
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(p []byte) (int, error) {
	if !sr.wroteHeader {
		sr.status = http.StatusOK
		sr.wroteHeader = true
	}
	return sr.ResponseWriter.Write(p)
}

func (sr *statusRecorder) Flush() {
	if fl, ok := sr.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (sr *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := sr.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

// Unwrap allows http.NewResponseController to access Flush and SetWriteDeadline
// on the underlying ResponseWriter during streaming SSR.
func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

func (tr *telemetryRuntime) normalizeRoute(p string) string {
	switch {
	case strings.HasPrefix(p, "/_fw/assets/"):
		return "/_fw/assets/*"
	case strings.HasPrefix(p, "/_fw/rpc/"):
		return p
	default:
		return p
	}
}

func (tr *telemetryRuntime) recordRequest(method, route string, status int, start, end time.Time, traceParent string) {
	dur := end.Sub(start).Seconds()
	if dur < 0 {
		dur = 0
	}
	statusStr := strconv.Itoa(status)
	tr.httpReqs.inc(encodeLabels("method", method, "route", route, "status", statusStr))
	tr.httpDur.observe(encodeLabels("method", method, "route", route), dur)

	var isRPC bool
	var rpcProc string
	if strings.HasPrefix(route, "/_fw/rpc/") {
		isRPC = true
		rpcProc = strings.TrimPrefix(route, "/_fw/rpc/")
		tr.rpcCalls.inc(encodeLabels("procedure", rpcProc, "status", statusStr))
		tr.rpcDur.observe(encodeLabels("procedure", rpcProc), dur)
	}

	if tr.exporter != nil {
		traceID, parentID := parseTraceParent(traceParent)
		if traceID == "" {
			traceID = randomHex(16)
		}
		spanID := randomHex(8)
		attrs := []otlpAttribute{
			otlpStrAttr("http.method", method),
			otlpStrAttr("http.route", route),
			otlpIntAttr("http.status_code", int64(status)),
		}
		spanName := method + " " + route
		if isRPC {
			attrs = append(attrs,
				otlpStrAttr("rpc.system", "fw"),
				otlpStrAttr("rpc.method", rpcProc),
			)
		}
		statusCode := 1 // STATUS_CODE_OK
		if status >= 500 {
			statusCode = 2 // STATUS_CODE_ERROR
		}
		tr.exporter.enqueue(otlpSpan{
			TraceID:           traceID,
			SpanID:            spanID,
			ParentSpanID:      parentID,
			Name:              spanName,
			Kind:              2, // SPAN_KIND_SERVER
			StartTimeUnixNano: strconv.FormatInt(start.UnixNano(), 10),
			EndTimeUnixNano:   strconv.FormatInt(end.UnixNano(), 10),
			Attributes:        attrs,
			Status:            otlpStatus{Code: statusCode},
		})
	}
}

func (tr *telemetryRuntime) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if tr.cfg.metricsPath != "" && p == tr.cfg.metricsPath {
			tr.renderPrometheus(w)
			return
		}
		if tr.cfg.ingestPath != "" && p == tr.cfg.ingestPath {
			tr.handleIngest(w, r)
			return
		}

		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		end := time.Now()
		tr.recordRequest(r.Method, tr.normalizeRoute(p), rec.status, start, end, r.Header.Get("Traceparent"))
	})
}
