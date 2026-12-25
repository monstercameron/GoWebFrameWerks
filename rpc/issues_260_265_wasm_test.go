//go:build js && wasm

package rpc

import (
	"context"
	"errors"
	"strings"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type capturedFetch struct {
	url     string
	method  string
	headers map[string]string
}

func installRecordingFetch(t *testing.T, status int, body string, onCall func(capturedFetch)) {
	t.Helper()
	g := js.Global()
	old := g.Get("fetch")
	promise := g.Get("Promise")
	u8 := g.Get("Uint8Array")

	fetch := js.FuncOf(func(_ js.Value, args []js.Value) any {
		rec := capturedFetch{url: args[0].String(), headers: map[string]string{}}
		if len(args) > 1 && args[1].Type() == js.TypeObject {
			opts := args[1]
			if m := opts.Get("method"); m.Type() == js.TypeString {
				rec.method = m.String()
			}
			if h := opts.Get("headers"); h.Type() == js.TypeObject {
				keys := g.Get("Object").Call("keys", h)
				for i := 0; i < keys.Length(); i++ {
					k := keys.Index(i).String()
					rec.headers[k] = h.Get(k).String()
				}
			}
		}
		if onCall != nil {
			onCall(rec)
		}
		read := js.FuncOf(func(js.Value, []js.Value) any {
			return promise.Call("resolve", map[string]any{"done": true})
		})
		cancel := js.FuncOf(func(js.Value, []js.Value) any { return nil })
		getReader := js.FuncOf(func(js.Value, []js.Value) any {
			return map[string]any{"read": read, "cancel": cancel}
		})
		arr := u8.New(len(body))
		if len(body) > 0 {
			js.CopyBytesToJS(arr, []byte(body))
		}
		return promise.Call("resolve", map[string]any{
			"status": status,
			"body":   map[string]any{"getReader": getReader},
			"arrayBuffer": js.FuncOf(func(js.Value, []js.Value) any {
				return promise.Call("resolve", arr.Get("buffer"))
			}),
		})
	})
	g.Set("fetch", fetch)
	t.Cleanup(func() {
		g.Set("fetch", old)
		fetch.Release()
	})
}

func TestIssue265DecodeHTTPErrorWasm(t *testing.T) {
	tests := []struct {
		status   int
		wantCode string
	}{
		{400, string(errcode.RPCBadRequest)},
		{401, string(errcode.RPCUnauthorized)},
		{403, string(errcode.RPCCSRF)},
		{404, string(errcode.RPCNotFound)},
		{413, string(errcode.RPCTooLarge)},
		{429, string(errcode.RPCRateLimited)},
		{503, string(errcode.RPCUnavailable)},
		{504, string(errcode.RPCTimeout)},
		{500, string(errcode.RPCInternal)},
	}
	for _, tc := range tests {
		err := decodeHTTPError(tc.status, []byte("<html>proxy</html>"))
		var se *StatusError
		if !errors.As(err, &se) || se.Status != tc.status || se.Code != tc.wantCode {
			t.Errorf("status %d: got %+v, want status=%d code=%q", tc.status, err, tc.status, tc.wantCode)
		}
	}
}

func TestIssue260And264EndpointWasm(t *testing.T) {
	var seen []capturedFetch
	installRecordingFetch(t, 200, `"ok"`, func(c capturedFetch) {
		seen = append(seen, c)
	})

	reg := NewRegistry()
	echo := Query[string, string](reg, "sync.echo", AllowGET())
	save := Action[string, string](reg, "sync.save")

	// WithBaseURL on query (GET + POST) and action.
	ctx := WithBaseURL(context.Background(), "https://sync.example/")
	if _, err := echo.Call(ctx, "hi"); err != nil {
		t.Fatalf("echo.Call: %v", err)
	}
	if _, err := save.Call(ctx, "hi"); err != nil {
		t.Fatalf("save.Call: %v", err)
	}
	if len(seen) != 2 {
		t.Fatalf("got %d fetches, want 2", len(seen))
	}
	if !strings.HasPrefix(seen[0].url, "https://sync.example/_fw/rpc/sync.echo?in=") {
		t.Errorf("GET url got %q", seen[0].url)
	}
	if seen[1].url != "https://sync.example/_fw/rpc/sync.save" {
		t.Errorf("POST url got %q", seen[1].url)
	}

	// WithClientEndpoint + interceptor + per-call override + empty base reset.
	seen = nil
	client := NewClient(
		WithClientEndpoint("https://admin.example", "/v1/admin/rpc"),
		WithClientInterceptor(AuthHeaderInterceptor(func(context.Context) string { return "wasm-tok" })),
	)
	cctx := client.WithContext(context.Background())
	if _, err := save.Call(cctx, "a"); err != nil {
		t.Fatalf("client save.Call: %v", err)
	}
	if _, err := save.Call(WithEndpoint(cctx, "https://other.example", "/v2/rpc"), "b"); err != nil {
		t.Fatalf("override save.Call: %v", err)
	}
	if _, err := save.Call(WithBaseURL(cctx, ""), "c"); err != nil {
		t.Fatalf("relative save.Call: %v", err)
	}
	if len(seen) != 3 {
		t.Fatalf("got %d fetches, want 3", len(seen))
	}
	if seen[0].url != "https://admin.example/v1/admin/rpc/sync.save" || seen[0].headers["Authorization"] != "Bearer wasm-tok" {
		t.Errorf("client call got url=%q headers=%v", seen[0].url, seen[0].headers)
	}
	if seen[1].url != "https://other.example/v2/rpc/sync.save" {
		t.Errorf("override call got url=%q", seen[1].url)
	}
	if seen[2].url != "/v1/admin/rpc/sync.save" {
		t.Errorf("empty baseURL call got url=%q, want /v1/admin/rpc/sync.save", seen[2].url)
	}

	// postBatchTransport honors WithBaseURL and WithClientEndpoint.
	seen = nil
	if _, err := postBatchTransport(cctx, "/v1/admin/batch", []byte("[]")); err != nil {
		t.Fatalf("postBatchTransport: %v", err)
	}
	if len(seen) != 1 || seen[0].url != "https://admin.example/v1/admin/batch" {
		t.Errorf("batch url got %v", seen)
	}
}

func TestIssue260StreamEndpointWasm(t *testing.T) {
	seen := make(chan string, 2)
	installRecordingFetch(t, 200, "", func(c capturedFetch) {
		seen <- c.url
	})
	reg := NewRegistry()
	st := Stream[string, string](reg, "sync.events")
	ctx := WithEndpoint(context.Background(), "https://sync.example", "/v1/admin/rpc")
	cancel := st.Subscribe(ctx, "go", func(string) {}, func(error) {})
	defer cancel()
	select {
	case u := <-seen:
		if u != "https://sync.example/v1/admin/rpc/sync.events" {
			t.Errorf("stream url got %q", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for stream fetch")
	}
}

func TestIssue262UploadInterceptorsWasm(t *testing.T) {
	g := js.Global()
	oldFormData := g.Get("FormData")
	oldBlob := g.Get("Blob")
	oldXHR := g.Get("XMLHttpRequest")

	fdCtor := js.FuncOf(func(js.Value, []js.Value) any {
		appendFn := js.FuncOf(func(js.Value, []js.Value) any { return nil })
		return map[string]any{"append": appendFn}
	})
	blobCtor := js.FuncOf(func(js.Value, []js.Value) any { return map[string]any{} })

	var xhrURL string
	xhrHeaders := map[string]string{}
	xhrCtor := js.FuncOf(func(js.Value, []js.Value) any {
		u8 := g.Get("Uint8Array")
		resp := u8.New(4)
		js.CopyBytesToJS(resp, []byte(`"ok"`))
		listeners := map[string]js.Value{}
		addEL := js.FuncOf(func(_ js.Value, args []js.Value) any {
			listeners[args[0].String()] = args[1]
			return nil
		})
		rmEL := js.FuncOf(func(js.Value, []js.Value) any { return nil })
		openFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			xhrURL = args[1].String()
			return nil
		})
		setHdr := js.FuncOf(func(_ js.Value, args []js.Value) any {
			xhrHeaders[args[0].String()] = args[1].String()
			return nil
		})
		getAllHdrs := js.FuncOf(func(js.Value, []js.Value) any {
			return "X-FW-Build: b1\r\n"
		})
		getHdr := js.FuncOf(func(js.Value, []js.Value) any { return "" })
		abortFn := js.FuncOf(func(js.Value, []js.Value) any { return nil })
		uploadAdd := js.FuncOf(func(js.Value, []js.Value) any { return nil })
		uploadRm := js.FuncOf(func(js.Value, []js.Value) any { return nil })
		sendFn := js.FuncOf(func(js.Value, []js.Value) any {
			if cb, ok := listeners["load"]; ok {
				cb.Invoke()
			}
			return nil
		})
		return map[string]any{
			"status":                200,
			"response":              resp.Get("buffer"),
			"open":                  openFn,
			"setRequestHeader":      setHdr,
			"getAllResponseHeaders": getAllHdrs,
			"getResponseHeader":     getHdr,
			"abort":                 abortFn,
			"send":                  sendFn,
			"addEventListener":      addEL,
			"removeEventListener":   rmEL,
			"upload": map[string]any{
				"addEventListener":    uploadAdd,
				"removeEventListener": uploadRm,
			},
		}
	})
	g.Set("FormData", fdCtor)
	g.Set("Blob", blobCtor)
	g.Set("XMLHttpRequest", xhrCtor)
	t.Cleanup(func() {
		g.Set("FormData", oldFormData)
		g.Set("Blob", oldBlob)
		g.Set("XMLHttpRequest", oldXHR)
		fdCtor.Release()
		blobCtor.Release()
		xhrCtor.Release()
	})

	var fetchSeen capturedFetch
	installRecordingFetch(t, 200, `"ok"`, func(c capturedFetch) {
		fetchSeen = c
	})

	reg := NewRegistry()
	up := UploadProc[string](reg, "files.put")
	client := NewClient(
		WithClientEndpoint("https://sync.example", "/v1/admin/rpc"),
		WithClientInterceptor(AuthHeaderInterceptor(func(context.Context) string { return "bearer-wasm" })),
	)
	ctx := client.WithContext(context.Background())

	// fetch path (onProgress == nil)
	got, err := up.Send(ctx, MultipartFile{Filename: "f.txt", Body: strings.NewReader("hi")})
	if err != nil || got != "ok" {
		t.Fatalf("fetch upload got (%q, %v), want (\"ok\", nil)", got, err)
	}
	if fetchSeen.url != "https://sync.example/v1/admin/rpc/files.put" {
		t.Errorf("fetch upload url got %q", fetchSeen.url)
	}
	if fetchSeen.headers["Authorization"] != "Bearer bearer-wasm" {
		t.Errorf("fetch upload Authorization got %q", fetchSeen.headers["Authorization"])
	}

	// XHR path (onProgress != nil)
	gotXHR, err := up.Call(ctx, MultipartFile{Filename: "f.txt", Body: strings.NewReader("hi")}, nil, func(int64, int64) {})
	if err != nil || gotXHR != "ok" {
		t.Fatalf("xhr upload got (%q, %v), want (\"ok\", nil)", gotXHR, err)
	}
	if xhrURL != "https://sync.example/v1/admin/rpc/files.put" {
		t.Errorf("xhr upload url got %q", xhrURL)
	}
	if xhrHeaders["Authorization"] != "Bearer bearer-wasm" {
		t.Errorf("xhr upload Authorization got %q", xhrHeaders["Authorization"])
	}
}
