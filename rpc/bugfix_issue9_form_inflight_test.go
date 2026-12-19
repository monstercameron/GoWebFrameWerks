//go:build !js || !wasm

package rpc

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue9FormRefusesConcurrentSubmit covers #9 item 1: a second
// SubmitSync while the first is in flight must be refused with FW-RPC-FORM-BUSY
// and must not send the form again.
func TestBugfixIssue9FormRefusesConcurrentSubmit(t *testing.T) {
	proc := DefineForm[string, string]("bugfix9.form.inflight")

	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	rootCtx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	tCtx := WithTransport(rootCtx, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		*(outPtr.(*string)) = "ok:" + in.(string)
		return nil
	})

	fh := UseForm(tCtx, proc, func() (string, error) { return "alice", nil })

	first := make(chan error, 1)
	go func() {
		_, err := fh.SubmitSync(nil)
		first <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first submission never reached the transport")
	}

	_, err := fh.SubmitSync(nil)
	if got, ok := errcode.CodeOf(err); !ok || got != errcode.RPCFormBusy {
		t.Fatalf("concurrent SubmitSync code = %q ok=%v (err=%v), want %q", got, ok, err, errcode.RPCFormBusy)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("transport calls while in flight = %d, want 1", got)
	}

	close(release)
	select {
	case err := <-first:
		if err != nil {
			t.Fatalf("first submission error = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first submission did not finish")
	}
	if fh.IsPending(rx.Untracked()) {
		t.Fatal("form still pending after the first submission finished")
	}
}
