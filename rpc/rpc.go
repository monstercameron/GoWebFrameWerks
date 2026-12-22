package rpc

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	defaultMaxBodyBytes   int64         = 1 << 20  // 1 MiB
	defaultMaxUploadBytes int64         = 10 << 20 // 10 MiB
	defaultTimeout        time.Duration = 30 * time.Second
	defaultMaxGETBytes    int           = 1536
	defaultCacheTTL       time.Duration = 5 * time.Minute
	maxJSONDepth          int           = 64
)

// Registrar provides access to an underlying *Registry. It is implemented by
// *Registry and *app.App (!wasm) to keep rpc acyclic.
type Registrar interface {
	RPCRegistry() *Registry
}

// Procedure is the sealed interface implemented by QueryDef and ActionDef.
type Procedure[In, Out any] interface {
	procedure()
	Name() string
	meta() *procMeta
}

// Codec is an alias for rx.Codec used to encode/decode RPC inputs and outputs.
type Codec = rx.Codec

type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error)        { return marshalJSON(v) }
func (jsonCodec) Unmarshal(data []byte, dst any) error { return unmarshalJSON(data, dst) }

var defaultCodec Codec = jsonCodec{}

// JSONCodec returns the codec RPC uses for its JSON wire format. Pass it to
// app.WithBootCodec so the browser decodes route-loader data that the server
// serialised into __fw_boot. A Registry supplies it by default, so an app
// that uses WithRPC needs no explicit boot codec.
func JSONCodec() Codec { return jsonCodec{} }

// ProcedureKind identifies whether a registered procedure is a Query, Action, Stream, or Upload.
type ProcedureKind uint8

const (
	// KindQuery is a read-only procedure.
	KindQuery ProcedureKind = iota
	// KindAction is a mutating procedure.
	KindAction
	// KindStream is a server-streaming procedure.
	KindStream
	// KindUpload is an upload procedure.
	KindUpload
)

type procConfig struct {
	allowGET            bool
	maxGETBytes         int
	publicCacheable     bool
	staleTime           time.Duration
	cacheTTL            time.Duration
	hasCacheTTL         bool
	swr                 bool
	retryMaxAttempts    int
	retryBaseDelay      time.Duration
	noDedup             bool
	codec               Codec
	timeout             time.Duration
	maxBodyBytes        int64
	tags                []string
	uploadField         string
	allowedContentTypes []string
	maxUploadMemory     int64
}

type procMeta struct {
	name                string
	kind                ProcedureKind
	reg                 *Registry
	allowGET            bool
	maxGETBytes         int
	publicCacheable     bool
	staleTime           time.Duration
	cacheTTL            time.Duration
	swr                 bool
	retryMaxAttempts    int
	retryBaseDelay      time.Duration
	noDedup             bool
	codec               Codec
	timeout             time.Duration
	maxBodyBytes        int64
	tags                []string
	uploadField         string
	allowedContentTypes []string
	maxUploadMemory     int64

	// Form descriptor state, set by HandleForm under reg.mu.
	form          bool
	formMultipart int64

	// Server-side handler state (populated by server_native.go).
	handler       any
	decode        func([]byte) (any, error)
	encode        func(any) ([]byte, error)
	stream        func(context.Context, any, any) error
	streamFactory any
}

// TransportFunc is a pluggable RPC transport hook for testing and custom clients.
type TransportFunc func(ctx context.Context, procName string, kind ProcedureKind, codec Codec, in any, outPtr any) error

type transportKey struct{}

// WithTransport attaches a custom TransportFunc to ctx (used by testkit mocks).
func WithTransport(ctx context.Context, fn TransportFunc) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, transportKey{}, fn)
}

func transportFromContext(ctx context.Context) (TransportFunc, bool) {
	if ctx == nil {
		return nil, false
	}
	fn, ok := ctx.Value(transportKey{}).(TransportFunc)
	return fn, ok && fn != nil
}

type ssrDispatchFunc func(ctx context.Context, m *procMeta, in any) (any, error)
type ssrDispatchKey struct{}
type ssrModeKey struct{}

// IsSSR reports whether ctx is executing inside an SSR render.
func IsSSR(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(ssrModeKey{}).(bool)
	return v
}

func ssrDispatcherFromContext(ctx context.Context) (ssrDispatchFunc, bool) {
	if ctx == nil {
		return nil, false
	}
	fn, ok := ctx.Value(ssrDispatchKey{}).(ssrDispatchFunc)
	return fn, ok && fn != nil
}
