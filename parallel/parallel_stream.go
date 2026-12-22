package parallel

import (
	"context"
	"errors"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// StreamDef represents a strongly-typed streaming parallel task registered on a *Registry.
type StreamDef[In, Out any] struct {
	name  string
	fn    func(context.Context, In, func(Out) error) error
	codec rx.Codec
}

// DefineStream registers a typed streaming task on reg.
// Duplicate or invalid task names panic with errcode.ParallelDupTask.
func DefineStream[In, Out any](reg *Registry, name string, fn func(context.Context, In, func(Out) error) error, opts ...TaskOption) *StreamDef[In, Out] {
	if reg == nil || fn == nil {
		panic(errcode.New(errcode.ParallelDupTask, "nil registry or stream function", nil))
	}
	var cfg taskConfig
	for _, opt := range opts {
		if opt != nil {
			opt.taskOption(&cfg)
		}
	}
	sd := &StreamDef[In, Out]{
		name:  name,
		fn:    fn,
		codec: cfg.codec,
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.reserveNameLocked(name)
	reg.streams[name] = sd
	return sd
}

// Name returns the registered stream name.
func (s *StreamDef[In, Out]) Name() string {
	if s == nil {
		return ""
	}
	return s.name
}

func (s *StreamDef[In, Out]) runStreamLocal(ctx context.Context, in any, emit func(any) error) error {
	typedIn, ok := in.(In)
	if !ok {
		return ErrRejected
	}
	return s.fn(ctx, typedIn, func(out Out) error {
		return emit(out)
	})
}

func (s *StreamDef[In, Out]) supportsWire() (bool, bool) {
	return supportsWireType[In](s.codec), supportsWireType[Out](s.codec)
}

func (s *StreamDef[In, Out]) encodeInput(in any) ([]byte, bool, error) {
	typedIn, ok := in.(In)
	if !ok {
		return nil, false, ErrRejected
	}
	return encodeValue(typedIn, s.codec)
}

func (s *StreamDef[In, Out]) decodeInput(payload []byte) (any, error) {
	return decodeValue[In](payload, s.codec)
}

func (s *StreamDef[In, Out]) encodeOutput(out any) ([]byte, bool, error) {
	if out == nil {
		var zero Out
		return encodeValue(zero, s.codec)
	}
	typedOut, ok := out.(Out)
	if !ok {
		return nil, false, ErrRejected
	}
	return encodeValue(typedOut, s.codec)
}

func (s *StreamDef[In, Out]) decodeOutput(payload []byte) (any, error) {
	return decodeValue[Out](payload, s.codec)
}

func (s *StreamDef[In, Out]) decodeAndStream(ctx context.Context, payload []byte, emit func([]byte, bool) error) error {
	in, err := decodeValue[In](payload, s.codec)
	if err != nil {
		return err
	}
	return s.fn(ctx, in, func(out Out) error {
		raw, transferable, err := encodeValue(out, s.codec)
		if err != nil {
			return err
		}
		return emit(raw, transferable)
	})
}

// Subscribe starts a streaming parallel task and delivers messages to onMsg and
// terminal errors to onErr. Calling the returned stop function (or disposing/cancelling
// ctx) cancels the stream cleanly.
func (s *StreamDef[In, Out]) Subscribe(ctx context.Context, in In, onMsg func(Out), onErr func(error)) (stop func()) {
	if s == nil || s.fn == nil {
		if onErr != nil {
			onErr(ErrUnknownTask)
		}
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		if onErr != nil {
			onErr(err)
		}
		return func() {}
	}

	transferred := transferInput(in)
	subCtx, cancel := context.WithCancel(ctx)
	var stopOnce sync.Once
	stop = func() {
		stopOnce.Do(cancel)
	}
	if o, ok := rx.OwnerFromContext(ctx); ok {
		o.OnCleanup(stop)
	}

	emitTyped := func(msgAny any) {
		if onMsg == nil || subCtx.Err() != nil {
			return
		}
		if msg, ok := msgAny.(Out); ok {
			onMsg(msg)
		}
	}
	reportErr := func(err error) {
		if err == nil || onErr == nil {
			return
		}
		if subCtx.Err() != nil && errors.Is(err, context.Canceled) {
			return
		}
		onErr(err)
	}

	if p, ok := poolFromContext(ctx); ok {
		p.execStream(subCtx, s.name, s, transferred, emitTyped, reportErr)
		return stop
	}

	runFallbackStream(subCtx, s, transferred, emitTyped, reportErr)
	return stop
}

// DeltaOp identifies the mutation kind in a ListDelta.
type DeltaOp uint8

const (
	// DeltaSetAll replaces the entire collection.
	DeltaSetAll DeltaOp = iota
	// DeltaUpsert inserts or replaces one row.
	DeltaUpsert
	// DeltaRemove deletes one row.
	DeltaRemove
	// DeltaMove moves one row to a new position.
	DeltaMove
	// DeltaClear empties the collection.
	DeltaClear
)

// ListDelta describes an incremental mutation to an rx.KeyedList[K, T].
// Key is used by DeltaUpsert (to update an existing row before falling back to Append),
// DeltaRemove, and DeltaMove.
type ListDelta[K comparable, T any] struct {
	Op      DeltaOp
	Items   []T
	Item    T
	Key     K
	ToIndex int
}

// SyncList subscribes to stream and applies each incoming ListDelta to dst
// inside rx.Batch(ctx, ...). It cancels automatically when ctx is cancelled or disposed.
func SyncList[In any, K comparable, T any](ctx context.Context, stream *StreamDef[In, ListDelta[K, T]], req In, dst *rx.KeyedList[K, T], onErr func(error)) (stop func()) {
	if dst == nil {
		if onErr != nil {
			onErr(ErrRejected)
		}
		return func() {}
	}
	return stream.Subscribe(ctx, req, func(d ListDelta[K, T]) {
		rx.Batch(ctx, func() {
			switch d.Op {
			case DeltaSetAll:
				dst.SetAll(d.Items)
			case DeltaUpsert:
				if !dst.UpdateKey(d.Key, func(cur *T) { *cur = d.Item }) {
					dst.Append(d.Item)
				}
			case DeltaRemove:
				dst.RemoveKey(d.Key)
			case DeltaMove:
				dst.MoveKey(d.Key, d.ToIndex)
			case DeltaClear:
				dst.Clear()
			}
		})
	}, onErr)
}
