package parallel

import (
	"context"
	"errors"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func resolvePoolRoundTrip(codecRoundTrip, codecRoundTripSet, inOK, outOK bool) (rtIn, rtOut bool, err error) {
	if codecRoundTripSet {
		if !codecRoundTrip {
			return false, false, nil
		}
		if !inOK || !outOK {
			return false, false, ErrNoCodec
		}
		return true, true, nil
	}
	return inOK, outOK, nil
}

func runFallbackTask(ctx context.Context, r taskRunner, in any) (any, error) {
	inOK, outOK := r.supportsWire()
	return runFallbackTaskRT(ctx, nil, r, in, inOK, outOK)
}

func runFallbackTaskRT(ctx context.Context, quit <-chan struct{}, r taskRunner, in any, rtIn, rtOut bool) (any, error) {
	devhook.AssertNotInEventDispatch(ctx, "parallel.Run")
	var (
		inPayload []byte
		err       error
	)
	if rtIn {
		inPayload, _, err = r.encodeInput(in)
		if err != nil {
			return nil, err
		}
	}
	type res struct {
		val any
		err error
	}
	ch := make(chan res, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				ch <- res{err: panicToWorkerDied(rec)}
			}
		}()
		switch {
		case rtIn && rtOut:
			outPayload, _, rerr := r.decodeAndRun(ctx, inPayload)
			ch <- res{val: outPayload, err: rerr}
		case rtIn:
			din, derr := r.decodeInput(inPayload)
			if derr != nil {
				ch <- res{err: derr}
				return
			}
			v, rerr := r.runLocal(ctx, din)
			ch <- res{val: v, err: rerr}
		case rtOut:
			out, rerr := r.runLocal(ctx, in)
			if rerr != nil {
				ch <- res{err: rerr}
				return
			}
			outPayload, _, eerr := r.encodeOutput(out)
			ch <- res{val: outPayload, err: eerr}
		default:
			v, rerr := r.runLocal(ctx, in)
			ch <- res{val: v, err: rerr}
		}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-quit:
		return nil, ErrRejected
	case out := <-ch:
		if out.err != nil {
			return nil, out.err
		}
		if rtOut {
			outPayload, _ := out.val.([]byte)
			return r.decodeOutput(outPayload)
		}
		return out.val, nil
	}
}

func runFallbackStream(ctx context.Context, r streamRunner, in any, onMsg func(any), onErr func(error)) {
	inOK, outOK := r.supportsWire()
	var inPayload []byte
	if inOK {
		var err error
		inPayload, _, err = r.encodeInput(in)
		if err != nil {
			onErr(err)
			return
		}
	}
	go runFallbackStreamSync(ctx, r, in, inPayload, inOK, outOK, onMsg, onErr)
}

func runFallbackStreamSync(ctx context.Context, r streamRunner, in any, inPayload []byte, rtIn, rtOut bool, onMsg func(any), onErr func(error)) {
	defer func() {
		if rec := recover(); rec != nil {
			onErr(panicToWorkerDied(rec))
		}
	}()
	emitLocal := func(msg any) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		onMsg(msg)
		return nil
	}
	var runErr error
	switch {
	case rtIn && rtOut:
		runErr = r.decodeAndStream(ctx, inPayload, func(out []byte, _ bool) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			msg, derr := r.decodeOutput(out)
			if derr != nil {
				return derr
			}
			onMsg(msg)
			return nil
		})
	case rtIn:
		din, derr := r.decodeInput(inPayload)
		if derr != nil {
			runErr = derr
		} else {
			runErr = r.runStreamLocal(ctx, din, emitLocal)
		}
	case rtOut:
		runErr = r.runStreamLocal(ctx, in, func(msg any) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			raw, _, eerr := r.encodeOutput(msg)
			if eerr != nil {
				return eerr
			}
			decoded, derr := r.decodeOutput(raw)
			if derr != nil {
				return derr
			}
			onMsg(decoded)
			return nil
		})
	default:
		runErr = r.runStreamLocal(ctx, in, emitLocal)
	}
	if runErr != nil {
		onErr(runErr)
	}
}

func panicToWorkerDied(rec any) error {
	if err, ok := rec.(error); ok {
		return errcode.New(errcode.ParallelWorkerDied, "parallel worker panic: "+err.Error(), errors.Join(ErrWorkerDied, err))
	}
	if s, ok := rec.(string); ok {
		return errcode.New(errcode.ParallelWorkerDied, "parallel worker panic: "+s, ErrWorkerDied)
	}
	return errcode.New(errcode.ParallelWorkerDied, "parallel worker panic", ErrWorkerDied)
}
