//go:build !js || !wasm

package fullstack_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/06-fullstack-rpc-ssr/shared"
	"github.com/monstercameron/GoWebFrameWerks/examples/06-fullstack-rpc-ssr/ui"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

type mwCtxKey struct{}

type recordedCall struct {
	Name   string
	Kind   rpc.ProcedureKind
	IsSSR  bool
	HasCtx bool
}

type harnessState struct {
	mu       sync.Mutex
	posts    []shared.Post
	calls    []recordedCall
	feedGate chan struct{}
	subs     map[chan shared.LiveEvent]struct{}
	subReady chan struct{}
}

var (
	initOnce sync.Once
	testApp  *app.App
	state    = &harnessState{
		subs: make(map[chan shared.LiveEvent]struct{}),
	}
)

func setupHarness() *app.App {
	initOnce.Do(func() {
		testApp = ui.NewApp()

		rpc.WithMiddleware(testApp, func(next rpc.HandlerFunc) rpc.HandlerFunc {
			return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
				ctx = context.WithValue(ctx, mwCtxKey{}, "mw-ok")
				out, err := next(ctx, call, in)
				state.mu.Lock()
				state.calls = append(state.calls, recordedCall{
					Name:   call.Name,
					Kind:   call.Kind,
					IsSSR:  call.IsSSR,
					HasCtx: ctx.Value(mwCtxKey{}) == "mw-ok",
				})
				state.mu.Unlock()
				return out, err
			}
		})

		rpc.Handle(testApp, shared.LoadFeed, func(ctx context.Context, req shared.FeedRequest) (shared.FeedResponse, error) {
			if ctx.Value(mwCtxKey{}) != "mw-ok" {
				return shared.FeedResponse{}, errors.New("missing middleware context")
			}
			state.mu.Lock()
			gate := state.feedGate
			state.mu.Unlock()
			if gate != nil {
				select {
				case <-gate:
				case <-ctx.Done():
					return shared.FeedResponse{}, ctx.Err()
				case <-time.After(5 * time.Second):
					return shared.FeedResponse{}, errors.New("feed gate was never released")
				}
			}
			state.mu.Lock()
			defer state.mu.Unlock()
			n := len(state.posts)
			if req.Limit > 0 && req.Limit < n {
				n = req.Limit
			}
			out := make([]shared.Post, n)
			copy(out, state.posts[:n])
			return shared.FeedResponse{Posts: out}, nil
		})

		rpc.Handle(testApp, shared.CreatePost, func(ctx context.Context, req shared.CreatePostRequest) (shared.CreatePostResponse, error) {
			if ctx.Value(mwCtxKey{}) != "mw-ok" {
				return shared.CreatePostResponse{}, errors.New("missing middleware context")
			}
			state.mu.Lock()
			p := shared.Post{
				ID:     "p-" + strconv.Itoa(len(state.posts)+1),
				Author: req.Author,
				Body:   req.Body,
			}
			state.posts = append(state.posts, p)
			targets := make([]chan shared.LiveEvent, 0, len(state.subs))
			for ch := range state.subs {
				targets = append(targets, ch)
			}
			state.mu.Unlock()

			ev := shared.LiveEvent{Kind: "created", Post: p}
			for _, ch := range targets {
				select {
				case ch <- ev:
				default:
				}
			}
			return shared.CreatePostResponse{Post: p}, nil
		})

		rpc.HandleStream(testApp, shared.LiveEvents, func(ctx context.Context, _ shared.LiveEventsRequest, sw *rpc.StreamWriter[shared.LiveEvent]) error {
			ch := make(chan shared.LiveEvent, 8)
			state.mu.Lock()
			state.subs[ch] = struct{}{}
			ready := state.subReady
			state.mu.Unlock()
			if ready != nil {
				close(ready)
			}
			defer func() {
				state.mu.Lock()
				delete(state.subs, ch)
				state.mu.Unlock()
			}()

			for {
				select {
				case <-ctx.Done():
					return nil
				case ev := <-ch:
					if err := sw.Send(ev); err != nil {
						return err
					}
				}
			}
		})
	})
	return testApp
}

// resetState restores the seed posts. A non-nil gate holds posts.feed until it
// is closed, so a test decides exactly when the feed resolves.
func resetState(gate chan struct{}) {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.posts = []shared.Post{
		{ID: "p-1", Author: "alice", Body: "Streaming SSR with Suspense"},
		{ID: "p-2", Author: "bob", Body: "Zero-codegen typed RPC"},
	}
	state.calls = nil
	state.feedGate = gate
	state.subReady = nil
}

func TestHTTPRPCQueryActionStream(t *testing.T) {
	a := setupHarness()
	resetState(nil)

	readyCh := make(chan struct{})
	state.mu.Lock()
	state.subReady = readyCh
	state.mu.Unlock()

	srv := httptest.NewServer(a.Handler())
	defer srv.Close()

	// 1. Query via POST
	resp, err := http.Post(srv.URL+"/_fw/rpc/posts.feed", "application/json", strings.NewReader(`{"limit":1}`))
	if err != nil {
		t.Fatalf("POST posts.feed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST posts.feed status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	var feedOut shared.FeedResponse
	if err := json.NewDecoder(resp.Body).Decode(&feedOut); err != nil {
		t.Fatalf("decode feed response: %v", err)
	}
	if len(feedOut.Posts) != 1 || feedOut.Posts[0].ID != "p-1" {
		t.Fatalf("got posts %+v, want 1 post p-1", feedOut.Posts)
	}

	// 2. Query via GET (AllowGET)
	getResp, err := http.Get(srv.URL + `/_fw/rpc/posts.feed?in=%7B%22limit%22%3A2%7D`)
	if err != nil {
		t.Fatalf("GET posts.feed: %v", err)
	}
	defer getResp.Body.Close()
	if getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET posts.feed status = %d, want %d", getResp.StatusCode, http.StatusOK)
	}

	// 3. Stream SSE + Action trigger
	streamCtx, cancelStream := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelStream()
	streamReq, err := http.NewRequestWithContext(streamCtx, http.MethodPost, srv.URL+"/_fw/rpc/posts.events", strings.NewReader(`{"topic":"all"}`))
	if err != nil {
		t.Fatalf("NewRequest stream: %v", err)
	}
	streamReq.Header.Set("Content-Type", "application/json")
	streamResp, err := srv.Client().Do(streamReq)
	if err != nil {
		t.Fatalf("Do stream: %v", err)
	}
	defer streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d, want %d", streamResp.StatusCode, http.StatusOK)
	}
	if ct := streamResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("stream Content-Type = %q, want text/event-stream", ct)
	}

	<-readyCh

	// Trigger Action
	actResp, err := http.Post(srv.URL+"/_fw/rpc/posts.create", "application/json", strings.NewReader(`{"author":"carol","body":"live event"}`))
	if err != nil {
		t.Fatalf("POST posts.create: %v", err)
	}
	defer actResp.Body.Close()
	if actResp.StatusCode != http.StatusOK {
		t.Fatalf("POST posts.create status = %d, want %d", actResp.StatusCode, http.StatusOK)
	}
	var actOut shared.CreatePostResponse
	if err := json.NewDecoder(actResp.Body).Decode(&actOut); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if actOut.Post.ID != "p-3" || actOut.Post.Author != "carol" {
		t.Fatalf("got created post %+v, want p-3 by carol", actOut.Post)
	}

	// Read SSE frame from stream
	scanner := bufio.NewScanner(streamResp.Body)
	var gotData string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data: ") {
			gotData = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("stream scan error: %v", err)
	}
	var ev shared.LiveEvent
	if err := json.Unmarshal([]byte(gotData), &ev); err != nil {
		t.Fatalf("unmarshal SSE event %q: %v", gotData, err)
	}
	if ev.Kind != "created" || ev.Post.ID != "p-3" {
		t.Fatalf("got SSE event %+v, want created p-3", ev)
	}
}

func TestCSRFRejection(t *testing.T) {
	a := setupHarness()
	resetState(nil)

	h := a.Handler()

	t.Run("cross-site POST blocked with 403", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/posts.create", bytes.NewBufferString(`{"author":"evil","body":"csrf"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://evil.example")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("got status %d, want %d (body: %s)", rec.Code, http.StatusForbidden, rec.Body.String())
		}
	})

	t.Run("cross-site GET blocked with 403", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, `/_fw/rpc/posts.feed?in=%7B%7D`, nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://evil.example")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("got status %d, want %d (body: %s)", rec.Code, http.StatusForbidden, rec.Body.String())
		}
	})
}

func TestSSRDispatchAndMiddlewareParity(t *testing.T) {
	a := setupHarness()
	resetState(nil)

	h := a.Handler()

	// HTTP RPC call
	httpReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/posts.feed", strings.NewReader(`{"limit":1}`))
	httpReq.Header.Set("Content-Type", "application/json")
	httpRec := httptest.NewRecorder()
	h.ServeHTTP(httpRec, httpReq)
	if httpRec.Code != http.StatusOK {
		t.Fatalf("HTTP RPC status = %d, want %d", httpRec.Code, http.StatusOK)
	}

	// SSR GET /
	ssrReq := httptest.NewRequest(http.MethodGet, "/", nil)
	ssrRec := httptest.NewRecorder()
	h.ServeHTTP(ssrRec, ssrReq)
	if ssrRec.Code != http.StatusOK {
		t.Fatalf("SSR GET / status = %d, want %d", ssrRec.Code, http.StatusOK)
	}

	state.mu.Lock()
	calls := append([]recordedCall(nil), state.calls...)
	state.mu.Unlock()

	var sawHTTP, sawSSR bool
	for _, c := range calls {
		if c.Name != "posts.feed" || !c.HasCtx {
			continue
		}
		if c.IsSSR {
			sawSSR = true
		} else {
			sawHTTP = true
		}
	}
	if !sawHTTP || !sawSSR {
		t.Fatalf("expected middleware parity (sawHTTP=%v, sawSSR=%v), calls=%+v", sawHTTP, sawSSR, calls)
	}
}

// flushSignalRecorder runs onFirstFlush the first time the server flushes.
type flushSignalRecorder struct {
	*httptest.ResponseRecorder
	once         sync.Once
	onFirstFlush func()
}

func (r *flushSignalRecorder) Flush() {
	r.once.Do(r.onFirstFlush)
	r.ResponseRecorder.Flush()
}

func TestStreamingSSRSuspenseChunk(t *testing.T) {
	a := setupHarness()
	gate := make(chan struct{})
	resetState(gate)

	// The feed stays unresolved until the server flushes the shell, which is what
	// makes the suspense fallback and the later chunk both appear in the stream.
	h := a.Handler(app.WithPreWasmStreamSwap())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := &flushSignalRecorder{ResponseRecorder: httptest.NewRecorder(), onFirstFlush: func() { close(gate) }}
	h.ServeHTTP(rec, req)
	select {
	case <-gate:
	default:
		t.Fatal("server never flushed the shell, so the feed was never released")
	}

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `data-fw-suspense="1"`) || !strings.Contains(body, "Loading feed...") {
		t.Errorf("expected suspense fallback in shell, got:\n%s", body)
	}
	if !strings.Contains(body, `<template data-fw-chunk="1">`) {
		t.Errorf("expected <template data-fw-chunk=\"1\"> in stream, got:\n%s", body)
	}
	if !strings.Contains(body, "Streaming SSR with Suspense") {
		t.Errorf("expected resolved feed post in streamed chunk, got:\n%s", body)
	}
	if !strings.HasSuffix(body, "</body></html>") {
		t.Errorf("expected stream to end with </body></html>, got:\n%s", body)
	}
}

func BenchmarkSSRStream(b *testing.B) {
	a := setupHarness()
	resetState(nil)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	ctx := context.Background()
	rec := httptest.NewRecorder()

	b.ReportAllocs()
	for b.Loop() {
		rec.Body.Reset()
		rec.Header().Del("Content-Type")
		if err := a.RenderToStream(ctx, rec, req); err != nil {
			b.Fatalf("RenderToStream: %v", err)
		}
	}
}
