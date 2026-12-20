//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Binding binds one shared set of procedure declarations (Query, Action,
// Stream, Upload) to the handlers and policy of a single server. The shared
// declarations are never written: NewBinding copies them, Handle, HandleStream,
// HandleUpload, BindForm, WithMiddleware and Protect stage this server's
// configuration on the copy, and Activate validates it and publishes it as an
// immutable dispatch snapshot.
//
// A Binding is a Registrar. Before Activate its registry holds no procedures
// and no middleware, so nothing is callable and a failed Activate leaves no
// partial state; fix the reported problem and call Activate again. After
// Activate every entry point (HTTPHandler, BatchHandler, a form handler from
// BindForm, WithSSRDispatch, Invoke and SSE streams) dispatches through this
// binding's snapshot only, and further configuration panics.
type Binding struct {
	mu          sync.Mutex // guards the staged fields below until activation
	contract    *Registry
	live        *Registry
	staged      map[string]*procMeta
	order       []string
	middlewares []Middleware
	protected   map[string]struct{}
	active      atomic.Bool
}

// NewBinding returns an inactive Binding over the procedures currently declared
// in contract. Procedures declared in contract later are not part of the
// binding. It reads only the immutable declarations, so independent servers can
// bind the same contract concurrently.
func NewBinding(contract Registrar) *Binding {
	if contract == nil || contract.RPCRegistry() == nil {
		panic(errcode.New(errcode.RPCUnregistered, "rpc contract is nil", nil))
	}
	src := contract.RPCRegistry()
	b := &Binding{
		contract:  src,
		live:      NewRegistry(),
		staged:    make(map[string]*procMeta),
		protected: make(map[string]struct{}),
	}
	src.mu.RLock()
	defer src.mu.RUnlock()
	b.order = make([]string, 0, len(src.order))
	for _, name := range src.order {
		b.staged[name] = cloneDeclaration(src.procs[name], b.live)
		b.order = append(b.order, name)
	}
	return b
}

// cloneDeclaration copies the declaration fields of m. The handler fields are
// deliberately not read: Handle may be writing them on the shared registry.
func cloneDeclaration(m *procMeta, reg *Registry) *procMeta {
	return &procMeta{
		name:                m.name,
		kind:                m.kind,
		reg:                 reg,
		allowGET:            m.allowGET,
		maxGETBytes:         m.maxGETBytes,
		publicCacheable:     m.publicCacheable,
		staleTime:           m.staleTime,
		cacheTTL:            m.cacheTTL,
		swr:                 m.swr,
		retryMaxAttempts:    m.retryMaxAttempts,
		retryBaseDelay:      m.retryBaseDelay,
		noDedup:             m.noDedup,
		codec:               m.codec,
		timeout:             m.timeout,
		maxBodyBytes:        m.maxBodyBytes,
		tags:                slices.Clone(m.tags),
		uploadField:         m.uploadField,
		allowedContentTypes: slices.Clone(m.allowedContentTypes),
		maxUploadMemory:     m.maxUploadMemory,
	}
}

// RPCRegistry implements Registrar. It returns the binding's dispatch registry,
// which is empty until Activate publishes the snapshot.
func (b *Binding) RPCRegistry() *Registry {
	if b == nil {
		return nil
	}
	return b.live
}

// Active reports whether Activate has published the snapshot.
func (b *Binding) Active() bool {
	return b != nil && b.active.Load()
}

// Protect marks procedures as protected: served only behind this server's
// authentication policy, so they must not be shared-cacheable. It panics, and
// marks nothing, if a name is not in the binding or is declared PublicCacheable.
func (b *Binding) Protect(names ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mustBeStaging()
	for _, name := range names {
		s := b.staged[name]
		if s == nil {
			panic(errcode.New(errcode.RPCUnregistered, "protected rpc procedure is not in the binding: "+name, nil))
		}
		if s.publicCacheable {
			panic(errcode.New(errcode.RPCUnregistered, "protected rpc procedure cannot be PublicCacheable: "+name, nil))
		}
	}
	for _, name := range names {
		b.protected[name] = struct{}{}
	}
}

// Activate validates the binding and publishes its snapshot. It panics with
// errcode.RPCUnregistered when a declared procedure has no handler, leaving the
// binding unpublished and configurable so Activate can be retried. Activating an
// active binding does nothing.
func (b *Binding) Activate() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.active.Load() {
		return
	}
	for _, name := range b.order {
		if b.staged[name].handler == nil {
			panic(errcode.New(errcode.RPCUnregistered, "missing server handler for rpc procedure: "+name, nil))
		}
	}
	b.live.mu.Lock()
	for _, name := range b.order {
		b.live.procs[name] = b.staged[name]
		b.live.order = append(b.live.order, name)
	}
	for _, mw := range b.middlewares {
		b.live.middlewares = append(b.live.middlewares, mw)
	}
	b.live.mu.Unlock()
	// The store follows the publication under live.mu, so a reader that sees
	// Active also sees every staged write.
	b.active.Store(true)
}

// HTTPHandler returns the HTTP handler of the activated snapshot. It panics if
// the binding is not active.
func (b *Binding) HTTPHandler(opts ...HTTPHandlerOption) http.Handler {
	b.mustBeActive()
	return b.live.HTTPHandler(opts...)
}

// BatchHandler returns the batch handler of the activated snapshot. It panics if
// the binding is not active.
func (b *Binding) BatchHandler(opts BatchOptions) http.Handler {
	b.mustBeActive()
	return BatchHandler(b.live, opts)
}

// BindForm registers proc on the binding as the typed action plus the progressive
// form endpoint, like HandleForm does on a Registry. The returned handler answers
// 503 until the binding is active and then serves from the snapshot.
func BindForm[In, Out any](
	b *Binding,
	proc FormProc[In, Out],
	decode func(values map[string][]string) (In, error),
	fn func(context.Context, In) (Out, error),
	opts ...FormHandlerOption,
) http.Handler {
	if b == nil || decode == nil || fn == nil {
		panic(errcode.New(errcode.RPCUnregistered, "invalid rpc.BindForm arguments", nil))
	}
	if !isValidProcName(proc.Name) {
		panic(errcode.New(errcode.RPCInvalidName, "invalid rpc form name: "+proc.Name, nil))
	}
	scratch := NewRegistry()
	m := Action[In, Out](scratch, proc.Name, formActionOptions(proc)...).meta()
	m.reg = b.live
	attachHandler(m, fn)

	b.stageForm(proc.Name, m)

	inner := newFormHandler(b.live, m, proc, decode, opts)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !b.active.Load() {
			writeJSONError(w, http.StatusServiceUnavailable, &StatusError{
				Status:  http.StatusServiceUnavailable,
				Code:    string(errcode.RPCUnregistered),
				Message: "rpc binding is not active",
			})
			return
		}
		inner.ServeHTTP(w, req)
	})
}

// bind applies assign to the staged copy of the contract procedure m. It
// rejects a procedure from another contract, one missing from the snapshot, a
// kind mismatch, a handler already bound and any call after activation.
func (b *Binding) bind(m *procMeta, name string, assign func(*procMeta)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mustBeStaging()
	if m == nil || m.reg != b.contract {
		panic(errcode.New(errcode.RPCUnregistered, "procedure does not belong to the binding contract: "+name, nil))
	}
	s := b.staged[m.name]
	if s == nil || s.kind != m.kind {
		panic(errcode.New(errcode.RPCUnregistered, "procedure is not in the binding snapshot: "+name, nil))
	}
	if s.handler != nil {
		panic(errcode.New(errcode.RPCDupName, "rpc procedure already has a handler in this binding: "+name, nil))
	}
	assign(s)
}

func (b *Binding) stageForm(name string, m *procMeta) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mustBeStaging()
	if _, dup := b.staged[name]; dup {
		panic(errcode.New(errcode.RPCDupName, "duplicate rpc procedure name: "+name, nil))
	}
	b.staged[name] = m
	b.order = append(b.order, name)
}

func (b *Binding) use(mw []Middleware) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mustBeStaging()
	for _, m := range mw {
		if m != nil {
			b.middlewares = append(b.middlewares, m)
		}
	}
}

// resolve maps a shared declaration to this binding's published procedure, or
// nil when the binding is inactive or does not hold it.
func (b *Binding) resolve(m *procMeta) *procMeta {
	if m == nil || (m.reg != b.contract && m.reg != b.live) {
		return nil
	}
	b.live.mu.RLock()
	bound := b.live.procs[m.name]
	b.live.mu.RUnlock()
	if bound == nil || bound.kind != m.kind {
		return nil
	}
	return bound
}

func (b *Binding) mustBeStaging() {
	if b.active.Load() {
		panic(errcode.New(errcode.RPCUnregistered, "rpc binding is active and cannot be changed", nil))
	}
}

func (b *Binding) mustBeActive() {
	if b == nil || !b.active.Load() {
		panic(errcode.New(errcode.RPCUnregistered, "rpc binding is not active", nil))
	}
}
