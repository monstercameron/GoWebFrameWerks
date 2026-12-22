package rpc

import (
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Registry holds all declared RPC procedure contracts and, on native servers,
// their registered handlers and middleware chain.
type Registry struct {
	mu          sync.RWMutex
	procs       map[string]*procMeta
	order       []string
	middlewares []any // stores Middleware on !wasm without importing net/http here
}

// NewRegistry creates an empty RPC contract registry.
func NewRegistry() *Registry {
	return &Registry{
		procs: make(map[string]*procMeta),
	}
}

// RPCRegistry implements Registrar.
func (r *Registry) RPCRegistry() *Registry {
	return r
}

// BootCodec returns the codec app uses by default to decode __fw_boot route
// data when WithRPC is set and WithBootCodec is not. It is JSONCodec, which
// matches the server's JSON boot payload.
func (r *Registry) BootCodec() Codec { return JSONCodec() }

// RPCNames returns the registered procedure names in deterministic declaration order.
// It satisfies app.RPCProvider structurally so app (js/wasm) stays zero-reflect
// when rpc is unimported.
func (r *Registry) RPCNames() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}

func isValidProcName(name string) bool {
	if len(name) < 1 || len(name) > 128 {
		return false
	}
	b0 := name[0]
	if !((b0 >= 'a' && b0 <= 'z') || (b0 >= 'A' && b0 <= 'Z') || (b0 >= '0' && b0 <= '9')) {
		return false
	}
	for i := 1; i < len(name); i++ {
		b := name[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-' {
			continue
		}
		return false
	}
	return true
}

func (r *Registry) register(name string, kind ProcedureKind, cfg procConfig) *procMeta {
	if r == nil {
		panic(errcode.New(errcode.RPCUnregistered, "rpc registry is nil", nil))
	}
	if !isValidProcName(name) {
		panic(errcode.New(errcode.RPCInvalidName, "invalid rpc procedure name: "+name, nil))
	}

	codec := cfg.codec
	if codec == nil {
		codec = defaultCodec
	}
	timeout := cfg.timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxBody := cfg.maxBodyBytes
	if maxBody <= 0 {
		if kind == KindUpload {
			maxBody = defaultMaxUploadBytes
		} else {
			maxBody = defaultMaxBodyBytes
		}
	}
	cacheTTL := defaultCacheTTL
	if cfg.hasCacheTTL {
		cacheTTL = cfg.cacheTTL
	}
	maxGET := cfg.maxGETBytes
	if cfg.allowGET && maxGET <= 0 {
		maxGET = defaultMaxGETBytes
	}

	tags := dedupNonEmptyStrings(cfg.tags)
	allowedCTs := dedupNonEmptyStrings(cfg.allowedContentTypes)

	m := &procMeta{
		name:                name,
		kind:                kind,
		reg:                 r,
		allowGET:            cfg.allowGET,
		maxGETBytes:         maxGET,
		publicCacheable:     cfg.publicCacheable,
		staleTime:           cfg.staleTime,
		cacheTTL:            cacheTTL,
		swr:                 cfg.swr,
		retryMaxAttempts:    cfg.retryMaxAttempts,
		retryBaseDelay:      cfg.retryBaseDelay,
		noDedup:             cfg.noDedup,
		codec:               codec,
		timeout:             timeout,
		maxBodyBytes:        maxBody,
		tags:                tags,
		uploadField:         cfg.uploadField,
		allowedContentTypes: allowedCTs,
		maxUploadMemory:     cfg.maxUploadMemory,
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.procs == nil {
		r.procs = make(map[string]*procMeta)
	}
	if _, exists := r.procs[name]; exists {
		panic(errcode.New(errcode.RPCDupName, "duplicate rpc procedure name: "+name, nil))
	}
	r.procs[name] = m
	r.order = append(r.order, name)
	return m
}
