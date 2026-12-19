//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestStreamWriterNilAndZeroValue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	customErr := errors.New("client disconnected")
	closedWithCustom := newSSEStreamSession(ctx, cancel, 1, time.Second)
	closedWithCustom.fail(customErr)

	closedDefault := newSSEStreamSession(ctx, cancel, 1, time.Second)
	closedDefault.finish()

	openSession := newSSEStreamSession(ctx, cancel, 1, time.Second)

	tests := []struct {
		name     string
		w        *StreamWriter[string]
		id       string
		val      string
		wantCode errcode.Code
		wantErr  error
	}{
		{
			name:     "nil writer Send",
			w:        nil,
			val:      "hello",
			wantCode: errcode.RPCInternal,
		},
		{
			name:     "nil writer SendWithID",
			w:        nil,
			id:       "evt-1",
			val:      "hello",
			wantCode: errcode.RPCInternal,
		},
		{
			name:     "zero-value writer Send",
			w:        &StreamWriter[string]{},
			val:      "hello",
			wantCode: errcode.RPCInternal,
		},
		{
			name:     "zero-value writer SendWithID",
			w:        &StreamWriter[string]{},
			id:       "evt-2",
			val:      "hello",
			wantCode: errcode.RPCInternal,
		},
		{
			name:    "closed session preserves custom error",
			w:       &StreamWriter[string]{session: closedWithCustom, codec: jsonCodec{}},
			id:      "evt-3",
			val:     "hello",
			wantErr: customErr,
		},
		{
			name:     "finished session returns RPCInternal",
			w:        &StreamWriter[string]{session: closedDefault, codec: jsonCodec{}},
			id:       "evt-4",
			val:      "hello",
			wantCode: errcode.RPCInternal,
		},
		{
			name:     "open session with nil codec returns RPCInternal",
			w:        &StreamWriter[string]{session: openSession},
			id:       "evt-5",
			val:      "hello",
			wantCode: errcode.RPCInternal,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			if tc.id == "" {
				err = tc.w.Send(tc.val)
			} else {
				err = tc.w.SendWithID(tc.id, tc.val)
			}
			if err == nil {
				t.Fatalf("got nil error, want non-nil")
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("got error %v, want %v", err, tc.wantErr)
				}
				return
			}
			code, ok := errcode.CodeOf(err)
			if !ok || code != tc.wantCode {
				t.Fatalf("got errcode (%q, ok=%v) for err %v, want %q", code, ok, err, tc.wantCode)
			}
		})
	}
}

func TestSSEStreamSessionNilAndZeroValue(t *testing.T) {
	tests := []struct {
		name string
		newS func() *sseStreamSession
	}{
		{name: "nil session", newS: func() *sseStreamSession { return nil }},
		{name: "zero-value session", newS: func() *sseStreamSession { return &sseStreamSession{} }},
	}

	for _, tc := range tests {
		t.Run(tc.name+"/fail", func(t *testing.T) {
			tc.newS().fail(nil)
		})
		t.Run(tc.name+"/finish", func(t *testing.T) {
			tc.newS().finish()
		})
		t.Run(tc.name+"/enqueuePing", func(t *testing.T) {
			tc.newS().enqueuePing()
		})
		t.Run(tc.name+"/writerLoop", func(t *testing.T) {
			tc.newS().writerLoop(nil, nil)
		})
		t.Run(tc.name+"/closeErr", func(t *testing.T) {
			err := tc.newS().closeErr()
			if err == nil {
				t.Fatalf("got nil, want %q", errcode.RPCInternal)
			}
			if code, ok := errcode.CodeOf(err); !ok || code != errcode.RPCInternal {
				t.Fatalf("got (%q, ok=%v) for %v, want %q", code, ok, err, errcode.RPCInternal)
			}
		})
		t.Run(tc.name+"/enqueue", func(t *testing.T) {
			err := tc.newS().enqueue([]byte("event: data\ndata: {}\n\n"))
			if err == nil {
				t.Fatalf("got nil, want %q", errcode.RPCInternal)
			}
			if code, ok := errcode.CodeOf(err); !ok || code != errcode.RPCInternal {
				t.Fatalf("got (%q, ok=%v) for %v, want %q", code, ok, err, errcode.RPCInternal)
			}
		})
	}
}
