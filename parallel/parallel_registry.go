package parallel

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type taskRunner interface {
	runLocal(ctx context.Context, in any) (any, error)
	supportsWire() (inOK, outOK bool)
	encodeInput(in any) (payload []byte, transferable bool, err error)
	decodeInput(payload []byte) (any, error)
	encodeOutput(out any) (payload []byte, transferable bool, err error)
	decodeOutput(payload []byte) (any, error)
	decodeAndRun(ctx context.Context, payload []byte) (out []byte, transferable bool, err error)
}

type streamRunner interface {
	runStreamLocal(ctx context.Context, in any, emit func(any) error) error
	supportsWire() (inOK, outOK bool)
	encodeInput(in any) (payload []byte, transferable bool, err error)
	decodeInput(payload []byte) (any, error)
	encodeOutput(out any) (payload []byte, transferable bool, err error)
	decodeOutput(payload []byte) (any, error)
	decodeAndStream(ctx context.Context, payload []byte, emit func(payload []byte, transferable bool) error) error
}

// Registry stores typed TaskDef and StreamDef registrations shared between
// the main thread and worker instances.
type Registry struct {
	mu      sync.RWMutex
	tasks   map[string]taskRunner
	streams map[string]streamRunner
}

// NewRegistry creates an empty task and stream Registry.
func NewRegistry() *Registry {
	return &Registry{
		tasks:   make(map[string]taskRunner),
		streams: make(map[string]streamRunner),
	}
}

func isValidTaskName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 {
			if !isAlphaNum {
				return false
			}
			continue
		}
		if !isAlphaNum && c != '.' && c != '_' && c != '-' && c != '/' && c != ':' {
			return false
		}
	}
	return true
}

func (r *Registry) reserveNameLocked(name string) {
	if !isValidTaskName(name) {
		panic(errcode.New(errcode.ParallelDupTask, "invalid parallel task name: "+name, nil))
	}
	if _, exists := r.tasks[name]; exists {
		panic(errcode.New(errcode.ParallelDupTask, "duplicate parallel task name: "+name, nil))
	}
	if _, exists := r.streams[name]; exists {
		panic(errcode.New(errcode.ParallelDupTask, "duplicate parallel task name: "+name, nil))
	}
}

func (r *Registry) lookupTask(name string) (taskRunner, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	t, ok := r.tasks[name]
	r.mu.RUnlock()
	return t, ok
}

func (r *Registry) lookupStream(name string) (streamRunner, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	s, ok := r.streams[name]
	r.mu.RUnlock()
	return s, ok
}
