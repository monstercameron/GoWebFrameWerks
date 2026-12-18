//go:build !js || !wasm

package workers

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"
)

func TestIsWorkerScopeAndSelfPort(t *testing.T) {
	if IsWorkerScope() {
		t.Fatalf("IsWorkerScope() = true, want false on native")
	}

	ctx := context.Background()
	if _, err := SelfPort(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("SelfPort(bg) err = %v, want ErrUnsupported", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := SelfPort(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("SelfPort(canceled) err = %v, want context.Canceled", err)
	}
}

func TestValidateScriptURL(t *testing.T) {
	cases := []struct {
		name    string
		url     string
		wantErr error
	}{
		{name: "relative", url: "/_fw/assets/worker.abc123.wasm.js", wantErr: nil},
		{name: "https", url: "https://example.com/worker.js", wantErr: nil},
		{name: "empty", url: "", wantErr: ErrInvalidURL},
		{name: "javascript", url: "javascript:alert(1)", wantErr: ErrInvalidURL},
		{name: "javascript_upper", url: "JaVaScRiPt:alert(1)", wantErr: ErrInvalidURL},
		{name: "vbscript", url: "vbscript:msgbox(1)", wantErr: ErrInvalidURL},
		{name: "data", url: "data:text/javascript,alert(1)", wantErr: ErrInvalidURL},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			w, err := Spawn(ctx, tc.url, Options{Type: TypeModule, Name: "test"})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Spawn(%q) err = %v, want %v", tc.url, err, tc.wantErr)
			}
			if w != nil {
				w.Terminate()
			}

			sw, err := SpawnShared(ctx, tc.url, "shared")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("SpawnShared(%q) err = %v, want %v", tc.url, err, tc.wantErr)
			}
			if sw != nil {
				sw.Close()
			}
		})
	}
}

func TestMockWorkerPairRoundTrip(t *testing.T) {
	before := runtime.NumGoroutine()
	client, host := NewMockWorkerPair()
	t.Cleanup(func() {
		client.Terminate()
		host.Close()
	})

	host.Start()

	var hostGot [][]byte
	host.OnMessage(func(b []byte) {
		hostGot = append(hostGot, b)
		_ = host.Post([]byte("pong:"+string(b)), true)
	})

	var clientGot [][]byte
	client.OnMessage(func(b []byte) {
		clientGot = append(clientGot, b)
	})

	payload := []byte("ping")
	if err := client.Post(payload, false); err != nil {
		t.Fatalf("client.Post err = %v, want nil", err)
	}
	// Mutating original slice after transfer=false must not affect delivered copy.
	payload[0] = 'X'

	if len(hostGot) != 1 || !bytes.Equal(hostGot[0], []byte("ping")) {
		t.Fatalf("hostGot = %q, want [ping]", hostGot)
	}
	if len(clientGot) != 1 || !bytes.Equal(clientGot[0], []byte("pong:ping")) {
		t.Fatalf("clientGot = %q, want [pong:ping]", clientGot)
	}

	var gotErr error
	host.OnError(func(err error) {
		gotErr = err
	})
	wantErr := errors.New("boom")
	host.EmitError(wantErr)
	if !errors.Is(gotErr, wantErr) {
		t.Fatalf("gotErr = %v, want %v", gotErr, wantErr)
	}

	host.Close()
	if err := client.Post([]byte("after-close"), false); !errors.Is(err, ErrClosed) {
		t.Fatalf("Post after peer close err = %v, want ErrClosed", err)
	}
	client.Terminate()
	if err := client.Post([]byte("after-terminate"), false); !errors.Is(err, ErrClosed) {
		t.Fatalf("Post after terminate err = %v, want ErrClosed", err)
	}

	after := runtime.NumGoroutine()
	if after > before {
		t.Fatalf("goroutines leaked: before=%d, after=%d", before, after)
	}
}

func TestSpawnContextCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		w, err := Spawn(ctx, "/worker.js", Options{Name: "engine"})
		if err != nil {
			t.Fatalf("Spawn err = %v, want nil", err)
		}

		var got []byte
		w.OnMessage(func(b []byte) { got = b })
		w.OnError(func(error) {})
		if err := w.Post([]byte("hello"), false); err != nil {
			t.Fatalf("Post err = %v, want nil", err)
		}
		if string(got) != "hello" {
			t.Fatalf("got = %q, want %q", got, "hello")
		}

		cancel()
		synctest.Wait()
		if err := w.Post([]byte("after-cancel"), false); !errors.Is(err, ErrClosed) {
			t.Fatalf("Post after ctx cancel err = %v, want ErrClosed", err)
		}

		// SharedWorker context cancellation
		sCtx, sCancel := context.WithCancel(context.Background())
		sw, err := SpawnShared(sCtx, "/shared.js", "bus")
		if err != nil {
			t.Fatalf("SpawnShared err = %v, want nil", err)
		}
		var sharedGot []byte
		sw.Port().OnMessage(func(b []byte) { sharedGot = b })
		sw.OnError(func(error) {})
		if err := sw.Port().Post([]byte("ok"), false); err != nil {
			t.Fatalf("SharedWorker Post err = %v, want nil", err)
		}
		if string(sharedGot) != "ok" {
			t.Fatalf("sharedGot = %q, want %q", sharedGot, "ok")
		}
		sCancel()
		synctest.Wait()
		if err := sw.Port().Post([]byte("after-cancel"), false); !errors.Is(err, ErrClosed) {
			t.Fatalf("SharedWorker Post after cancel err = %v, want ErrClosed", err)
		}

		// Canceled context rejected up front
		if _, err := Spawn(ctx, "/worker.js", Options{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("Spawn(canceled) err = %v, want context.Canceled", err)
		}
		if _, err := SpawnShared(sCtx, "/shared.js", "bus"); !errors.Is(err, context.Canceled) {
			t.Fatalf("SpawnShared(canceled) err = %v, want context.Canceled", err)
		}
	})
}

func TestConcurrentCloseAndTerminateRace(t *testing.T) {
	for i := 0; i < 100; i++ {
		wCtx, wCancel := context.WithCancel(context.Background())
		w, err := Spawn(wCtx, "/worker.js", Options{Name: "race"})
		if err != nil {
			t.Fatalf("Spawn err = %v", err)
		}

		sCtx, sCancel := context.WithCancel(context.Background())
		sw, err := SpawnShared(sCtx, "/shared.js", "race")
		if err != nil {
			t.Fatalf("SpawnShared err = %v", err)
		}

		var wg sync.WaitGroup
		wg.Add(8)
		go func() { defer wg.Done(); wCancel() }()
		go func() { defer wg.Done(); w.Terminate() }()
		go func() { defer wg.Done(); w.Terminate() }()
		go func() { defer wg.Done(); _ = w.Post([]byte("x"), false) }()

		go func() { defer wg.Done(); sCancel() }()
		go func() { defer wg.Done(); sw.Close() }()
		go func() { defer wg.Done(); sw.Close() }()
		go func() { defer wg.Done(); sw.Port().Close() }()
		wg.Wait()
	}
}
