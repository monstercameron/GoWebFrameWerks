//go:build !js || !wasm

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func TestTelemetryPrometheusMetricsAndMetaTag(t *testing.T) {
	reg := rpc.NewRegistry()
	pingQ := rpc.Query[string, string](reg, "ping")
	rpc.Handle(reg, pingQ, func(_ context.Context, s string) (string, error) {
		return "pong:" + s, nil
	})

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.H1(h.T("Hello Telemetry"))
	})

	a := New(mux,
		WithRPC(reg),
		WithBuildHash("build-123"),
		WithTelemetry("", WithServiceName("test-svc")),
	)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := a.Handler(WithSSRMode(SSRBuffered), WithLogger(logger))

	// 1. SSR request should include <meta name="fw-telemetry" content="/_fw/telemetry">.
	ssrRec := httptest.NewRecorder()
	handler.ServeHTTP(ssrRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if ssrRec.Code != http.StatusOK {
		t.Fatalf("SSR status = %d, want 200", ssrRec.Code)
	}
	body := ssrRec.Body.String()
	if !strings.Contains(body, `name="fw-telemetry"`) || !strings.Contains(body, `content="/_fw/telemetry"`) {
		t.Fatalf("SSR HTML missing fw-telemetry meta tag: %s", body)
	}

	// 2. Live RPC request.
	rpcReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/ping", strings.NewReader(`"world"`))
	rpcReq.Header.Set("Content-Type", "application/json")
	rpcRec := httptest.NewRecorder()
	handler.ServeHTTP(rpcRec, rpcReq)
	if rpcRec.Code != http.StatusOK {
		t.Fatalf("RPC status = %d, want 200 (body: %s)", rpcRec.Code, rpcRec.Body.String())
	}

	// 3. Asset path normalization (should collapse to /_fw/assets/*).
	assetRec := httptest.NewRecorder()
	handler.ServeHTTP(assetRec, httptest.NewRequest(http.MethodGet, "/_fw/assets/app.deadbeef.wasm", nil))
	if assetRec.Code != http.StatusNotFound {
		t.Fatalf("asset status = %d, want 404", assetRec.Code)
	}

	// 4. Scrape /_fw/metrics and verify Prometheus exposition format.
	mRec := httptest.NewRecorder()
	handler.ServeHTTP(mRec, httptest.NewRequest(http.MethodGet, "/_fw/metrics", nil))
	if mRec.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200", mRec.Code)
	}
	if ct := mRec.Header().Get("Content-Type"); ct != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want Prometheus 0.0.4", ct)
	}
	if cc := mRec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}

	text := mRec.Body.String()
	required := []string{
		"# HELP fw_http_requests_total ",
		"# TYPE fw_http_requests_total counter",
		`fw_http_requests_total{method="GET",route="/",status="200"} 1`,
		`fw_http_requests_total{method="POST",route="/_fw/rpc/ping",status="200"} 1`,
		`fw_http_requests_total{method="GET",route="/_fw/assets/*",status="404"} 1`,
		"# HELP fw_http_request_duration_seconds ",
		"# TYPE fw_http_request_duration_seconds histogram",
		`fw_http_request_duration_seconds_bucket{method="GET",route="/",le="0.005"} `,
		`fw_http_request_duration_seconds_bucket{method="GET",route="/",le="5"} `,
		`fw_http_request_duration_seconds_bucket{method="GET",route="/",le="+Inf"} 1`,
		`fw_http_request_duration_seconds_count{method="GET",route="/"} 1`,
		`fw_http_request_duration_seconds_sum{method="GET",route="/"} `,
		"# HELP fw_rpc_calls_total ",
		"# TYPE fw_rpc_calls_total counter",
		`fw_rpc_calls_total{procedure="ping",status="200"} 1`,
		"# HELP fw_rpc_duration_seconds ",
		"# TYPE fw_rpc_duration_seconds histogram",
		`fw_rpc_duration_seconds_bucket{procedure="ping",le="+Inf"} 1`,
		`fw_rpc_duration_seconds_count{procedure="ping"} 1`,
	}
	for _, want := range required {
		if !strings.Contains(text, want) {
			t.Errorf("metrics output missing %q\n--- full output ---\n%s", want, text)
		}
	}

	// Verify every non-comment, non-empty line conforms to basic Prometheus syntax.
	for i, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if strings.HasPrefix(line, "# ") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 2 {
			t.Errorf("line %d invalid Prometheus sample syntax: %q", i+1, line)
		}
	}
}

func TestTelemetryIngestBeaconsAndLimits(t *testing.T) {
	var (
		mu      sync.Mutex
		crashes []ClientCrashReport
		vitals  []WebVitalReport
	)

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("ok") })
	a := New(mux,
		WithBuildHash("b999"),
		WithTelemetry("",
			WithOnClientCrash(func(r ClientCrashReport) {
				mu.Lock()
				crashes = append(crashes, r)
				mu.Unlock()
			}),
			WithOnWebVital(func(r WebVitalReport) {
				mu.Lock()
				vitals = append(vitals, r)
				mu.Unlock()
			}),
		),
	)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := a.Handler(WithLogger(logger))

	// GET must return 405.
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/_fw/telemetry", nil))
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /_fw/telemetry status = %d, want 405", getRec.Code)
	}

	// Valid crash beacon.
	crashReq := httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(`{"type":"crash","code":2,"error":"wasm trap","buildHash":"b999","url":"/dash"}`))
	crashReq.Header.Set("User-Agent", "TestBrowser/1.0")
	crashRec := httptest.NewRecorder()
	handler.ServeHTTP(crashRec, crashReq)
	if crashRec.Code != http.StatusNoContent {
		t.Fatalf("crash beacon status = %d, want 204", crashRec.Code)
	}

	// Valid vital beacon.
	vitalReq := httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(`{"type":"vital","name":"LCP","value":1234.5,"rating":"good","buildHash":"b999","url":"/"}`))
	vitalRec := httptest.NewRecorder()
	handler.ServeHTTP(vitalRec, vitalReq)
	if vitalRec.Code != http.StatusNoContent {
		t.Fatalf("vital beacon status = %d, want 204", vitalRec.Code)
	}

	// Oversized (>64 KiB) body must return 413.
	oversized := `{"type":"crash","code":1,"error":"` + strings.Repeat("x", maxTelemetryBodyBytes+1024) + `"}`
	bigRec := httptest.NewRecorder()
	handler.ServeHTTP(bigRec, httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(oversized)))
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized beacon status = %d, want 413", bigRec.Code)
	}

	// Invalid payloads must return 400.
	for _, bad := range []string{
		`{not-json`,
		`{"type":"unknown"}`,
		`{"type":"vital","name":"","value":10}`,
		`{"type":"vital","name":"CLS","value":-1}`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(bad)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad payload %s status = %d, want 400", bad, rec.Code)
		}
	}

	// Verify callbacks.
	mu.Lock()
	defer mu.Unlock()
	if len(crashes) != 1 {
		t.Fatalf("len(crashes) = %d, want 1", len(crashes))
	}
	if crashes[0].BuildHash != "b999" || crashes[0].Code != 2 || crashes[0].Error != "wasm trap" || crashes[0].URL != "/dash" || crashes[0].UserAgent != "TestBrowser/1.0" || crashes[0].ReceivedAt.IsZero() {
		t.Fatalf("unexpected crash report: %+v", crashes[0])
	}
	if len(vitals) != 1 {
		t.Fatalf("len(vitals) = %d, want 1", len(vitals))
	}
	if vitals[0].Name != "LCP" || vitals[0].Value != 1234.5 || vitals[0].Rating != "good" || vitals[0].BuildHash != "b999" || vitals[0].URL != "/" || vitals[0].ReceivedAt.IsZero() {
		t.Fatalf("unexpected vital report: %+v", vitals[0])
	}

	// Verify Prometheus counters updated.
	mRec := httptest.NewRecorder()
	handler.ServeHTTP(mRec, httptest.NewRequest(http.MethodGet, "/_fw/metrics", nil))
	text := mRec.Body.String()
	for _, want := range []string{
		`fw_client_crashes_total{build_hash="b999",code="2"} 1`,
		`fw_web_vitals_total{name="LCP",rating="good",build_hash="b999"} 1`,
		`fw_web_vitals_sum{name="LCP",rating="good",build_hash="b999"} 1234.5`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("metrics output missing %q\n--- full output ---\n%s", want, text)
		}
	}
}

func TestTelemetryOTLPExportAndTraceParent(t *testing.T) {
	var (
		mu       sync.Mutex
		received []otlpTracesPayload
		paths    []string
	)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read err", 500)
			return
		}
		var payload otlpTracesPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			http.Error(w, "bad json", 400)
			return
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		received = append(received, payload)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()

	mux := router.New()
	mux.Handle("/hello", func(context.Context, *router.Context) h.Node {
		return h.P(h.T("hi"))
	})

	a := New(mux,
		WithBuildHash("rel-42"),
		WithTelemetry(collector.URL,
			WithServiceName("orders-web"),
			WithTelemetryClient(collector.Client()),
		),
	)
	handler := a.Handler(WithSSRMode(SSRBuffered))

	req := httptest.NewRequest(http.MethodGet, "/hello", nil)
	const wantTrace = "0123456789abcdef0123456789abcdef"
	const wantParent = "fedcba9876543210"
	req.Header.Set("Traceparent", "00-"+wantTrace+"-"+wantParent+"-01")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	// Scrape metrics and post a beacon — neither should generate OTLP spans.
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/_fw/metrics", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/_fw/telemetry", bytes.NewReader([]byte(`{"type":"crash","code":1}`))))

	// Flush on Shutdown (and verify Close is idempotent).
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) == 0 {
		t.Fatal("expected OTLP collector to receive spans")
	}
	if paths[0] != "/v1/traces" {
		t.Fatalf("OTLP path = %q, want /v1/traces", paths[0])
	}

	var allSpans []otlpSpan
	var sawServiceName bool
	for _, p := range received {
		for _, rs := range p.ResourceSpans {
			for _, attr := range rs.Resource.Attributes {
				if attr.Key == "service.name" && attr.Value.StringValue != nil && *attr.Value.StringValue == "orders-web" {
					sawServiceName = true
				}
			}
			for _, ss := range rs.ScopeSpans {
				allSpans = append(allSpans, ss.Spans...)
			}
		}
	}
	if !sawServiceName {
		t.Fatal("OTLP resourceSpans missing service.name=orders-web")
	}
	if len(allSpans) != 1 {
		t.Fatalf("got %d spans, want 1 (got %+v)", len(allSpans), allSpans)
	}
	sp := allSpans[0]
	if sp.TraceID != wantTrace || sp.ParentSpanID != wantParent {
		t.Fatalf("trace propagation mismatch: traceID=%q parent=%q", sp.TraceID, sp.ParentSpanID)
	}
	if len(sp.SpanID) != 16 {
		t.Fatalf("spanID length = %d, want 16", len(sp.SpanID))
	}
	if sp.Name != "GET /hello" {
		t.Fatalf("span name = %q, want GET /hello", sp.Name)
	}
	if sp.StartTimeUnixNano == "" || sp.EndTimeUnixNano == "" {
		t.Fatalf("missing span timestamps: %+v", sp)
	}
	if sp.Status.Code != 1 {
		t.Fatalf("span status code = %d, want 1 (OK)", sp.Status.Code)
	}
}

func TestTelemetryNonBlockingWhenCollectorStalls(t *testing.T) {
	blockCh := make(chan struct{})
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-blockCh
		w.WriteHeader(http.StatusOK)
	}))
	defer func() {
		close(blockCh)
		collector.Close()
	}()

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("fast") })

	a := New(mux,
		WithTelemetry(collector.URL,
			WithTelemetryClient(&http.Client{Timeout: 500 * time.Millisecond}),
		),
	)
	handler := a.Handler(WithSSRMode(SSRBuffered))

	start := time.Now()
	for i := 0; i < otlpQueueCapacity+200; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("req %d status = %d", i, rec.Code)
		}
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("requests stalled waiting on OTLP collector: %v", elapsed)
	}
	tr := a.telemetry.runtime.Load()
	if tr == nil || tr.exporter == nil || tr.exporter.dropped.Load() == 0 {
		t.Fatalf("expected oldest spans to be dropped when queue filled")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = a.Shutdown(ctx)
}

func TestTelemetryCustomAndDisabledPaths(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("custom") })

	a := New(mux,
		WithTelemetry("",
			WithPrometheusMetrics("/ops/metrics"),
			WithTelemetryIngestPath("/ops/ingest"),
		),
	)
	handler := a.Handler(WithSSRMode(SSRBuffered))

	ssrRec := httptest.NewRecorder()
	handler.ServeHTTP(ssrRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(ssrRec.Body.String(), `content="/ops/ingest"`) {
		t.Fatalf("expected custom fw-telemetry meta tag, got: %s", ssrRec.Body.String())
	}

	mRec := httptest.NewRecorder()
	handler.ServeHTTP(mRec, httptest.NewRequest(http.MethodGet, "/ops/metrics", nil))
	if mRec.Code != http.StatusOK {
		t.Fatalf("custom metrics status = %d, want 200", mRec.Code)
	}

	iRec := httptest.NewRecorder()
	handler.ServeHTTP(iRec, httptest.NewRequest(http.MethodPost, "/ops/ingest", strings.NewReader(`{"type":"crash","code":1}`)))
	if iRec.Code != http.StatusNoContent {
		t.Fatalf("custom ingest status = %d, want 204", iRec.Code)
	}

	// Disabled ingest omits meta tag.
	a2 := New(mux, WithTelemetry("", WithPrometheusMetrics(""), WithTelemetryIngestPath("")))
	h2 := a2.Handler(WithSSRMode(SSRBuffered))
	r2 := httptest.NewRecorder()
	h2.ServeHTTP(r2, httptest.NewRequest(http.MethodGet, "/", nil))
	if strings.Contains(r2.Body.String(), `name="fw-telemetry"`) {
		t.Fatalf("expected fw-telemetry meta tag omitted when ingest disabled")
	}
}

func TestRequestIDCorrelationSSR(t *testing.T) {
	var (
		mu       sync.Mutex
		gotCtxID string
	)
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		mu.Lock()
		gotCtxID = RequestIDFromContext(ctx)
		mu.Unlock()
		return h.H1(h.T("correlated"))
	})

	a := New(mux, WithBuildHash("rel-77"))

	isValidGenID := func(id string) bool {
		if len(id) == 32 && isLowerHex(id) {
			return true
		}
		// Under -tags fwexp on Go 1.27+, newRequestID() returns canonical RFC 9562 UUIDv7.
		if len(id) == 36 && id[8] == '-' && id[13] == '-' && id[18] == '-' && id[23] == '-' {
			raw := id[0:8] + id[9:13] + id[14:18] + id[19:23] + id[24:36]
			return isLowerHex(raw)
		}
		return false
	}

	// 1. Auto-generated X-FW-Request-ID (128-bit hex or UUIDv7 under -tags fwexp) on buffered SSR.
	hBuf := a.Handler(WithSSRMode(SSRBuffered))
	rec := httptest.NewRecorder()
	hBuf.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("SSRBuffered status = %d, want 200", rec.Code)
	}
	hdrID := rec.Header().Get(HeaderFWRequestID)
	if !isValidGenID(hdrID) {
		t.Fatalf("generated %s = %q, want 32-char lowercase hex or UUIDv7", HeaderFWRequestID, hdrID)
	}
	mu.Lock()
	ctxID := gotCtxID
	mu.Unlock()
	if ctxID != hdrID {
		t.Fatalf("RequestIDFromContext = %q, want %q", ctxID, hdrID)
	}
	wantMeta := `name="fw-request-id" content="` + hdrID + `"`
	if !strings.Contains(rec.Body.String(), wantMeta) {
		t.Fatalf("SSR HTML missing %q: %s", wantMeta, rec.Body.String())
	}

	// 2. Reuses valid incoming X-FW-Request-ID.
	reqReuse := httptest.NewRequest(http.MethodGet, "/", nil)
	reqReuse.Header.Set(HeaderFWRequestID, "req_edge-01.abc")
	recReuse := httptest.NewRecorder()
	hBuf.ServeHTTP(recReuse, reqReuse)
	if got := recReuse.Header().Get(HeaderFWRequestID); got != "req_edge-01.abc" {
		t.Fatalf("reused %s = %q, want req_edge-01.abc", HeaderFWRequestID, got)
	}
	if !strings.Contains(recReuse.Body.String(), `content="req_edge-01.abc"`) {
		t.Fatalf("SSR HTML missing reused fw-request-id meta: %s", recReuse.Body.String())
	}

	// 3. Sanitizes invalid incoming X-FW-Request-ID by regenerating.
	reqBad := httptest.NewRequest(http.MethodGet, "/", nil)
	reqBad.Header.Set(HeaderFWRequestID, `bad"><script>alert(1)</script>`)
	recBad := httptest.NewRecorder()
	hBuf.ServeHTTP(recBad, reqBad)
	badRespID := recBad.Header().Get(HeaderFWRequestID)
	if !isValidGenID(badRespID) {
		t.Fatalf("expected sanitized regenerated ID, got %q", badRespID)
	}
	if strings.Contains(recBad.Body.String(), "<script>alert(1)</script>") {
		t.Fatalf("XSS payload leaked into HTML")
	}

	// 4. Streaming SSR and CSR shell also emit X-FW-Request-ID + meta tag.
	for _, tc := range []struct {
		name string
		mode SSRMode
	}{
		{name: "stream", mode: SSRStream},
		{name: "csr", mode: SSRCSR},
	} {
		hMode := a.Handler(WithSSRMode(tc.mode))
		rMode := httptest.NewRecorder()
		hMode.ServeHTTP(rMode, httptest.NewRequest(http.MethodGet, "/", nil))
		id := rMode.Header().Get(HeaderFWRequestID)
		if !isValidGenID(id) {
			t.Fatalf("%s mode %s = %q, want 32-char lowercase hex or UUIDv7", tc.name, HeaderFWRequestID, id)
		}
		if !strings.Contains(rMode.Body.String(), `name="fw-request-id" content="`+id+`"`) {
			t.Fatalf("%s mode HTML missing fw-request-id meta: %s", tc.name, rMode.Body.String())
		}
	}
}

func TestTelemetryAutoSymbolication(t *testing.T) {
	symJSON := []byte(`{"functions":{"42":"app/pages.Dashboard","7":"runtime.throw"}}`)
	symPath := filepath.Join(t.TempDir(), "app.deadbeef.sym.json")
	if err := os.WriteFile(symPath, symJSON, 0o600); err != nil {
		t.Fatalf("write sym file: %v", err)
	}

	for _, tc := range []struct {
		name string
		opt  TelemetryOption
	}{
		{name: "inline", opt: WithSymbolMap(symJSON)},
		{name: "file", opt: WithSymbolMapFile(symPath)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				logBuf  bytes.Buffer
				mu      sync.Mutex
				crashes []ClientCrashReport
			)
			logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

			mux := router.New()
			mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("ok") })
			a := New(mux,
				WithBuildHash("deadbeef"),
				WithTelemetry("",
					tc.opt,
					WithOnClientCrash(func(r ClientCrashReport) {
						mu.Lock()
						crashes = append(crashes, r)
						mu.Unlock()
					}),
				),
			)
			handler := a.Handler(WithLogger(logger))

			payload := `{
				"type":"crash",
				"code":2,
				"error":"unreachable",
				"stack":"wasm-function[42]:0x1a2\nwasm-function[7]:0x20\nwasm-function[999]:0x04",
				"requestId":"req-ssr-abc123",
				"route":"/dashboard",
				"recentActions":["click:save","nav:/dashboard"],
				"buildHash":"deadbeef",
				"url":"/dashboard"
			}`
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(payload)))
			if rec.Code != http.StatusNoContent {
				t.Fatalf("crash beacon status = %d, want 204", rec.Code)
			}

			mu.Lock()
			defer mu.Unlock()
			if len(crashes) != 1 {
				t.Fatalf("len(crashes) = %d, want 1", len(crashes))
			}
			got := crashes[0]
			wantSym := "app/pages.Dashboard:0x1a2\nruntime.throw:0x20\nwasm-function[999]:0x04"
			if got.SymbolicatedStack != wantSym {
				t.Fatalf("SymbolicatedStack = %q, want %q", got.SymbolicatedStack, wantSym)
			}
			if got.Stack != "wasm-function[42]:0x1a2\nwasm-function[7]:0x20\nwasm-function[999]:0x04" {
				t.Fatalf("Stack = %q", got.Stack)
			}
			if got.RequestID != "req-ssr-abc123" || got.Route != "/dashboard" {
				t.Fatalf("unexpected metadata: %+v", got)
			}
			if len(got.RecentActions) != 2 || got.RecentActions[0] != "click:save" || got.RecentActions[1] != "nav:/dashboard" {
				t.Fatalf("unexpected RecentActions: %+v", got.RecentActions)
			}

			var logRec map[string]any
			if err := json.Unmarshal(bytes.TrimSpace(logBuf.Bytes()), &logRec); err != nil {
				t.Fatalf("decode slog JSON %q: %v", logBuf.String(), err)
			}
			if logRec["level"] != "ERROR" {
				t.Errorf("log level = %v, want ERROR", logRec["level"])
			}
			if logRec["request_id"] != "req-ssr-abc123" || logRec["build_hash"] != "deadbeef" || logRec["route"] != "/dashboard" || logRec["symbolicated_stack"] != wantSym {
				t.Errorf("unexpected crash log fields: %+v", logRec)
			}
		})
	}
}

func TestTelemetryLogAndLogBatchIngest(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("ok") })
	a := New(mux, WithTelemetry(""))
	handler := a.Handler(WithLogger(logger))

	// Single log entry.
	single := `{"type":"log","level":"warn","message":"slow fetch","requestId":"r-1","sessionId":"s-1","route":"/items","buildHash":"b1","attrs":{"duration_ms":420,"source":"spoof"}}`
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(single)))
	if rec1.Code != http.StatusNoContent {
		t.Fatalf("log beacon status = %d, want 204", rec1.Code)
	}

	// Batch log entries inheriting top-level correlation metadata.
	batch := `{
		"type":"log_batch",
		"requestId":"r-batch",
		"sessionId":"s-batch",
		"route":"/checkout",
		"buildHash":"b2",
		"entries":[
			{"level":"info","message":"started checkout","attrs":{"step":1}},
			{"level":"error","message":"card declined","requestId":"r-override","attrs":{"code":"DECLINED"}}
		]
	}`
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(batch)))
	if rec2.Code != http.StatusNoContent {
		t.Fatalf("log_batch beacon status = %d, want 204", rec2.Code)
	}

	lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d log lines, want 3:\n%s", len(lines), logBuf.String())
	}
	var recs []map[string]any
	for i, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %d invalid JSON: %v", i, err)
		}
		recs = append(recs, m)
	}

	if recs[0]["level"] != "WARN" || recs[0]["msg"] != "slow fetch" || recs[0]["source"] != "client" || recs[0]["request_id"] != "r-1" || recs[0]["session_id"] != "s-1" || recs[0]["route"] != "/items" || recs[0]["build_hash"] != "b1" {
		t.Errorf("unexpected single log record: %+v", recs[0])
	}
	if recs[1]["level"] != "INFO" || recs[1]["msg"] != "started checkout" || recs[1]["source"] != "client" || recs[1]["request_id"] != "r-batch" || recs[1]["route"] != "/checkout" {
		t.Errorf("unexpected batch[0] log record: %+v", recs[1])
	}
	if recs[2]["level"] != "ERROR" || recs[2]["msg"] != "card declined" || recs[2]["source"] != "client" || recs[2]["request_id"] != "r-override" || recs[2]["code"] != "DECLINED" {
		t.Errorf("unexpected batch[1] log record: %+v", recs[2])
	}
}

func TestTelemetryFWLogEnvelopeAndLoaderActions(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	var gotCrash ClientCrashReport
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("ok") })
	a := New(
		mux,
		WithTelemetry("",
			WithOnClientCrash(func(r ClientCrashReport) { gotCrash = r }),
		),
	)
	h := a.Handler(WithLogger(logger))

	// 1. fwlog envelope: {"type":"logs","records":[...]}
	fwlogBody := `{"type":"logs","records":[{"time":"2026-12-18T21:00:00Z","level":"WARN","msg":"quota near limit","requestId":"req-fwlog-1","sessionId":"sess-9","buildHash":"h9","route":"/settings","pct":92}]}`
	req := httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(fwlogBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("fwlog logs envelope status = %d, want 204", rec.Code)
	}
	var m map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(logBuf.Bytes()), &m); err != nil {
		t.Fatalf("invalid json log: %v (%s)", err, logBuf.String())
	}
	if m["level"] != "WARN" || m["msg"] != "quota near limit" || m["source"] != "client" || m["request_id"] != "req-fwlog-1" || m["session_id"] != "sess-9" || m["route"] != "/settings" || m["build_hash"] != "h9" {
		t.Errorf("unexpected fwlog record: %+v", m)
	}

	// 2. LoaderJS crash beacon with structured recentActions objects
	crashBody := `{"type":"crash","fwCode":"FW-RUNTIME-EXIT","code":2,"error":"exit 2","stack":"wasm-function[1]","buildHash":"h9","requestId":"req-crash-1","route":"/app","recentActions":[{"kind":"click","target":"button#save","ts":1700000000},{"kind":"keydown","target":"input[data-testid=\"q\"]","ts":1700000001}]}`
	req2 := httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(crashBody))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNoContent {
		t.Fatalf("loader crash beacon status = %d, want 204 (body=%q)", rec2.Code, rec2.Body.String())
	}
	if len(gotCrash.RecentActions) != 2 || gotCrash.RecentActions[0] != "click button#save" || gotCrash.RecentActions[1] != `keydown input[data-testid="q"]` {
		t.Errorf("unexpected normalized RecentActions: %#v", gotCrash.RecentActions)
	}
}
