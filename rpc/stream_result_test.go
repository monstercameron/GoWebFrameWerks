//go:build !js || !wasm

package rpc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// subscribeResult subscribes with OnDone and returns the messages seen and a
// channel of terminal results (buffered so a second result would be visible).
func subscribeResult(ctx context.Context, def *StreamDef[string, int], opts ...SubscribeOption) (cancel func(), msgs chan int, errs chan error, done chan StreamResult) {
	msgs = make(chan int, 16)
	errs = make(chan error, 16)
	done = make(chan StreamResult, 4)
	opts = append(opts, OnDone(func(r StreamResult) { done <- r }))
	cancel = def.SubscribeWith(ctx, "x", func(n int) { msgs <- n }, func(err error) { errs <- err }, opts...)
	return cancel, msgs, errs, done
}

func waitResult(t *testing.T, done chan StreamResult) StreamResult {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("no terminal result")
		return StreamResult{}
	}
}

// assertNoSecondResult checks that exactly one terminal result is ever sent.
func assertNoSecondResult(t *testing.T, done chan StreamResult) {
	t.Helper()
	select {
	case r := <-done:
		t.Fatalf("second terminal result %+v", r)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestStreamResultOutcomes(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		single  bool
		want    StreamOutcome
		wantErr bool
		wantMsg int
	}{
		{
			name: "clean end",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: 1\n\nevent: end\ndata: {}\n\n")
			},
			want:    StreamCompleted,
			wantMsg: 1,
		},
		{
			name: "remote error event then end",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: 1\n\nevent: error\ndata: {\"code\":\"FW-RPC-INTERNAL\",\"message\":\"boom\"}\n\nevent: end\ndata: {}\n\n")
			},
			want:    StreamFailed,
			wantErr: true,
			wantMsg: 1,
		},
		{
			name: "failed status",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "nope", http.StatusInternalServerError)
			},
			want:    StreamFailed,
			wantErr: true,
		},
		{
			name: "eof without end, single attempt",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: 1\n\n")
			},
			single:  true,
			want:    StreamTruncated,
			wantErr: true,
			wantMsg: 1,
		},
		{
			name: "body cut mid-stream, single attempt",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: 1\n\n")
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			},
			single:  true,
			want:    StreamTruncated,
			wantErr: true,
			wantMsg: 1,
		},
		{
			name: "error event then eof, single attempt",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: error\ndata: {\"message\":\"boom\"}\n\n")
			},
			single:  true,
			want:    StreamFailed,
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var reqs atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reqs.Add(1)
				tc.handler(w, r)
			}))
			t.Cleanup(srv.Close)
			def := Stream[string, int](NewRegistry(), "result.outcomes")
			ctx, stop := context.WithCancel(WithBaseURL(context.Background(), srv.URL))
			t.Cleanup(stop)
			var opts []SubscribeOption
			if tc.single {
				opts = append(opts, SingleAttempt())
			}
			_, msgs, _, done := subscribeResult(ctx, def, opts...)
			got := waitResult(t, done)
			if got.Outcome != tc.want {
				t.Fatalf("outcome got %v (%v), want %v", got.Outcome, got.Err, tc.want)
			}
			if (got.Err != nil) != tc.wantErr {
				t.Fatalf("err got %v, wantErr %v", got.Err, tc.wantErr)
			}
			if len(msgs) != tc.wantMsg {
				t.Fatalf("messages got %d, want %d", len(msgs), tc.wantMsg)
			}
			if tc.single && reqs.Load() != 1 {
				t.Fatalf("requests got %d, want 1", reqs.Load())
			}
			assertNoSecondResult(t, done)
		})
	}
}

func TestStreamResultCancelAndDeadline(t *testing.T) {
	block := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: 1\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	tests := []struct {
		name string
		run  func(t *testing.T, ctx context.Context, def *StreamDef[string, int]) chan StreamResult
		want StreamOutcome
	}{
		{
			name: "cancel func",
			run: func(t *testing.T, ctx context.Context, def *StreamDef[string, int]) chan StreamResult {
				cancel, msgs, _, done := subscribeResult(ctx, def)
				<-msgs
				cancel()
				return done
			},
			want: StreamCanceled,
		},
		{
			name: "parent canceled",
			run: func(t *testing.T, ctx context.Context, def *StreamDef[string, int]) chan StreamResult {
				pctx, pcancel := context.WithCancel(ctx)
				_, msgs, _, done := subscribeResult(pctx, def)
				<-msgs
				pcancel()
				return done
			},
			want: StreamCanceled,
		},
		{
			name: "deadline",
			run: func(t *testing.T, ctx context.Context, def *StreamDef[string, int]) chan StreamResult {
				dctx, dcancel := context.WithTimeout(ctx, 100*time.Millisecond)
				t.Cleanup(dcancel)
				_, _, _, done := subscribeResult(dctx, def)
				return done
			},
			want: StreamDeadlineExceeded,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(block))
			t.Cleanup(srv.Close)
			def := Stream[string, int](NewRegistry(), "result.cancel")
			ctx := WithBaseURL(context.Background(), srv.URL)
			done := tc.run(t, ctx, def)
			got := waitResult(t, done)
			if got.Outcome != tc.want || got.Err == nil {
				t.Fatalf("result got %+v, want outcome %v with error", got, tc.want)
			}
			assertNoSecondResult(t, done)
		})
	}
}

// TestStreamResultCancelAfterCompletion checks that canceling a finished
// subscription does not report a second outcome.
func TestStreamResultCancelAfterCompletion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: end\ndata: {}\n\n")
	}))
	t.Cleanup(srv.Close)
	def := Stream[string, int](NewRegistry(), "result.after")
	cancel, _, _, done := subscribeResult(WithBaseURL(context.Background(), srv.URL), def)
	if got := waitResult(t, done); got.Outcome != StreamCompleted {
		t.Fatalf("outcome got %v, want completed", got.Outcome)
	}
	cancel()
	assertNoSecondResult(t, done)
}

// TestSubscribeReconnectsByDefault pins that without SingleAttempt a dropped
// connection is reopened and the result is reported once, after the end.
func TestSubscribeReconnectsByDefault(t *testing.T) {
	var reqs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if reqs.Add(1) == 1 {
			fmt.Fprint(w, "id: 1\nretry: 10\ndata: 1\n\n")
			return
		}
		fmt.Fprint(w, "data: 2\n\nevent: end\ndata: {}\n\n")
	}))
	t.Cleanup(srv.Close)
	def := Stream[string, int](NewRegistry(), "result.reconnect")
	_, _, _, done := subscribeResult(WithBaseURL(context.Background(), srv.URL), def)
	if got := waitResult(t, done); got.Outcome != StreamCompleted || reqs.Load() != 2 {
		t.Fatalf("got %+v after %d requests, want completed after 2", got, reqs.Load())
	}
	assertNoSecondResult(t, done)
}
