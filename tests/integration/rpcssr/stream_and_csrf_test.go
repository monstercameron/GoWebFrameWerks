//go:build !js || !wasm

package rpcssr

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type streamEvent struct {
	Seq  int    `json:"seq"`
	Body string `json:"body"`
}

func TestStreamReconnectAndLiveSync(t *testing.T) {
	t.Run("server_last_event_id_resumes_over_http", func(t *testing.T) {
		reg := rpc.NewRegistry()
		events := rpc.Stream[string, streamEvent](reg, "events.feed")
		rpc.HandleStream(reg, events, func(ctx context.Context, _ string, sw *rpc.StreamWriter[streamEvent]) error {
			last := rpc.LastEventID(ctx)
			if last == "" {
				if err := sw.SendWithID("1", streamEvent{Seq: 1, Body: "one"}); err != nil {
					return err
				}
				return sw.SendWithID("2", streamEvent{Seq: 2, Body: "two"})
			}
			if last == "2" {
				if err := sw.SendWithID("3", streamEvent{Seq: 3, Body: "three"}); err != nil {
					return err
				}
				return sw.SendWithID("4", streamEvent{Seq: 4, Body: "four"})
			}
			return rpc.Error(http.StatusBadRequest, "BAD_CURSOR", "unexpected cursor: "+last)
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		readSSE := func(lastEventID string) (string, string) {
			req, err := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/events.feed", bytes.NewReader([]byte(`""`)))
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "text/event-stream")
			if lastEventID != "" {
				req.Header.Set("Last-Event-ID", lastEventID)
			}
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatalf("stream POST error: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("stream status got %d, want %d", resp.StatusCode, http.StatusOK)
			}
			var body strings.Builder
			var seenLastID string
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				line := sc.Text()
				body.WriteString(line)
				body.WriteByte('\n')
				if after, ok := strings.CutPrefix(line, "id:"); ok {
					seenLastID = strings.TrimSpace(after)
				}
			}
			if err := sc.Err(); err != nil {
				t.Fatalf("SSE read error: %v", err)
			}
			return body.String(), seenLastID
		}

		firstBody, cursor := readSSE("")
		if cursor != "2" {
			t.Fatalf("first stream last event id got %q, want %q; body=%s", cursor, "2", firstBody)
		}
		if !strings.Contains(firstBody, `"seq":1`) || !strings.Contains(firstBody, `"seq":2`) {
			t.Fatalf("first stream missing seq 1/2: %s", firstBody)
		}

		secondBody, cursor2 := readSSE(cursor)
		if cursor2 != "4" {
			t.Fatalf("resumed stream last event id got %q, want %q; body=%s", cursor2, "4", secondBody)
		}
		if !strings.Contains(secondBody, `"seq":3`) || !strings.Contains(secondBody, `"seq":4`) {
			t.Fatalf("resumed stream missing seq 3/4: %s", secondBody)
		}
		if strings.Contains(secondBody, `"seq":1`) || strings.Contains(secondBody, `"seq":2`) {
			t.Fatalf("resumed stream replayed old events: %s", secondBody)
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("subscribe_auto_reconnects_with_last_event_id_after_drop", func(t *testing.T) {
		t.Skip("BUG(#9): subscribeTransport ignores SSE id: frames and exits on EOF without reconnecting or sending Last-Event-ID (rpc/transport_native.go:422)")

		var connCount atomic.Int32
		reg := rpc.NewRegistry()
		events := rpc.Stream[string, streamEvent](reg, "events.reconnect")
		rpc.HandleStream(reg, events, func(ctx context.Context, _ string, sw *rpc.StreamWriter[streamEvent]) error {
			if last := rpc.LastEventID(ctx); last != "2" {
				return rpc.Error(http.StatusBadRequest, "BAD_RESUME", "got Last-Event-ID="+last)
			}
			return sw.SendWithID("3", streamEvent{Seq: 3, Body: "resumed"})
		})

		a := app.New(router.New(), app.WithRPC(reg))
		appHandler := a.Handler()
		// First connection writes two SSE frames with id: headers and drops the
		// response (EOF) without sending "event: end"; subsequent connections
		// delegate to the real rpc.HandleStream handler.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if connCount.Add(1) == 1 && r.URL.Path == "/_fw/rpc/events.reconnect" {
				w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("id: 1\nevent: data\ndata: {\"seq\":1,\"body\":\"first\"}\n\n"))
				_, _ = w.Write([]byte("id: 2\nevent: data\ndata: {\"seq\":2,\"body\":\"second\"}\n\n"))
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				return
			}
			appHandler.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		ctx = rpc.WithBaseURL(ctx, srv.URL)
		ctx = rpc.WithHTTPClient(ctx, srv.Client())

		gotCh := make(chan streamEvent, 8)
		errCh := make(chan error, 4)
		stop := events.Subscribe(ctx, "", func(ev streamEvent) {
			gotCh <- ev
		}, func(err error) {
			errCh <- err
		})
		t.Cleanup(stop)

		var got []int
		for len(got) < 3 {
			select {
			case ev := <-gotCh:
				got = append(got, ev.Seq)
			case err := <-errCh:
				t.Fatalf("unexpected stream error: %v", err)
			}
		}
		if got[0] != 1 || got[1] != 2 || got[2] != 3 {
			t.Fatalf("received seqs got %v, want [1 2 3]", got)
		}
	})

	t.Run("sync_stream_list_over_http", func(t *testing.T) {
		releaseDelta := make(chan struct{})
		streamClosed := make(chan struct{})

		reg := rpc.NewRegistry()
		deltaStream := rpc.Stream[string, rpc.ListDelta[string, todoItem]](reg, "live.deltas")

		rpc.HandleStream(reg, deltaStream, func(ctx context.Context, _ string, sw *rpc.StreamWriter[rpc.ListDelta[string, todoItem]]) error {
			if err := sw.SendWithID("c1", rpc.ListDelta[string, todoItem]{
				Reset:  []todoItem{{ID: "a", Title: "Alpha"}},
				Cursor: "c1",
			}); err != nil {
				return err
			}
			select {
			case <-releaseDelta:
			case <-ctx.Done():
				close(streamClosed)
				return ctx.Err()
			}
			if err := sw.SendWithID("c2", rpc.ListDelta[string, todoItem]{
				Upsert: []todoItem{
					{ID: "a", Title: "Alpha-2"},
					{ID: "b", Title: "Beta"},
				},
				Cursor: "c2",
			}); err != nil {
				return err
			}
			<-ctx.Done()
			close(streamClosed)
			return ctx.Err()
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		ctx = rpc.WithBaseURL(ctx, srv.URL)
		ctx = rpc.WithHTTPClient(ctx, srv.Client())
		ctx = rpc.WithQueryCache(ctx)

		list := rx.NewKeyedList[string, todoItem](nil, func(it todoItem) string { return it.ID })
		cursorSig := rx.New("")
		streamErrCh := make(chan error, 1)
		stop := rpc.SyncStreamList(ctx, list, deltaStream, "room-1",
			rpc.WithStreamKeyFunc[string, todoItem](func(it todoItem) string { return it.ID }),
			rpc.WithCursorSignal(cursorSig),
			rpc.WithOnError(func(err error) { streamErrCh <- err }),
		)

		waitFor(t, "initial reset delta applied", func() bool {
			return list.PeekLen() == 1 && cursorSig.Peek() == "c1"
		})
		close(releaseDelta)
		waitFor(t, "upsert delta applied", func() bool {
			return list.PeekLen() == 2 && cursorSig.Peek() == "c2"
		})
		rows := list.RowsSnapshot(rx.Untracked())
		if rows[0].Item.Peek().Title != "Alpha-2" || rows[1].Item.Peek().Title != "Beta" {
			t.Fatalf("rows got [%q %q], want [Alpha-2 Beta]", rows[0].Item.Peek().Title, rows[1].Item.Peek().Title)
		}

		// Stop closes the stream cleanly on the server without reporting an error.
		stop()
		waitChan(t, streamClosed, "server stream context cancel on stop")
		select {
		case err := <-streamErrCh:
			t.Fatalf("unexpected error on clean stop: %v", err)
		default:
		}
		assertNoGoroutineLeaks(t)
	})

	t.Run("use_live_query_joins_initial_snapshot_and_stream_deltas", func(t *testing.T) {
		snapDone := make(chan struct{})
		releaseDelta := make(chan struct{})
		streamClosed := make(chan struct{})

		reg := rpc.NewRegistry()
		counterQ := rpc.Query[string, int](reg, "live.counter.get", rpc.WithTags("counter"))
		counterS := rpc.Stream[string, int](reg, "live.counter.deltas")

		rpc.Handle(reg, counterQ, func(_ context.Context, _ string) (int, error) {
			defer close(snapDone)
			return 10, nil
		})
		rpc.HandleStream(reg, counterS, func(ctx context.Context, _ string, sw *rpc.StreamWriter[int]) error {
			select {
			case <-releaseDelta:
			case <-ctx.Done():
				close(streamClosed)
				return ctx.Err()
			}
			if err := sw.Send(5); err != nil {
				return err
			}
			if err := sw.Send(3); err != nil {
				return err
			}
			<-ctx.Done()
			close(streamClosed)
			return ctx.Err()
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		ctx, owner := rx.NewRootContext(context.Background())
		ctx = rpc.WithBaseURL(ctx, srv.URL)
		ctx = rpc.WithHTTPClient(ctx, srv.Client())
		cache := rpc.NewQueryCache()
		ctx = rpc.ProvideQueryCache(ctx, cache)

		lq := rpc.UseLiveQuery(ctx, counterQ, counterS, "c1", func(cur, delta int) int {
			return cur + delta
		})
		waitChan(t, snapDone, "initial snapshot fetch")
		waitFor(t, "initial live query snapshot", func() bool {
			return lq.Value(rx.Untracked()) == 10
		})

		close(releaseDelta)
		waitFor(t, "stream deltas applied", func() bool {
			return lq.Value(rx.Untracked()) == 18 && lq.IsConnected(rx.Untracked())
		})

		owner.Dispose()
		waitChan(t, streamClosed, "live query stream closed on owner dispose")
		assertNoGoroutineLeaks(t)
	})

	t.Run("stream_error_event_delivered_to_subscriber", func(t *testing.T) {
		reg := rpc.NewRegistry()
		errStream := rpc.Stream[string, string](reg, "events.err")
		rpc.HandleStream(reg, errStream, func(_ context.Context, _ string, sw *rpc.StreamWriter[string]) error {
			_ = sw.Send("before-err")
			return rpc.Error(http.StatusForbidden, "STREAM_DENIED", "subscription revoked")
		})

		a := app.New(router.New(), app.WithRPC(reg))
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		ctx = rpc.WithBaseURL(ctx, srv.URL)
		ctx = rpc.WithHTTPClient(ctx, srv.Client())

		msgCh := make(chan string, 1)
		errCh := make(chan error, 1)
		stop := errStream.Subscribe(ctx, "", func(s string) {
			msgCh <- s
		}, func(err error) {
			errCh <- err
		})
		t.Cleanup(stop)

		if got := waitChan(t, msgCh, "stream message before error"); got != "before-err" {
			t.Fatalf("msg got %q, want %q", got, "before-err")
		}
		err := waitChan(t, errCh, "stream error event")
		var se *rpc.StatusError
		if !errors.As(err, &se) {
			t.Fatalf("stream err type got %T (%v), want *rpc.StatusError", err, err)
		}
		if se.Status != http.StatusForbidden || se.Code != "STREAM_DENIED" || se.Message != "subscription revoked" {
			t.Fatalf("StatusError got (%d, %q, %q), want (%d, %q, %q)",
				se.Status, se.Code, se.Message, http.StatusForbidden, "STREAM_DENIED", "subscription revoked")
		}
		assertNoGoroutineLeaks(t)
	})
}

func TestCSRFEnforcedEndToEnd(t *testing.T) {
	var queryHits, getHits, actionHits, streamHits atomic.Int32

	reg := rpc.NewRegistry()
	postQ := rpc.Query[string, string](reg, "csrf.post_query")
	getQ := rpc.Query[string, string](reg, "csrf.get_query", rpc.AllowGET(), rpc.WithRetry(3, time.Millisecond))
	mutA := rpc.Action[string, string](reg, "csrf.action")
	liveS := rpc.Stream[string, string](reg, "csrf.stream")

	rpc.Handle(reg, postQ, func(_ context.Context, in string) (string, error) {
		queryHits.Add(1)
		return "pq:" + in, nil
	})
	rpc.Handle(reg, getQ, func(_ context.Context, in string) (string, error) {
		getHits.Add(1)
		return "gq:" + in, nil
	})
	rpc.Handle(reg, mutA, func(_ context.Context, in string) (string, error) {
		actionHits.Add(1)
		return "act:" + in, nil
	})
	rpc.HandleStream(reg, liveS, func(_ context.Context, _ string, sw *rpc.StreamWriter[string]) error {
		streamHits.Add(1)
		return sw.Send("ok")
	})

	a := app.New(router.New(), app.WithRPC(reg), app.WithBuildHash("csrf-build-1"))
	srv := httptest.NewServer(a.Handler(app.WithTrustedOrigins("https://partner.example")))
	t.Cleanup(srv.Close)

	tests := []struct {
		name       string
		kind       rpc.ProcedureKind
		headers    map[string]string
		wantAllow  bool
		wantStatus int
		wantCode   string
	}{
		{
			name:      "query_post_no_origin_allowed",
			kind:      rpc.KindQuery,
			wantAllow: true,
		},
		{
			name:      "query_post_same_origin_allowed",
			kind:      rpc.KindQuery,
			headers:   map[string]string{"Origin": srv.URL, "Sec-Fetch-Site": "same-origin"},
			wantAllow: true,
		},
		{
			name:       "query_post_evil_origin_blocked",
			kind:       rpc.KindQuery,
			headers:    map[string]string{"Origin": "https://evil.example"},
			wantStatus: http.StatusForbidden,
			wantCode:   string(errcode.RPCCSRF),
		},
		{
			name:       "query_post_cross_site_sec_fetch_blocked",
			kind:       rpc.KindQuery,
			headers:    map[string]string{"Sec-Fetch-Site": "cross-site"},
			wantStatus: http.StatusForbidden,
			wantCode:   string(errcode.RPCCSRF),
		},
		{
			name:      "action_post_same_origin_allowed",
			kind:      rpc.KindAction,
			headers:   map[string]string{"Origin": srv.URL, "Sec-Fetch-Site": "same-origin"},
			wantAllow: true,
		},
		{
			name:      "action_post_trusted_origin_allowed",
			kind:      rpc.KindAction,
			headers:   map[string]string{"Origin": "https://partner.example", "Sec-Fetch-Site": "cross-site"},
			wantAllow: true,
		},
		{
			name:       "action_post_evil_origin_blocked",
			kind:       rpc.KindAction,
			headers:    map[string]string{"Origin": "https://evil.example"},
			wantStatus: http.StatusForbidden,
			wantCode:   string(errcode.RPCCSRF),
		},
		{
			name:       "action_post_cross_site_blocked",
			kind:       rpc.KindAction,
			headers:    map[string]string{"Sec-Fetch-Site": "cross-site"},
			wantStatus: http.StatusForbidden,
			wantCode:   string(errcode.RPCCSRF),
		},
		{
			name:       "action_post_simple_text_plain_rejected",
			kind:       rpc.KindAction,
			headers:    map[string]string{"Content-Type": "text/plain"},
			wantStatus: http.StatusUnsupportedMediaType,
			wantCode:   string(errcode.RPCBadRequest),
		},
		{
			name:       "stream_post_evil_origin_blocked",
			kind:       rpc.KindStream,
			headers:    map[string]string{"Origin": "https://evil.example"},
			wantStatus: http.StatusForbidden,
			wantCode:   string(errcode.RPCCSRF),
		},
		{
			name:      "stream_post_same_origin_allowed",
			kind:      rpc.KindStream,
			headers:   map[string]string{"Origin": srv.URL, "Sec-Fetch-Site": "same-origin"},
			wantAllow: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			beforeQ := queryHits.Load()
			beforeA := actionHits.Load()
			beforeS := streamHits.Load()

			ctx := rpc.WithBaseURL(context.Background(), srv.URL)
			ctx = rpc.WithHTTPClient(ctx, newHTTPClientWithHeaders(srv.Client(), tc.headers))

			var err error
			switch tc.kind {
			case rpc.KindQuery:
				_, err = postQ.Call(ctx, "hello")
			case rpc.KindAction:
				_, err = mutA.Call(ctx, "hello")
			case rpc.KindStream:
				sCtx, cancel := context.WithCancel(ctx)
				defer cancel()
				done := make(chan error, 1)
				stop := liveS.Subscribe(sCtx, "hi", func(string) {
					done <- nil
				}, func(se error) {
					done <- se
				})
				err = waitChan(t, done, "stream CSRF result")
				stop()
			}

			if tc.wantAllow {
				if err != nil {
					t.Fatalf("expected allowed call, got err=%v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected rejection status %d, got nil error", tc.wantStatus)
			}
			var se *rpc.StatusError
			if !errors.As(err, &se) {
				t.Fatalf("error type got %T (%v), want *rpc.StatusError", err, err)
			}
			if se.Status != tc.wantStatus {
				t.Fatalf("StatusError.Status got %d, want %d", se.Status, tc.wantStatus)
			}
			if se.Code != tc.wantCode {
				t.Fatalf("StatusError.Code got %q, want %q", se.Code, tc.wantCode)
			}
			if queryHits.Load() != beforeQ || actionHits.Load() != beforeA || streamHits.Load() != beforeS {
				t.Fatal("rejected request must never execute RPC handler")
			}
		})
	}

	t.Run("get_query_csrf_and_no_retry_on_403", func(t *testing.T) {
		var attempts atomic.Int32
		countRT := http.RoundTripper(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			attempts.Add(1)
			clone := req.Clone(req.Context())
			clone.Header.Set("Sec-Fetch-Site", "cross-site")
			clone.Header.Set("Origin", "https://evil.example")
			return srv.Client().Transport.RoundTrip(clone)
		}))

		beforeHits := getHits.Load()
		ctx := rpc.WithBaseURL(context.Background(), srv.URL)
		ctx = rpc.WithHTTPClient(ctx, &http.Client{Transport: countRT})
		_, err := getQ.Call(ctx, "x")
		var se *rpc.StatusError
		if !errors.As(err, &se) || se.Status != http.StatusForbidden || se.Code != string(errcode.RPCCSRF) {
			t.Fatalf("GET cross-site error got %v, want 403 FW-RPC-CSRF", err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("WithRetry must not retry 403 CSRF: attempts got %d, want 1", got)
		}
		if got := getHits.Load(); got != beforeHits {
			t.Fatalf("blocked GET query executed handler: hits got %d, want %d", got, beforeHits)
		}

		// Trusted origin passes GET Sec-Fetch-Site check.
		trustedCtx := rpc.WithBaseURL(context.Background(), srv.URL)
		trustedCtx = rpc.WithHTTPClient(trustedCtx, newHTTPClientWithHeaders(srv.Client(), map[string]string{
			"Sec-Fetch-Site": "cross-site",
			"Origin":         "https://partner.example",
		}))
		val, err := getQ.Call(trustedCtx, "ok")
		if err != nil || val != "gq:ok" {
			t.Fatalf("trusted GET got (%q, %v), want (%q, nil)", val, err, "gq:ok")
		}
	})

	t.Run("security_headers_present_on_rpc_csrf_rejection", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/csrf.action", bytes.NewReader([]byte(`"x"`)))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://evil.example")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status got %d, want %d", resp.StatusCode, http.StatusForbidden)
		}
		for hdr, want := range map[string]string{
			"X-FW-Build":                   "csrf-build-1",
			"Cross-Origin-Resource-Policy": "same-origin",
			"X-Content-Type-Options":       "nosniff",
		} {
			if got := resp.Header.Get(hdr); got != want {
				t.Fatalf("header %s got %q, want %q", hdr, got, want)
			}
		}
	})

	assertNoGoroutineLeaks(t)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
