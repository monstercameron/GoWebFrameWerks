//go:build !js || !wasm

package rpc_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func TestBatchClientCoalescesFiveConcurrentCallsIntoOneHTTPRequest(t *testing.T) {
	reg := rpc.NewRegistry()
	double := rpc.Query[int, int](reg, "math.double")
	rpc.Handle(reg, double, func(_ context.Context, n int) (int, error) {
		return n * 2, nil
	})

	var httpCalls atomic.Int32
	batchHandler := rpc.BatchHandler(reg, rpc.BatchOptions{})
	mux := http.NewServeMux()
	mux.Handle("/_rpc/batch", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls.Add(1)
		batchHandler.ServeHTTP(w, r)
	}))

	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := rpc.NewClient(rpc.WithBatching(rpc.BatchClientOptions{
		Endpoint:     "/_rpc/batch",
		Window:       25 * time.Millisecond,
		MaxBatchSize: 20,
	}))
	ctx := rpc.WithClient(rpc.WithBaseURL(context.Background(), srv.URL), client)

	const n = 5
	results := make([]int, n)
	errs := make([]error, n)

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			results[idx], errs[idx] = double.Call(ctx, idx+1)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("call %d returned error: %v", i, errs[i])
		}
		if results[i] != (i+1)*2 {
			t.Fatalf("call %d: expected %d, got %d", i, (i+1)*2, results[i])
		}
	}
	if got := httpCalls.Load(); got != 1 {
		t.Fatalf("expected 5 concurrent RPC calls to merge into 1 HTTP request, got %d", got)
	}
}

// inProcessBatchPoster delivers batch POST bodies straight to a handler, with
// no socket, so a test can run inside a synctest bubble and drive the batch
// window with the fake clock.
type inProcessBatchPoster struct {
	handler http.Handler
	calls   atomic.Int32
}

func (p *inProcessBatchPoster) Call(context.Context, string, rpc.ProcedureKind, rpc.Codec, any, any) error {
	return errors.New("inProcessBatchPoster only carries batch posts")
}

func (p *inProcessBatchPoster) PostBatch(ctx context.Context, endpoint string, body []byte) ([]byte, error) {
	p.calls.Add(1)
	req := httptest.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	p.handler.ServeHTTP(rec, req)
	return rec.Body.Bytes(), nil
}

func TestBatchTransportPerCallCancelDoesNotCancelSiblings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := rpc.NewRegistry()
		slow := rpc.Query[string, string](reg, "echo.slow")
		rpc.Handle(reg, slow, func(_ context.Context, s string) (string, error) {
			time.Sleep(15 * time.Millisecond)
			return "ok:" + s, nil
		})

		poster := &inProcessBatchPoster{handler: rpc.BatchHandler(reg, rpc.BatchOptions{})}
		bt := rpc.NewBatchTransport(poster, rpc.BatchClientOptions{
			Endpoint:     "/_rpc/batch",
			Window:       20 * time.Millisecond,
			MaxBatchSize: 20,
		})
		baseCtx := rpc.WithTransport(context.Background(), bt.Call)

		cancelCtx, cancel := context.WithCancel(baseCtx)
		var wg sync.WaitGroup
		var cancelledErr error
		var okVal string
		var okErr error

		wg.Add(2)
		go func() {
			defer wg.Done()
			_, cancelledErr = slow.Call(cancelCtx, "first")
		}()
		go func() {
			defer wg.Done()
			okVal, okErr = slow.Call(baseCtx, "second")
		}()

		// Both callers are parked in the open batch window once the bubble is idle.
		synctest.Wait()
		cancel()
		wg.Wait()

		if !errors.Is(cancelledErr, context.Canceled) {
			t.Fatalf("expected cancelled caller to get context.Canceled, got %v", cancelledErr)
		}
		if okErr != nil || okVal != "ok:second" {
			t.Fatalf("expected sibling call to succeed with ok:second, got %q / %v", okVal, okErr)
		}
		if got := poster.calls.Load(); got != 1 {
			t.Fatalf("expected 1 batch HTTP request, got %d", got)
		}
	})
}

func TestBatchTransportMaxBatchSizeFlushesImmediately(t *testing.T) {
	reg := rpc.NewRegistry()
	inc := rpc.Query[int, int](reg, "math.inc")
	rpc.Handle(reg, inc, func(_ context.Context, n int) (int, error) {
		return n + 1, nil
	})

	var httpCalls atomic.Int32
	batchHandler := rpc.BatchHandler(reg, rpc.BatchOptions{})
	mux := http.NewServeMux()
	mux.Handle("/_rpc/batch", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls.Add(1)
		batchHandler.ServeHTTP(w, r)
	}))

	srv := httptest.NewServer(mux)
	defer srv.Close()

	bt := rpc.NewBatchTransport(nil, rpc.BatchClientOptions{
		Endpoint:     "/_rpc/batch",
		Window:       2 * time.Second, // very long window proves MaxBatchSize triggers flush
		MaxBatchSize: 3,
	})
	ctx := rpc.WithTransport(rpc.WithBaseURL(context.Background(), srv.URL), bt.Call)

	start := time.Now()
	var wg sync.WaitGroup
	errs := make([]error, 3)
	vals := make([]int, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			vals[idx], errs[idx] = inc.Call(ctx, idx)
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(start)

	if elapsed > 500*time.Millisecond {
		t.Fatalf("expected immediate flush at MaxBatchSize, took %v", elapsed)
	}
	for i := 0; i < 3; i++ {
		if errs[i] != nil || vals[i] != i+1 {
			t.Fatalf("item %d: got %d / %v", i, vals[i], errs[i])
		}
	}
	if got := httpCalls.Load(); got != 1 {
		t.Fatalf("expected 1 batch HTTP request, got %d", got)
	}
}

func TestBatchTransportItemErrorDoesNotBreakSiblings(t *testing.T) {
	reg := rpc.NewRegistry()
	check := rpc.Query[int, int](reg, "check.val")
	rpc.Handle(reg, check, func(_ context.Context, n int) (int, error) {
		if n < 0 {
			return 0, &rpc.StatusError{Status: 400, Code: "bad_val", Message: "negative"}
		}
		return n * 10, nil
	})

	srv := httptest.NewServer(rpc.BatchHandler(reg, rpc.BatchOptions{}))
	defer srv.Close()

	client := rpc.NewClient(rpc.WithBatching(rpc.BatchClientOptions{
		Endpoint:     "/",
		Window:       15 * time.Millisecond,
		MaxBatchSize: 10,
	}))
	ctx := rpc.WithClient(rpc.WithBaseURL(context.Background(), srv.URL), client)

	var wg sync.WaitGroup
	var okVal int
	var okErr, badErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		okVal, okErr = check.Call(ctx, 4)
	}()
	go func() {
		defer wg.Done()
		_, badErr = check.Call(ctx, -1)
	}()
	wg.Wait()

	if okErr != nil || okVal != 40 {
		t.Fatalf("expected ok call 40/nil, got %d/%v", okVal, okErr)
	}
	var se *rpc.StatusError
	if !errors.As(badErr, &se) || se.Status != 400 {
		t.Fatalf("expected 400 StatusError for bad item, got %v", badErr)
	}
}
