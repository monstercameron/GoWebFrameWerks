//go:build !js || !wasm

package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/buildskew"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type coverStubBatchPoster struct {
	post func(ctx context.Context, endpoint string, body []byte) ([]byte, error)
	call func(ctx context.Context, procName string, kind ProcedureKind, codec Codec, in any, outPtr any) error
}

func (s *coverStubBatchPoster) PostBatch(ctx context.Context, endpoint string, body []byte) ([]byte, error) {
	return s.post(ctx, endpoint, body)
}

func (s *coverStubBatchPoster) Call(ctx context.Context, procName string, kind ProcedureKind, codec Codec, in any, outPtr any) error {
	if s.call != nil {
		return s.call(ctx, procName, kind, codec, in, outPtr)
	}
	return errors.New("unexpected Call")
}

func TestBatchClientErrorAndAdapterPaths(t *testing.T) {
	t.Run("normalizeBatchClientOptions fills defaults", func(t *testing.T) {
		norm := normalizeBatchClientOptions(BatchClientOptions{})
		if norm.Endpoint != defaultBatchEndpoint || norm.Window != defaultBatchWindow || norm.MaxBatchSize != defaultBatchClientMaxSize {
			t.Fatalf("defaults: got %+v", norm)
		}
	})

	t.Run("decodeBatchHTTPError and batchStatusCode table", func(t *testing.T) {
		tests := []struct {
			status   int
			body     string
			wantCode string
		}{
			{400, "", string(errcode.RPCBadRequest)},
			{403, "", string(errcode.RPCCSRF)},
			{413, "", string(errcode.RPCTooLarge)},
			{504, "", string(errcode.RPCTimeout)},
			{500, "", string(errcode.RPCInternal)},
			{422, `{"code":"invalid","message":"bad field"}`, "invalid"},
		}
		for _, tc := range tests {
			err := decodeBatchHTTPError(tc.status, []byte(tc.body))
			var se *StatusError
			if !errors.As(err, &se) {
				t.Fatalf("status %d: expected *StatusError, got %T", tc.status, err)
			}
			if se.Status != tc.status || se.Code != tc.wantCode {
				t.Fatalf("status %d: got (status=%d, code=%q), want (%d, %q)", tc.status, se.Status, se.Code, tc.status, tc.wantCode)
			}
		}
		// Item error fallback when body is empty and Error is empty
		ie := decodeBatchItemError(batchClientResponse{ID: "1", Status: 413})
		var se *StatusError
		if !errors.As(ie, &se) || se.Code != string(errcode.RPCTooLarge) || se.Message != "rpc request failed" {
			t.Fatalf("decodeBatchItemError fallback: got %+v", ie)
		}
	})

	t.Run("NewBatchTransport BatchPoster, nil guards, and non-unary delegation", func(t *testing.T) {
		var nilBT *BatchTransport
		assertErrCode(t, nilBT.Call(context.Background(), "p", KindQuery, nil, nil, nil), errcode.RPCBadRequest)

		noBase := NewBatchTransport(nil, BatchClientOptions{})
		assertErrCode(t, noBase.Call(context.Background(), "s", KindStream, nil, nil, nil), errcode.RPCBadRequest)

		delegated := false
		posterErr := errors.New("poster down")
		bp := &coverStubBatchPoster{
			call: func(_ context.Context, _ string, kind ProcedureKind, _ Codec, _ any, _ any) error {
				delegated = kind == KindStream
				return nil
			},
			post: func(_ context.Context, _ string, raw []byte) ([]byte, error) {
				if strings.Contains(string(raw), `"fail"`) {
					return nil, posterErr
				}
				if strings.Contains(string(raw), `"bad_json"`) {
					return []byte("{not-json"), nil
				}
				if strings.Contains(string(raw), `"missing"`) {
					return []byte(`[{"id":"999","status":200,"body":"ok"}]`), nil
				}
				var reqs []batchClientRequest
				_ = json.Unmarshal(raw, &reqs)
				resps := make([]batchClientResponse, len(reqs))
				for i, r := range reqs {
					resps[i] = batchClientResponse{ID: r.ID, Status: 200, Body: r.Input}
				}
				return json.Marshal(resps)
			},
		}
		bt := NewBatchTransport(bp, BatchClientOptions{Window: 5 * time.Millisecond, MaxBatchSize: 1})

		if err := bt.Call(context.Background(), "s", KindStream, nil, nil, nil); err != nil || !delegated {
			t.Fatalf("non-unary delegation: err=%v delegated=%v", err, delegated)
		}
		assertErrCode(t, bt.Call(context.Background(), "p", KindQuery, nil, make(chan int), nil), errcode.RPCBadRequest)

		// Empty input coerced to null in enqueue
		if body, err := bt.bc.enqueue(context.Background(), "p", nil); err != nil || string(body) != "null" {
			t.Fatalf("empty input coercion: got (%s, %v), want (null, nil)", body, err)
		}
		// Poster error propagated
		if err := bt.Call(context.Background(), "p", KindQuery, nil, "fail", nil); !errors.Is(err, posterErr) {
			t.Fatalf("poster error: got %v, want %v", err, posterErr)
		}
		// Bad JSON batch response returns RPCBadRequest
		assertErrCode(t, bt.Call(context.Background(), "p", KindQuery, nil, "bad_json", nil), errcode.RPCBadRequest)
		// Missing item ID returns RPCInternal
		assertErrCode(t, bt.Call(context.Background(), "p", KindQuery, nil, "missing", nil), errcode.RPCInternal)
		// Response decode error
		var num int
		assertErrCode(t, bt.Call(context.Background(), "p", KindQuery, nil, "not_an_int", &num), errcode.RPCBadRequest)
		// Pre-canceled context returns context.Canceled
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := bt.Call(cctx, "p", KindQuery, nil, "hi", nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-canceled call: got %v, want context.Canceled", err)
		}
	})

	t.Run("dispatch handles non-2xx HTTP status and all-canceled batch", func(t *testing.T) {
		bc := newBatchCoalescer(BatchClientOptions{}, func(context.Context, string, []byte) (transportResponse, error) {
			return transportResponse{StatusCode: http.StatusTooManyRequests, Body: []byte(`{"code":"rate_limited","message":"slow down"}`)}, nil
		})
		item := &batchItem{id: "1", procName: "p", rawIn: []byte("null"), ctx: context.Background(), done: make(chan batchItemResult, 1)}
		bc.dispatch([]*batchItem{item})
		res := <-item.done
		var se *StatusError
		if !errors.As(res.err, &se) || se.Status != http.StatusTooManyRequests || se.Code != "rate_limited" {
			t.Fatalf("non-2xx dispatch error: got %+v", res.err)
		}

		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		bc2 := newBatchCoalescer(BatchClientOptions{}, func(context.Context, string, []byte) (transportResponse, error) {
			t.Fatalf("poster must not run when all items are canceled")
			return transportResponse{}, nil
		})
		item2 := &batchItem{id: "2", procName: "p", rawIn: []byte("null"), ctx: cctx, done: make(chan batchItemResult, 1)}
		bc2.dispatch([]*batchItem{item2})
		if res2 := <-item2.done; !errors.Is(res2.err, context.Canceled) {
			t.Fatalf("canceled dispatch: got %v, want context.Canceled", res2.err)
		}
		bc2.flush() // empty flush is safe no-op
	})
}

func TestLoadShedRateLimitResilienceAndVersionEdgePaths(t *testing.T) {
	t.Run("ConcurrencyLimiter defaults, nil receivers, and Wrap error mapping", func(t *testing.T) {
		var nilLim *ConcurrencyLimiter
		rel, err := nilLim.Acquire(context.Background())
		if err != nil {
			t.Fatalf("nil Acquire: %v", err)
		}
		rel()
		if nilLim.InFlight() != 0 {
			t.Fatalf("nil InFlight: got %d, want 0", nilLim.InFlight())
		}
		if nilLim.Wrap(http.NotFoundHandler()) == nil {
			t.Fatalf("nil Wrap should return next handler")
		}
		next := HandlerFunc(func(context.Context, *Call, any) (any, error) { return "ok", nil })
		if out, err := nilLim.Middleware()(next)(context.Background(), &Call{}, nil); err != nil || out != "ok" {
			t.Fatalf("nil Middleware: got (%v, %v)", out, err)
		}

		lim := NewConcurrencyLimiter(ConcurrencyConfig{MaxInFlight: 0, MaxQueue: -1, RetryAfterSec: 0})
		if cap(lim.sem) != defaultMaxInFlight || lim.maxQueue != 0 || lim.retryAfterSec != 1 {
			t.Fatalf("defaults: sem=%d maxQueue=%d retry=%d", cap(lim.sem), lim.maxQueue, lim.retryAfterSec)
		}
		if lim.Wrap(nil) != nil {
			t.Fatalf("Wrap(nil) should return nil")
		}

		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(cctx)
		rec := httptest.NewRecorder()
		lim.Wrap(http.NotFoundHandler()).ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestTimeout {
			t.Fatalf("canceled Wrap status: got %d, want 408", rec.Code)
		}

		dctx, dcancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer dcancel()
		req2 := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(dctx)
		rec2 := httptest.NewRecorder()
		lim.Wrap(http.NotFoundHandler()).ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusServiceUnavailable || rec2.Header().Get("Retry-After") != "1" {
			t.Fatalf("expired Wrap: got (%d, Retry-After=%q), want (503, 1)", rec2.Code, rec2.Header().Get("Retry-After"))
		}

		// Queue wait canceled by caller
		one := NewConcurrencyLimiter(ConcurrencyConfig{MaxInFlight: 1, MaxQueue: 1, QueueTimeout: 5 * time.Second})
		hold, err := one.Acquire(context.Background())
		if err != nil {
			t.Fatalf("hold Acquire: %v", err)
		}
		defer hold()
		qctx, qcancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, aerr := one.Acquire(qctx)
			done <- aerr
		}()
		qcancel()
		if aerr := <-done; !errors.Is(aerr, context.Canceled) {
			t.Fatalf("queued cancel: got %v, want context.Canceled", aerr)
		}
	})

	t.Run("RateLimiter nil receivers and nil headers", func(t *testing.T) {
		var nilRL *RateLimiter
		if ok, _ := nilRL.Allow("k"); !ok {
			t.Fatalf("nil Allow should allow")
		}
		if nilRL.Len() != 0 {
			t.Fatalf("nil Len: got %d, want 0", nilRL.Len())
		}
		if nilRL.Wrap(http.NotFoundHandler()) == nil {
			t.Fatalf("nil Wrap should return next")
		}
		next := HandlerFunc(func(context.Context, *Call, any) (any, error) { return "ok", nil })
		if out, err := nilRL.Middleware()(next)(context.Background(), &Call{}, nil); err != nil || out != "ok" {
			t.Fatalf("nil Middleware: got (%v, %v)", out, err)
		}

		rl := NewRateLimiter(RateLimitConfig{RatePerSec: 1, Burst: 1})
		rl.now = nil
		if ok, _ := rl.Allow("ip"); !ok {
			t.Fatalf("Allow with nil now clock should succeed")
		}
		if _, err := rl.Middleware()(next)(context.Background(), &Call{Name: "p"}, nil); err != nil {
			t.Fatalf("first nil-header call should be allowed, got %v", err)
		}
		// Second call with same nil headers hits limit
		_, err := rl.Middleware()(next)(context.Background(), &Call{Name: "p"}, nil)
		var se *StatusError
		if !errors.As(err, &se) || se.Status != http.StatusTooManyRequests {
			t.Fatalf("rate limit middleware: got %v, want 429 StatusError", err)
		}
	})

	t.Run("CircuitBreaker and RetryBudget nil and default edge paths", func(t *testing.T) {
		states := []struct {
			s    BreakerState
			want string
		}{
			{BreakerClosed, "closed"},
			{BreakerOpen, "open"},
			{BreakerHalfOpen, "half-open"},
			{BreakerState(99), "unknown"},
		}
		for _, tc := range states {
			if got := tc.s.String(); got != tc.want {
				t.Fatalf("BreakerState(%d).String(): got %q, want %q", tc.s, got, tc.want)
			}
		}

		var nilCB *CircuitBreaker
		if !nilCB.Allow() || nilCB.State() != BreakerClosed {
			t.Fatalf("nil CircuitBreaker should allow and report closed")
		}
		nilCB.RecordSuccess()
		nilCB.RecordFailure()

		cb := NewCircuitBreaker(BreakerConfig{})
		if cb.failureThreshold != 5 || cb.resetTimeout != 30*time.Second || cb.halfOpenMax != 1 {
			t.Fatalf("CircuitBreaker defaults: %+v", cb)
		}
		baseTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		cur := baseTime
		cb.now = func() time.Time { return cur }
		for i := 0; i < 5; i++ {
			cb.RecordFailure()
		}
		cur = baseTime.Add(10 * time.Second)
		cb.RecordFailure() // extends openedAt while open
		if cb.State() != BreakerOpen || !cb.openedAt.Equal(cur) {
			t.Fatalf("open RecordFailure did not refresh openedAt: state=%v openedAt=%v", cb.State(), cb.openedAt)
		}

		var nilRB *RetryBudget
		nilRB.RecordRequest()
		if !nilRB.AllowRetry() {
			t.Fatalf("nil RetryBudget should allow retry")
		}
		rb := NewRetryBudget(BudgetConfig{Window: 500 * time.Microsecond, MinRetriesPerSec: -1, RetryRatio: 0})
		if rb.numBuckets != 1 || rb.minRetriesPerSec != 0 || rb.retryRatio != 0.2 {
			t.Fatalf("RetryBudget clamping: buckets=%d min=%v ratio=%v", rb.numBuckets, rb.minRetriesPerSec, rb.retryRatio)
		}
	})

	t.Run("version_mismatch nil and edge paths", func(t *testing.T) {
		var nilClient *Client
		if got := nilClient.BuildVersion(); got != "" {
			t.Fatalf("nil Client.BuildVersion: got %q, want empty", got)
		}
		c := NewClient(WithClientBuildVersion("  v2  "))
		if got := c.BuildVersion(); got != "v2" {
			t.Fatalf("BuildVersion: got %q, want v2", got)
		}
		ctx := WithClient(nil, nil)
		if clientFromCtx(ctx) != nil || clientBuildFromContext(nil) != "" {
			t.Fatalf("expected nil client and empty build from empty/nil context")
		}
		ctx = WithBuildVersion(nil, "  override  ")
		if got := clientBuildFromContext(ctx); got != "override" {
			t.Fatalf("WithBuildVersion override: got %q, want override", got)
		}
		if stop := OnBuildUpdate(nil, nil); stop != nil {
			stop()
		}
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if stop := OnBuildUpdate(cctx, func(BuildUpdateInfo) {}); stop != nil {
			stop()
		}
		rctx, owner := rx.NewRootContext(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		owner.Dispose()
		if stop := OnBuildUpdate(rctx, func(BuildUpdateInfo) {}); stop != nil {
			stop()
		}
	})
}

func TestTransportTraceMetricsAndInterceptorEdgePaths(t *testing.T) {
	t.Run("native transport helpers and error branches", func(t *testing.T) {
		ctx := WithBaseURL(nil, "http://example.com/")
		if u, ok := resolveBaseURL(ctx); !ok || u != "http://example.com" {
			t.Fatalf("WithBaseURL trim: got (%q, %v)", u, ok)
		}
		if _, ok := resolveBaseURL(nil); ok {
			t.Fatalf("resolveBaseURL(nil) should be false")
		}
		_ = WithHTTPClient(nil, nil)

		if got := copyNativeHeaders(nil); got != nil {
			t.Fatalf("copyNativeHeaders(nil): got %v, want nil", got)
		}
		hdrs := copyNativeHeaders(http.Header{"X-Multi": {"a", "b"}, "X-One": {"1"}})
		if hdrs["X-Multi"] != "a, b" || hdrs["X-One"] != "1" {
			t.Fatalf("copyNativeHeaders: got %v", hdrs)
		}

		// callTransport missing baseURL
		m := &procMeta{name: "p", kind: KindQuery, codec: defaultCodec}
		assertErrCode(t, callTransport(context.Background(), m, []byte("null"), nil), errcode.RPCBadRequest)

		// callTransport interceptor returning nil response
		cNil := NewClient(WithClientInterceptor(func(context.Context, *ClientRequest, ClientInvoker) (*ClientResponse, error) {
			return nil, nil
		}))
		nilICCtx := WithClient(WithBaseURL(context.Background(), "http://example.com"), cNil)
		assertErrCode(t, callTransport(nilICCtx, m, []byte("null"), nil), errcode.RPCInternal)

		// subscribeTransport missing baseURL
		errCh := make(chan error, 1)
		subscribeTransport(context.Background(), m, []byte("null"), nil, nil, func(err error) { errCh <- err })
		assertErrCode(t, <-errCh, errcode.RPCBadRequest)

		// subscribeTransport interceptor returning nil response and error
		icErr := errors.New("stream blocked")
		cStreamErr := NewClient(WithClientInterceptor(func(_ context.Context, req *ClientRequest, _ ClientInvoker) (*ClientResponse, error) {
			if req.Procedure == "nil_resp" {
				return nil, nil
			}
			return nil, icErr
		}))
		sCtx := WithClient(WithBaseURL(context.Background(), "http://example.com"), cStreamErr)
		subscribeTransport(sCtx, &procMeta{name: "nil_resp", kind: KindStream, codec: defaultCodec}, []byte("null"), nil, nil, func(err error) { errCh <- err })
		assertErrCode(t, <-errCh, errcode.RPCInternal)
		subscribeTransport(sCtx, &procMeta{name: "err_resp", kind: KindStream, codec: defaultCodec}, []byte("null"), nil, nil, func(err error) { errCh <- err })
		if err := <-errCh; !errors.Is(err, icErr) {
			t.Fatalf("subscribeTransport interceptor err: got %v, want %v", err, icErr)
		}

		// uploadTransport missing baseURL and nil file skipped
		assertErrCode(t, uploadTransport(context.Background(), "/up", "/up", nil, nil, nil, nil), errcode.RPCBadRequest)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()
		var out map[string]bool
		if err := uploadTransport(WithBaseURL(context.Background(), srv.URL), "/up", "/up", nil, []MultipartFile{{Field: "f", Body: nil}}, nil, &out); err != nil || !out["ok"] {
			t.Fatalf("uploadTransport nil file body: got (%v, %v)", out, err)
		}

		// postBatchTransport missing baseURL
		_, err := postBatchTransport(context.Background(), "/_rpc/batch", []byte("[]"))
		assertErrCode(t, err, errcode.RPCBadRequest)

		// syncRevalidateHeader & readSSRRevalidateTags nil/flushed guards
		syncRevalidateHeader(nil, []string{"a"})
		syncRevalidateHeader(context.Background(), []string{"a"})
		if tags := readSSRRevalidateTags(nil); tags != nil {
			t.Fatalf("readSSRRevalidateTags(nil): got %v, want nil", tags)
		}
		if tags := readSSRRevalidateTags(context.Background()); tags != nil {
			t.Fatalf("readSSRRevalidateTags(bg): got %v, want nil", tags)
		}
		buf := NewSSRHeaderBuffer()
		hctx := WithSSRHeaders(context.Background(), buf, "example.com")
		syncRevalidateHeader(hctx, []string{"users", "posts"})
		if got := readSSRRevalidateTags(hctx); len(got) != 2 {
			t.Fatalf("readSSRRevalidateTags: got %v, want 2 tags", got)
		}
		buf.FlushTo(http.Header{})
		syncRevalidateHeader(hctx, []string{"after"})
		if got := readSSRRevalidateTags(hctx); len(got) != 2 {
			t.Fatalf("syncRevalidateHeader after flush modified tags: got %v", got)
		}
	})

	t.Run("trace, deadline, and metrics edge paths", func(t *testing.T) {
		if _, ok := ParseTraceparent("too-short"); ok {
			t.Fatalf("short traceparent should fail")
		}
		if _, ok := ParseTraceparent("ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"); ok {
			t.Fatalf("version ff traceparent should fail")
		}
		if _, ok := ParseTraceparent("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-extra"); ok {
			t.Fatalf("version 00 extra segment should fail")
		}
		if _, ok := ParseTraceparent("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-ZZ"); ok {
			t.Fatalf("uppercase hex flags should fail")
		}
		if got := FormatTraceparent(TraceContext{}); got != "" {
			t.Fatalf("FormatTraceparent invalid: got %q, want empty", got)
		}
		child := (TraceContext{}).ChildSpan()
		if !child.Valid() {
			t.Fatalf("ChildSpan on invalid TraceContext should mint valid trace")
		}
		if _, ok := TraceFromContext(nil); ok {
			t.Fatalf("TraceFromContext(nil) should be false")
		}
		_ = WithTraceContext(nil, child)
		if rem, ok := DeadlineRemaining(nil); ok || rem != 0 {
			t.Fatalf("DeadlineRemaining(nil): got (%v, %v)", rem, ok)
		}
		if rem, ok := DeadlineRemaining(context.Background()); ok || rem != 0 {
			t.Fatalf("DeadlineRemaining(bg): got (%v, %v)", rem, ok)
		}
		ectx, ecancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer ecancel()
		if rem, ok := DeadlineRemaining(ectx); !ok || rem != 0 {
			t.Fatalf("DeadlineRemaining(expired): got (%v, %v), want (0, true)", rem, ok)
		}

		if WrapTraceHTTP(nil) != nil || WrapDeadlineHTTP(nil, time.Second) != nil {
			t.Fatalf("Wrap*(nil) should return nil")
		}
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set(DeadlineHeader, "0")
		rec := httptest.NewRecorder()
		WrapDeadlineHTTP(http.NotFoundHandler(), time.Second).ServeHTTP(rec, req)
		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("WrapDeadlineHTTP expired: got %d, want 504", rec.Code)
		}

		var nilMetrics *MetricsRegistry
		if nilMetrics.Snapshot() != nil {
			t.Fatalf("nil MetricsRegistry.Snapshot should be nil")
		}
		m := NewMetricsRegistry()
		c := m.getOrCreate("")
		if c == nil || m.getOrCreate("unknown") != c {
			t.Fatalf("empty proc name should map to unknown")
		}
		if got := escapePromLabel("a\\b\"c\nd"); got != `a\\b\"c\nd` {
			t.Fatalf("escapePromLabel: got %q", got)
		}
	})

	t.Run("interceptor helpers edge paths", func(t *testing.T) {
		var nilClient *Client
		nilClient.Use(HeaderInterceptor(nil))

		if got := procedureKindString(KindUpload); got != "upload" {
			t.Fatalf("KindUpload string: got %q, want upload", got)
		}
		if got := procedureKindString(ProcedureKind(99)); got != "query" {
			t.Fatalf("unknown kind string: got %q, want query", got)
		}
		if got := headerGetFold(nil, "X-A"); got != "" {
			t.Fatalf("headerGetFold(nil): got %q, want empty", got)
		}
		if got := headerGetFold(map[string]string{"x-a": "1"}, "X-A"); got != "1" {
			t.Fatalf("headerGetFold case-insensitive: got %q, want 1", got)
		}

		var seenHeaders map[string]string
		invoke := func(_ context.Context, r *ClientRequest) (*ClientResponse, error) {
			seenHeaders = r.Headers
			return &ClientResponse{StatusCode: 200}, nil
		}
		ic := []ClientInterceptor{
			nil,
			AuthHeaderInterceptor(func(context.Context) string { return "tok" }),
			HeaderInterceptor(nil),
			HeaderInterceptor(map[string]string{"X-App": "fw"}),
		}
		_, err := runClientInterceptors(context.Background(), ic, &ClientRequest{}, invoke)
		if err != nil {
			t.Fatalf("runClientInterceptors: %v", err)
		}
		if seenHeaders["Authorization"] != "Bearer tok" || seenHeaders["X-App"] != "fw" {
			t.Fatalf("seenHeaders: got %v", seenHeaders)
		}
	})
}
