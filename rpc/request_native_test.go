//go:build !js || !wasm

package rpc_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

type requestReadOut struct {
	Cookie string
	Lang   string
	Method string
}

// newRequestReadRegistry registers a query that reports the request data its
// handler can read: the session cookie, Accept-Language and the call's method
// name. It also checks that a copy changed by the handler stays local.
func newRequestReadRegistry(t *testing.T) (*rpc.Registry, *rpc.QueryDef[struct{}, requestReadOut]) {
	t.Helper()
	reg := rpc.NewRegistry()
	proc := rpc.Query[struct{}, requestReadOut](reg, "request.read")
	rpc.Handle(reg, proc, func(ctx context.Context, _ struct{}) (requestReadOut, error) {
		var out requestReadOut
		if c, ok := rpc.Cookie(ctx, "sid"); ok {
			out.Cookie = c.Value
		}
		out.Lang = rpc.RequestHeader(ctx, "Accept-Language")
		if rpc.RequestHeader(ctx, "X-Absent") != "" {
			t.Errorf("absent header reported a value")
		}
		call, ok := rpc.CallFromContext(ctx)
		if !ok {
			t.Errorf("CallFromContext inside handler returned false")
			return out, nil
		}
		out.Method = call.Name
		before := rpc.RequestHeader(ctx, "Accept-Language")
		call.Headers.Set("Accept-Language", "changed")
		if got := rpc.RequestHeader(ctx, "Accept-Language"); got != before {
			t.Errorf("handler change to a copy leaked into the request: got %q, want %q", got, before)
		}
		return out, nil
	})
	return reg, proc
}

func TestRequestDataReadableOverHTTP(t *testing.T) {
	reg, _ := newRequestReadRegistry(t)
	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/request.read", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", "fr")
	req.AddCookie(&http.Cookie{Name: "sid", Value: "abc"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status got %d, want 200: %s", resp.StatusCode, body)
	}
	for _, want := range []string{`"Cookie":"abc"`, `"Lang":"fr"`, `"Method":"request.read"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("response %s missing %s", body, want)
		}
	}
}

func TestRequestDataReadableDuringSSRDispatch(t *testing.T) {
	reg, proc := newRequestReadRegistry(t)
	req := httptest.NewRequest(http.MethodGet, "/page", nil)
	req.Header.Set("Accept-Language", "fr")
	req.AddCookie(&http.Cookie{Name: "sid", Value: "ssr-1"})

	ctx := rpc.WithSSRDispatch(context.Background(), reg, req)
	got, err := proc.Call(ctx, struct{}{})
	if err != nil {
		t.Fatalf("Invoke error: %v", err)
	}
	if got.Cookie != "ssr-1" || got.Lang != "fr" || got.Method != "request.read" {
		t.Fatalf("SSR dispatch got %+v, want cookie ssr-1, lang fr", got)
	}
}

func TestRequestAccessorsOutsideHandler(t *testing.T) {
	ctx := context.Background()
	if _, ok := rpc.CallFromContext(ctx); ok {
		t.Fatal("CallFromContext outside a handler reported a call")
	}
	if _, ok := rpc.Cookie(ctx, "sid"); ok {
		t.Fatal("Cookie outside a handler reported a cookie")
	}
	if got := rpc.RequestHeader(ctx, "Accept-Language"); got != "" {
		t.Fatalf("RequestHeader outside a handler got %q, want empty", got)
	}
}
