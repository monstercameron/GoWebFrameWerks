//go:build !js || !wasm

package rpc_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func TestInvokeMatchesHTTPMiddlewareAndHandler(t *testing.T) {
	type input struct{ Value string }
	type output struct{ Value string }
	reg := rpc.NewRegistry()
	proc := rpc.Query[input, output](reg, "invoke.test")
	var localOrder []string
	var calls int
	rpc.WithMiddleware(reg, func(next rpc.HandlerFunc) rpc.HandlerFunc {
		return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
			if call.RequestID != "request-88" || call.IsSSR || call.IsLocal != (calls == 0) {
				t.Errorf("got call metadata %+v, want request ID and non-SSR origin", call)
			}
			localOrder = append(localOrder, "first")
			return next(ctx, call, in)
		}
	}, func(next rpc.HandlerFunc) rpc.HandlerFunc {
		return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
			localOrder = append(localOrder, "second")
			return next(ctx, call, in)
		}
	})
	rpc.Handle(reg, proc, func(ctx context.Context, in input) (output, error) {
		calls++
		if calls == 1 && ctx.Value(testIdentityKey{}) != "caller" {
			t.Errorf("got caller identity %v, want caller", ctx.Value(testIdentityKey{}))
		}
		if calls == 2 {
			return output{Value: "http" + in.Value}, nil
		}
		return output{Value: "local" + in.Value}, nil
	})
	ctx := rpc.WithRequestID(context.WithValue(context.Background(), testIdentityKey{}, "caller"), "request-88")
	got, err := rpc.Invoke[input, output](ctx, reg, proc, input{Value: "!"})
	if err != nil || got.Value != "local!" || calls != 1 {
		t.Fatalf("Invoke got (%+v, %v), want (local!, nil), one handler call", got, err)
	}
	if !reflect.DeepEqual(localOrder, []string{"first", "second"}) {
		t.Fatalf("got middleware order %v, want [first second]", localOrder)
	}

	// The same registered definition is reachable over HTTP through the registry.
	// Middleware sees the same ordering and the handler runs exactly once more.
	localOrder = nil
	server := httptest.NewServer(reg.HTTPHandler())
	defer server.Close()
	req, err := http.NewRequest(http.MethodPost, server.URL+"/_fw/rpc/invoke.test", strings.NewReader(`{"Value":"!"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-FW-Request-ID", "request-88")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || calls != 2 || !reflect.DeepEqual(localOrder, []string{"first", "second"}) {
		t.Fatalf("got status/calls/order %d/%d/%v, want 200/2/[first second]", resp.StatusCode, calls, localOrder)
	}
}

func TestInvokeRejectsForeignProcedureAndSSRAction(t *testing.T) {
	type input struct{}
	type output struct{}
	reg := rpc.NewRegistry()
	proc := rpc.Action[input, output](reg, "invoke.ssr")
	entered := false
	rpc.Handle(reg, proc, func(context.Context, input) (output, error) {
		entered = true
		return output{}, nil
	})
	foreignReg := rpc.NewRegistry()
	foreign := rpc.Action[input, output](foreignReg, "invoke.ssr")
	rpc.Handle(foreignReg, foreign, func(context.Context, input) (output, error) {
		return output{}, nil
	})
	if _, err := rpc.Invoke[input, output](context.Background(), reg, foreign, input{}); err == nil {
		t.Fatal("Invoke accepted a procedure registered in another registry")
	}
	ssrCtx := rpc.WithSSRDispatch(context.Background(), reg, nil)
	if _, err := rpc.Invoke[input, output](ssrCtx, reg, proc, input{}); err == nil || entered {
		t.Fatalf("got error/handler entered %v/%v, want SSR rejection/false", err, entered)
	}
}

type testIdentityKey struct{}

func TestInvokePropagatesCancellationAndTypedErrors(t *testing.T) {
	type input struct{}
	type output struct{}
	wantErr := errors.New("denied")
	reg := rpc.NewRegistry()
	proc := rpc.Action[input, output](reg, "invoke.denied")
	entered := false
	rpc.WithMiddleware(reg, func(next rpc.HandlerFunc) rpc.HandlerFunc {
		return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
			if call.IsSSR {
				t.Fatal("local invocation was marked as SSR")
			}
			return nil, wantErr
		}
	})
	rpc.Handle(reg, proc, func(context.Context, input) (output, error) {
		entered = true
		return output{}, nil
	})
	got, err := rpc.Invoke[input, output](context.Background(), reg, proc, input{})
	if got != (output{}) || !errors.Is(err, wantErr) || entered {
		t.Fatalf("got (%+v, %v), handler entered %v; want zero output, denied error, false", got, err, entered)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	reg2 := rpc.NewRegistry()
	proc2 := rpc.Query[input, output](reg2, "invoke.canceled")
	rpc.Handle(reg2, proc2, func(ctx context.Context, _ input) (output, error) {
		return output{}, ctx.Err()
	})
	_, err = rpc.Invoke[input, output](canceled, reg2, proc2, input{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}
}
