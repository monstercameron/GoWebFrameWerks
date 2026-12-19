//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestBugfixAcceptsJSONQualityFactor(t *testing.T) {
	cases := []struct {
		name    string
		headers []string
		want    bool
	}{
		{name: "empty header", headers: nil, want: false},
		{name: "explicit q=0 rejected", headers: []string{"application/json;q=0"}, want: false},
		{name: "explicit q=0.0 rejected", headers: []string{"application/json; q=0.0"}, want: false},
		{name: "explicit q=0.00 rejected", headers: []string{"application/json; q=0.00"}, want: false},
		{name: "explicit q=0.000 rejected", headers: []string{"application/json; q=0.000"}, want: false},
		{name: "uppercase Q=0 rejected", headers: []string{"application/json; Q=0"}, want: false},
		{name: "q=0 with other params rejected", headers: []string{"application/json; charset=utf-8; q=0"}, want: false},
		{name: "text/html and json q=0 rejected", headers: []string{"text/html, application/json;q=0"}, want: false},
		{name: "json q=0 with wildcard rejected", headers: []string{"application/json;q=0, */*;q=0.8"}, want: false},
		{name: "negative q rejected", headers: []string{"application/json;q=-0.5"}, want: false},
		{name: "q above 1 rejected", headers: []string{"application/json;q=1.5"}, want: false},
		{name: "q=1.001 rejected", headers: []string{"application/json;q=1.001"}, want: false},
		{name: "non-numeric q rejected", headers: []string{"application/json;q=abc"}, want: false},
		{name: "NaN q rejected", headers: []string{"application/json;q=NaN"}, want: false},
		{name: "q=0.001 accepted", headers: []string{"application/json;q=0.001"}, want: true},
		{name: "q=0.9 accepted", headers: []string{"application/json; q=0.9"}, want: true},
		{name: "q=1 accepted", headers: []string{"application/json; q=1"}, want: true},
		{name: "q=1.000 accepted", headers: []string{"application/json; q=1.000"}, want: true},
		{name: "omitted q defaults to 1", headers: []string{"application/json"}, want: true},
		{name: "case-insensitive media type with positive q", headers: []string{"text/html, APPLICATION/JSON; q=0.5"}, want: true},
		{name: "multiple Accept headers with q=0 rejected", headers: []string{"text/html", "application/json;q=0"}, want: false},
		{name: "multiple Accept headers with positive q accepted", headers: []string{"text/html", "application/json;q=0.5"}, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			for _, h := range tc.headers {
				req.Header.Add("Accept", h)
			}
			if got := acceptsJSON(req); got != tc.want {
				t.Fatalf("acceptsJSON(%v): got %v, want %v", tc.headers, got, tc.want)
			}
		})
	}

	t.Run("HandleForm honors q=0 by redirecting instead of returning JSON", func(t *testing.T) {
		reg := NewRegistry()
		proc := DefineForm[string, string]("bugfix.form.q0", WithFormRedirect("/done"))
		h := HandleForm(
			reg,
			proc,
			func(values map[string][]string) (string, error) { return firstFormValue(values, "v"), nil },
			func(_ context.Context, in string) (string, error) { return "ok:" + in, nil },
		)

		form := url.Values{"v": {"hello"}}
		req := httptest.NewRequest(http.MethodPost, proc.Endpoint, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json;q=0")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("HandleForm status with q=0: got %d, want %d", rec.Code, http.StatusSeeOther)
		}
		if loc := rec.Header().Get("Location"); loc != "/done" {
			t.Fatalf("HandleForm Location with q=0: got %q, want %q", loc, "/done")
		}
	})
}

func TestBugfixParseDeadlineBudgetOverflowClamp(t *testing.T) {
	maxDur := time.Duration(math.MaxInt64)
	cases := []struct {
		name       string
		header     string
		maxTimeout time.Duration
		want       time.Duration
		wantHas    bool
		wantExp    bool
	}{
		{
			name:       "max non-overflowing ms",
			header:     "9223372036854",
			maxTimeout: 0,
			want:       9223372036854 * time.Millisecond,
			wantHas:    true,
		},
		{
			name:       "overflow ms clamped to maxTimeout",
			header:     "9223372036855",
			maxTimeout: 5 * time.Second,
			want:       5 * time.Second,
			wantHas:    true,
		},
		{
			name:       "overflow ms without maxTimeout clamps to MaxInt64",
			header:     "9223372036855",
			maxTimeout: 0,
			want:       maxDur,
			wantHas:    true,
		},
		{
			name:       "wraparound positive ms clamped to maxTimeout",
			header:     "18446744073710",
			maxTimeout: 5 * time.Second,
			want:       5 * time.Second,
			wantHas:    true,
		},
		{
			name:       "exceeds int64 positive clamped to maxTimeout",
			header:     "99999999999999999999999",
			maxTimeout: 5 * time.Second,
			want:       5 * time.Second,
			wantHas:    true,
		},
		{
			name:       "exceeds int64 negative marks expired",
			header:     "-99999999999999999999999",
			maxTimeout: 5 * time.Second,
			want:       0,
			wantHas:    true,
			wantExp:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, has, exp := parseDeadlineBudget(tc.header, tc.maxTimeout)
			if got != tc.want || has != tc.wantHas || exp != tc.wantExp {
				t.Fatalf("parseDeadlineBudget(%q, %v): got (%v, %v, %v), want (%v, %v, %v)",
					tc.header, tc.maxTimeout, got, has, exp, tc.want, tc.wantHas, tc.wantExp)
			}
			if has && !exp && got < 0 {
				t.Fatalf("parseDeadlineBudget(%q, %v): got negative budget %v", tc.header, tc.maxTimeout, got)
			}
		})
	}
}

// roundTripFunc adapts a function to http.RoundTripper for in-memory synctest
// RPC transports without OS sockets.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// chanSSEReader streams SSE frames from a channel inside a testing/synctest
// bubble so every block is durably tracked by synctest.Wait.
type chanSSEReader struct {
	ctx    context.Context
	ch     <-chan string
	buf    []byte
	closed chan struct{}
	once   sync.Once
}

func newChanSSEReader(ctx context.Context, ch <-chan string) *chanSSEReader {
	return &chanSSEReader{
		ctx:    ctx,
		ch:     ch,
		closed: make(chan struct{}),
	}
}

func (r *chanSSEReader) Read(p []byte) (int, error) {
	if len(r.buf) > 0 {
		n := copy(p, r.buf)
		r.buf = r.buf[n:]
		return n, nil
	}
	select {
	case <-r.closed:
		return 0, io.EOF
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	case frame, ok := <-r.ch:
		if !ok {
			return 0, io.EOF
		}
		r.buf = []byte(frame)
		n := copy(p, r.buf)
		r.buf = r.buf[n:]
		return n, nil
	}
}

func (r *chanSSEReader) Close() error {
	r.once.Do(func() { close(r.closed) })
	return nil
}

func TestBugfixLiveQueryOrderingSynctest(t *testing.T) {
	type liveDelta struct {
		Add int `json:"add"`
	}

	makeTransport := func(
		queryName string,
		streamName string,
		queryRelease <-chan int,
		queryCalls *atomic.Int32,
		deltaCh <-chan string,
	) *http.Client {
		return &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/_fw/rpc/" + queryName:
					queryCalls.Add(1)
					select {
					case <-req.Context().Done():
						return nil, req.Context().Err()
					case val := <-queryRelease:
						raw, err := json.Marshal(val)
						if err != nil {
							return nil, err
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": {"application/json"}},
							Body:       io.NopCloser(bytes.NewReader(raw)),
						}, nil
					}
				case "/_fw/rpc/" + streamName:
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"text/event-stream"}},
						Body:       newChanSSEReader(req.Context(), deltaCh),
					}, nil
				default:
					return &http.Response{
						StatusCode: http.StatusNotFound,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{"code":"not_found"}`)),
					}, nil
				}
			}),
		}
	}

	t.Run("delta_before_initial_snapshot", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			reg := NewRegistry()
			q := Query[string, int](reg, "sync.live.delta_first", WithStaleTime(time.Minute), WithTags("counter"))
			s := Stream[string, liveDelta](reg, "sync.live.delta_first.stream")

			queryRelease := make(chan int)
			deltaCh := make(chan string)
			var queryCalls atomic.Int32

			httpClient := makeTransport(q.Name(), s.Name(), queryRelease, &queryCalls, deltaCh)
			cache := NewQueryCache()
			rootCtx := WithHTTPClient(WithBaseURL(context.Background(), "http://synctest.local"), httpClient)
			ctx, owner := rx.NewRootContext(rootCtx)
			defer owner.Dispose()

			live := UseLiveQuery(
				ctx,
				q,
				s,
				"room",
				func(cur int, d liveDelta) int { return cur + d.Add },
				WithLiveCache(cache),
				WithLiveKeepPrevious[int](true),
			)
			synctest.Wait()

			if got := queryCalls.Load(); got != 1 {
				t.Fatalf("initial query call count: got %d, want 1", got)
			}

			// Deliver stream delta BEFORE the initial snapshot completes.
			deltaCh <- "event: data\ndata: {\"add\":5}\n\n"
			synctest.Wait()

			if got := live.Value(rx.Untracked()); got != 5 {
				t.Fatalf("live value after delta: got %d, want 5", got)
			}
			if !live.IsConnected(rx.Untracked()) {
				t.Fatal("live Connected: got false, want true")
			}

			// Complete the stale initial query snapshot (10).
			queryRelease <- 10
			synctest.Wait()

			if live.IsLoading(rx.Untracked()) {
				t.Fatal("live Loading after initial fetch completed: got true, want false")
			}
			if got := live.Value(rx.Untracked()); got != 5 {
				t.Fatalf("live value after stale snapshot: got %d, want 5", got)
			}

			// Sibling QueryCache reader must observe the newer delta (5), not stale 10,
			// without triggering another server fetch.
			sibVal, err := q.Call(ProvideQueryCache(ctx, cache), "room")
			if err != nil {
				t.Fatalf("sibling q.Call error: got %v, want nil", err)
			}
			if sibVal != 5 {
				t.Fatalf("QueryCache value after stale snapshot: got %d, want 5", sibVal)
			}
			if got := queryCalls.Load(); got != 1 {
				t.Fatalf("sibling read hit network: got %d calls, want 1", got)
			}

			// Explicit Refetch after delta carries a newer version and updates both
			// LiveQueryHandle and QueryCache.
			live.Refetch()
			synctest.Wait()
			queryRelease <- 250
			synctest.Wait()

			if got := live.Value(rx.Untracked()); got != 250 {
				t.Fatalf("live value after Refetch: got %d, want 250", got)
			}
			sibVal, err = q.Call(ProvideQueryCache(ctx, cache), "room")
			if err != nil {
				t.Fatalf("sibling q.Call after Refetch error: got %v, want nil", err)
			}
			if sibVal != 250 {
				t.Fatalf("QueryCache value after Refetch: got %d, want 250", sibVal)
			}
		})
	})

	t.Run("initial_snapshot_before_delta", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			reg := NewRegistry()
			q := Query[string, int](reg, "sync.live.snap_first", WithStaleTime(time.Minute), WithTags("counter"))
			s := Stream[string, liveDelta](reg, "sync.live.snap_first.stream")

			queryRelease := make(chan int)
			deltaCh := make(chan string)
			var queryCalls atomic.Int32

			httpClient := makeTransport(q.Name(), s.Name(), queryRelease, &queryCalls, deltaCh)
			cache := NewQueryCache()
			rootCtx := WithHTTPClient(WithBaseURL(context.Background(), "http://synctest.local"), httpClient)
			ctx, owner := rx.NewRootContext(rootCtx)
			defer owner.Dispose()

			live := UseLiveQuery(
				ctx,
				q,
				s,
				"room",
				func(cur int, d liveDelta) int { return cur + d.Add },
				WithLiveCache(cache),
				WithLiveTags("counter"),
			)
			synctest.Wait()

			// Complete initial snapshot (10) BEFORE any delta arrives.
			queryRelease <- 10
			synctest.Wait()

			if got := live.Value(rx.Untracked()); got != 10 {
				t.Fatalf("live value after initial snapshot: got %d, want 10", got)
			}
			sibVal, err := q.Call(ProvideQueryCache(ctx, cache), "room")
			if err != nil {
				t.Fatalf("sibling q.Call after snapshot error: got %v, want nil", err)
			}
			if sibVal != 10 {
				t.Fatalf("QueryCache value after snapshot: got %d, want 10", sibVal)
			}

			// Now deliver two deltas: they must fold onto 10 and update QueryCache.
			deltaCh <- "event: data\ndata: {\"add\":5}\n\n"
			synctest.Wait()
			deltaCh <- "event: data\ndata: {\"add\":7}\n\n"
			synctest.Wait()

			if got := live.Value(rx.Untracked()); got != 22 {
				t.Fatalf("live value after deltas: got %d, want 22", got)
			}
			sibVal, err = q.Call(ProvideQueryCache(ctx, cache), "room")
			if err != nil {
				t.Fatalf("sibling q.Call after deltas error: got %v, want nil", err)
			}
			if sibVal != 22 {
				t.Fatalf("QueryCache value after deltas: got %d, want 22", sibVal)
			}
			if got := queryCalls.Load(); got != 1 {
				t.Fatalf("queryCalls after cached reads: got %d, want 1", got)
			}

			// Tag invalidation after deltas must trigger a newer-version refetch that
			// updates both LiveQueryHandle and QueryCache.
			cache.InvalidateTags("counter")
			synctest.Wait()
			queryRelease <- 42
			synctest.Wait()

			if got := live.Value(rx.Untracked()); got != 42 {
				t.Fatalf("live value after tag invalidation: got %d, want 42", got)
			}
			sibVal, err = q.Call(ProvideQueryCache(ctx, cache), "room")
			if err != nil {
				t.Fatalf("sibling q.Call after tag invalidation error: got %v, want nil", err)
			}
			if sibVal != 42 {
				t.Fatalf("QueryCache value after tag invalidation: got %d, want 42", sibVal)
			}
		})
	})

	t.Run("delta_during_inflight_refetch_wins", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			reg := NewRegistry()
			q := Query[string, int](reg, "sync.live.refetch_race", WithStaleTime(time.Minute))
			s := Stream[string, liveDelta](reg, "sync.live.refetch_race.stream")

			queryRelease := make(chan int)
			deltaCh := make(chan string)
			var queryCalls atomic.Int32

			httpClient := makeTransport(q.Name(), s.Name(), queryRelease, &queryCalls, deltaCh)
			cache := NewQueryCache()
			rootCtx := WithHTTPClient(WithBaseURL(context.Background(), "http://synctest.local"), httpClient)
			ctx, owner := rx.NewRootContext(rootCtx)
			defer owner.Dispose()

			live := UseLiveQuery(
				ctx,
				q,
				s,
				"room",
				func(cur int, d liveDelta) int { return cur + d.Add },
				WithLiveCache(cache),
				WithLiveKeepPrevious[int](true),
			)
			synctest.Wait()

			queryRelease <- 10
			synctest.Wait()

			// Start Refetch, then deliver a newer delta before Refetch resolves.
			live.Refetch()
			synctest.Wait()

			deltaCh <- "event: data\ndata: {\"add\":3}\n\n"
			synctest.Wait()

			if got := live.Value(rx.Untracked()); got != 13 {
				t.Fatalf("live value after delta during refetch: got %d, want 13", got)
			}

			// Stale in-flight Refetch completes with 99; newer delta (13) must win.
			queryRelease <- 99
			synctest.Wait()

			if got := live.Value(rx.Untracked()); got != 13 {
				t.Fatalf("stale refetch clobbered newer delta: got %d, want 13", got)
			}
			sibVal, err := q.Call(ProvideQueryCache(ctx, cache), "room")
			if err != nil {
				t.Fatalf("sibling q.Call error: got %v, want nil", err)
			}
			if sibVal != 13 {
				t.Fatalf("stale refetch clobbered QueryCache: got %d, want 13", sibVal)
			}
		})
	})

	t.Run("no_dedup_stale_initial_snapshot_does_not_overwrite_delta", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			reg := NewRegistry()
			q := Query[string, int](reg, "sync.live.nodedup", WithStaleTime(time.Minute), WithNoDedup())
			s := Stream[string, liveDelta](reg, "sync.live.nodedup.stream")

			queryRelease := make(chan int)
			deltaCh := make(chan string)
			var queryCalls atomic.Int32

			httpClient := makeTransport(q.Name(), s.Name(), queryRelease, &queryCalls, deltaCh)
			cache := NewQueryCache()
			rootCtx := WithHTTPClient(WithBaseURL(context.Background(), "http://synctest.local"), httpClient)
			ctx, owner := rx.NewRootContext(rootCtx)
			defer owner.Dispose()

			live := UseLiveQuery(
				ctx,
				q,
				s,
				"room",
				func(cur int, d liveDelta) int { return cur + d.Add },
				WithLiveCache(cache),
			)
			synctest.Wait()

			deltaCh <- "event: data\ndata: {\"add\":8}\n\n"
			synctest.Wait()

			queryRelease <- 100
			synctest.Wait()

			if got := live.Value(rx.Untracked()); got != 8 {
				t.Fatalf("live value (noDedup): got %d, want 8", got)
			}
			sibVal, err := q.Call(ProvideQueryCache(ctx, cache), "room")
			if err != nil {
				t.Fatalf("sibling q.Call (noDedup) error: got %v, want nil", err)
			}
			if sibVal != 8 {
				t.Fatalf("QueryCache value (noDedup): got %d, want 8", sibVal)
			}
		})
	})
}
