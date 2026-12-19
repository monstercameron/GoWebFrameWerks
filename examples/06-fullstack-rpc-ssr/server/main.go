//go:build !js || !wasm

// Command server is the native Go HTTP + SSR + RPC server for example 06.
package main

import (
	"context"
	"log"
	"strconv"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/06-fullstack-rpc-ssr/shared"
	"github.com/monstercameron/GoWebFrameWerks/examples/06-fullstack-rpc-ssr/ui"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

type traceKey struct{}

func main() {
	a := ui.NewApp()

	var (
		mu    sync.RWMutex
		posts = []shared.Post{
			{ID: "p-1", Author: "alice", Body: "Streaming SSR with Suspense"},
			{ID: "p-2", Author: "bob", Body: "Zero-codegen typed RPC"},
		}
		subs = make(map[chan shared.LiveEvent]struct{})
	)

	rpc.WithMiddleware(a, func(next rpc.HandlerFunc) rpc.HandlerFunc {
		return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
			ctx = context.WithValue(ctx, traceKey{}, call.RequestID)
			return next(ctx, call, in)
		}
	})

	rpc.Handle(a, shared.LoadFeed, func(_ context.Context, req shared.FeedRequest) (shared.FeedResponse, error) {
		mu.RLock()
		defer mu.RUnlock()
		n := len(posts)
		if req.Limit > 0 && req.Limit < n {
			n = req.Limit
		}
		out := make([]shared.Post, n)
		copy(out, posts[:n])
		return shared.FeedResponse{Posts: out}, nil
	})

	rpc.Handle(a, shared.CreatePost, func(_ context.Context, req shared.CreatePostRequest) (shared.CreatePostResponse, error) {
		mu.Lock()
		p := shared.Post{
			ID:     "p-" + strconv.Itoa(len(posts)+1),
			Author: req.Author,
			Body:   req.Body,
		}
		posts = append(posts, p)
		targets := make([]chan shared.LiveEvent, 0, len(subs))
		for ch := range subs {
			targets = append(targets, ch)
		}
		mu.Unlock()

		ev := shared.LiveEvent{Kind: "created", Post: p}
		for _, ch := range targets {
			select {
			case ch <- ev:
			default:
			}
		}
		return shared.CreatePostResponse{Post: p}, nil
	})

	rpc.HandleStream(a, shared.LiveEvents, func(ctx context.Context, _ shared.LiveEventsRequest, sw *rpc.StreamWriter[shared.LiveEvent]) error {
		ch := make(chan shared.LiveEvent, 8)
		mu.Lock()
		subs[ch] = struct{}{}
		mu.Unlock()
		defer func() {
			mu.Lock()
			delete(subs, ch)
			mu.Unlock()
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

	addr := assets.Addr(":8080")
	log.Printf("listening on %s", addr)
	handler := a.Handler(
		app.WithAssets(assets.MustOpen("examples/06-fullstack-rpc-ssr")),
		app.WithPreWasmStreamSwap(),
	)
	if err := app.ListenAndServe(addr, handler); err != nil {
		log.Fatal(err)
	}
}
