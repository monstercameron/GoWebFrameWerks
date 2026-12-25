//go:build js && wasm

package rpc

import (
	"context"
	"slices"
	"syscall/js"
	"testing"
	"time"
)

type fakeSSEResp struct {
	status    int
	fetchErr  string
	steps     []string
	onRequest func(lastEventID string)
}

func installScriptedFetch(t *testing.T, resps []fakeSSEResp) *[]string {
	t.Helper()
	g := js.Global()
	old := g.Get("fetch")
	promise := g.Get("Promise")
	u8 := g.Get("Uint8Array")
	var lastIDs []string
	var funcs []js.Func
	track := func(fn js.Func) js.Func {
		funcs = append(funcs, fn)
		return fn
	}
	attempt := 0
	fetch := track(js.FuncOf(func(_ js.Value, args []js.Value) any {
		var lastID string
		if len(args) >= 2 && args[1].Type() == js.TypeObject {
			hdrs := args[1].Get("headers")
			if hdrs.Type() == js.TypeObject {
				v := hdrs.Get("Last-Event-ID")
				if v.Type() == js.TypeString {
					lastID = v.String()
				}
			}
		}
		lastIDs = append(lastIDs, lastID)
		idx := attempt
		attempt++
		if idx >= len(resps) {
			return promise.Call("reject", g.Get("Error").New("unexpected extra fetch"))
		}
		spec := resps[idx]
		if spec.onRequest != nil {
			spec.onRequest(lastID)
		}
		if spec.fetchErr != "" {
			return promise.Call("reject", g.Get("Error").New(spec.fetchErr))
		}
		status := spec.status
		if status == 0 {
			status = 200
		}
		stepIdx := 0
		read := track(js.FuncOf(func(js.Value, []js.Value) any {
			if stepIdx >= len(spec.steps) {
				return promise.Call("resolve", map[string]any{"done": true})
			}
			step := spec.steps[stepIdx]
			stepIdx++
			switch step {
			case stepEOF:
				return promise.Call("resolve", map[string]any{"done": true})
			case stepFail:
				return promise.Call("reject", g.Get("Error").New("connection reset"))
			case stepHang:
				return promise.New(track(js.FuncOf(func(js.Value, []js.Value) any { return nil })))
			}
			arr := u8.New(len(step))
			js.CopyBytesToJS(arr, []byte(step))
			return promise.Call("resolve", map[string]any{"done": false, "value": arr})
		}))
		cancel := track(js.FuncOf(func(js.Value, []js.Value) any { return nil }))
		reader := map[string]any{"read": read, "cancel": cancel}
		getReader := track(js.FuncOf(func(js.Value, []js.Value) any { return reader }))
		return promise.Call("resolve", map[string]any{
			"status": status,
			"body":   map[string]any{"getReader": getReader},
			"arrayBuffer": track(js.FuncOf(func(js.Value, []js.Value) any {
				return promise.Call("resolve", u8.New(0).Get("buffer"))
			})),
		})
	}))
	g.Set("fetch", fetch)
	t.Cleanup(func() {
		g.Set("fetch", old)
		for _, fn := range funcs {
			fn.Release()
		}
	})
	return &lastIDs
}

func TestIssue287WasmReconnectLastEventIDAndResume(t *testing.T) {
	lastIDs := installScriptedFetch(t, []fakeSSEResp{
		{steps: []string{"id: 1\nretry: 10\ndata: 1\n\n", stepEOF}},
		{steps: []string{"id: 1\ndata: 1\n\nid: 2\ndata: 2\n\n", stepFail}},
		{steps: []string{"id: 3\ndata: 3\n\nevent: end\ndata: {}\n\n"}},
	})
	def := Stream[string, int](NewRegistry(), "wasm.reconnect")
	var msgs []int
	_, done := wasmSub(def, context.Background(), &msgs, ResumeFromCursor())
	r := wasmOneResult(t, done)
	if r.Outcome != StreamCompleted {
		t.Fatalf("outcome = %v (%v), want completed", r.Outcome, r.Err)
	}
	if !slices.Equal(*lastIDs, []string{"", "1", "2"}) {
		t.Fatalf("Last-Event-ID headers = %v, want [\"\" \"1\" \"2\"]", *lastIDs)
	}
	if !slices.Equal(msgs, []int{1, 2, 3}) {
		t.Fatalf("messages = %v, want [1 2 3]", msgs)
	}
}

func TestIssue287WasmReconnectOnFetchErrorAndOnlineWake(t *testing.T) {
	g := js.Global()
	oldAdd := g.Get("addEventListener")
	oldRemove := g.Get("removeEventListener")
	listeners := map[string]js.Value{}
	removed := 0
	registered := make(chan struct{}, 4)
	addFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 && args[0].String() == "online" {
			listeners["online"] = args[1]
			select {
			case registered <- struct{}{}:
			default:
			}
		}
		return nil
	})
	removeFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 && args[0].String() == "online" {
			delete(listeners, "online")
			removed++
		}
		return nil
	})
	g.Set("addEventListener", addFn)
	g.Set("removeEventListener", removeFn)
	t.Cleanup(func() {
		g.Set("addEventListener", oldAdd)
		g.Set("removeEventListener", oldRemove)
		addFn.Release()
		removeFn.Release()
	})

	lastIDs := installScriptedFetch(t, []fakeSSEResp{
		{steps: []string{"id: 7\nretry: 60000\ndata: 1\n\n", stepEOF}},
		{fetchErr: "network offline"},
		{steps: []string{"id: 8\ndata: 2\n\nevent: end\ndata: {}\n\n"}},
	})

	def := Stream[string, int](NewRegistry(), "wasm.online")
	var msgs []int
	_, done := wasmSub(def, context.Background(), &msgs)

	// Fire "online" as soon as each backoff wait registers its listener.
	stopWake := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopWake:
				return
			case <-registered:
				if cb, ok := listeners["online"]; ok && !cb.IsUndefined() {
					cb.Invoke()
				}
			}
		}
	}()
	defer close(stopWake)

	r := wasmOneResult(t, done)
	if r.Outcome != StreamCompleted {
		t.Fatalf("outcome = %v (%v), want completed", r.Outcome, r.Err)
	}
	if !slices.Equal(*lastIDs, []string{"", "7", "7"}) {
		t.Fatalf("Last-Event-ID headers = %v, want [\"\" \"7\" \"7\"]", *lastIDs)
	}
	if !slices.Equal(msgs, []int{1, 2}) {
		t.Fatalf("messages = %v, want [1 2]", msgs)
	}
	if removed == 0 {
		t.Fatalf("expected online listener to be removed after wake")
	}
}

func TestIssue287WasmSingleAttemptNoReconnectOnFetchError(t *testing.T) {
	lastIDs := installScriptedFetch(t, []fakeSSEResp{
		{fetchErr: "offline"},
	})
	def := Stream[string, int](NewRegistry(), "wasm.single.fetcherr")
	var msgs []int
	_, done := wasmSub(def, context.Background(), &msgs, SingleAttempt())
	r := wasmOneResult(t, done)
	if r.Outcome != StreamTruncated || r.Err == nil {
		t.Fatalf("result = %+v, want truncated with error", r)
	}
	if len(*lastIDs) != 1 {
		t.Fatalf("fetch calls = %d, want 1", len(*lastIDs))
	}
}

func TestIssue287WasmNon2xxDoesNotReconnect(t *testing.T) {
	lastIDs := installScriptedFetch(t, []fakeSSEResp{
		{status: 401},
		{steps: []string{"event: end\ndata: {}\n\n"}},
	})
	def := Stream[string, int](NewRegistry(), "wasm.non2xx")
	var msgs []int
	_, done := wasmSub(def, context.Background(), &msgs)
	r := wasmOneResult(t, done)
	if r.Outcome != StreamFailed || r.Err == nil {
		t.Fatalf("result = %+v, want failed with error", r)
	}
	if len(*lastIDs) != 1 {
		t.Fatalf("fetch calls = %d, want 1", len(*lastIDs))
	}
}

func TestIssue287WasmInterceptorReconnectAndShortCircuit(t *testing.T) {
	var seenIDs []string
	var calls int
	client := NewClient(WithClientInterceptor(func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error) {
		seenIDs = append(seenIDs, req.Headers["Last-Event-ID"])
		calls++
		if calls == 1 {
			return &ClientResponse{
				StatusCode: 200,
				Body:       []byte("id: 42\nretry: 10\ndata: 10\n\n"),
			}, nil
		}
		return &ClientResponse{
			StatusCode: 200,
			Body:       []byte("id: 43\ndata: 20\n\nevent: end\ndata: {}\n\n"),
		}, nil
	}))
	def := Stream[string, int](NewRegistry(), "wasm.interceptor.reconnect")
	ctx := WithClient(context.Background(), client)
	var msgs []int
	_, done := wasmSub(def, ctx, &msgs)
	r := wasmOneResult(t, done)
	if r.Outcome != StreamCompleted {
		t.Fatalf("outcome = %v (%v), want completed", r.Outcome, r.Err)
	}
	if !slices.Equal(seenIDs, []string{"", "42"}) {
		t.Fatalf("Last-Event-ID headers = %v, want [\"\" \"42\"]", seenIDs)
	}
	if !slices.Equal(msgs, []int{10, 20}) {
		t.Fatalf("messages = %v, want [10 20]", msgs)
	}
}

func TestIssue287WasmCancelDuringBackoff(t *testing.T) {
	g := js.Global()
	oldAdd := g.Get("addEventListener")
	oldRemove := g.Get("removeEventListener")
	sleeping := make(chan struct{}, 1)
	addFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 && args[0].String() == "online" {
			select {
			case sleeping <- struct{}{}:
			default:
			}
		}
		return nil
	})
	removeFn := js.FuncOf(func(js.Value, []js.Value) any { return nil })
	g.Set("addEventListener", addFn)
	g.Set("removeEventListener", removeFn)
	t.Cleanup(func() {
		g.Set("addEventListener", oldAdd)
		g.Set("removeEventListener", oldRemove)
		addFn.Release()
		removeFn.Release()
	})

	lastIDs := installScriptedFetch(t, []fakeSSEResp{
		{steps: []string{"id: 1\nretry: 10000\ndata: 1\n\n", stepEOF}},
	})
	def := Stream[string, int](NewRegistry(), "wasm.cancel.backoff")
	got := make(chan int, 1)
	done := make(chan StreamResult, 2)
	cancel := def.SubscribeWith(context.Background(), "x", func(n int) { got <- n }, nil, OnDone(func(r StreamResult) { done <- r }))
	<-got
	select {
	case <-sleeping:
	case <-time.After(5 * time.Second):
		t.Fatal("subscription never entered backoff sleep")
	}
	cancel()
	r := wasmOneResult(t, done)
	if r.Outcome != StreamCanceled {
		t.Fatalf("outcome = %v, want canceled", r.Outcome)
	}
	if len(*lastIDs) != 1 {
		t.Fatalf("fetch calls = %d, want 1", len(*lastIDs))
	}
}
