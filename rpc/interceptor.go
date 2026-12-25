package rpc

import (
	"context"
	"strings"
)

// ClientRequest describes an outgoing client-side RPC request passed through
// registered ClientInterceptor hooks.
type ClientRequest struct {
	Procedure string
	Kind      string // "query", "action", "stream", or "upload"
	Method    string
	Headers   map[string]string
	Body      []byte
}

// ClientResponse describes the HTTP response returned to ClientInterceptor hooks.
type ClientResponse struct {
	StatusCode int
	Headers    map[string]string
	Body       []byte
}

// ClientInvoker invokes the next interceptor in the chain or the underlying
// RPC transport.
type ClientInvoker func(ctx context.Context, req *ClientRequest) (*ClientResponse, error)

// ClientInterceptor wraps outgoing client RPC requests for header injection,
// logging, short-circuiting, error wrapping, response inspection, or retries.
type ClientInterceptor func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error)

// WithClientInterceptor registers one or more client-side interceptors on a
// Client constructed via NewClient. Interceptors execute in registration order
// (outer to inner on request, inner to outer on response).
func WithClientInterceptor(interceptors ...ClientInterceptor) ClientOption {
	return func(c *clientConfig) {
		for _, ic := range interceptors {
			if ic != nil {
				c.interceptors = append(c.interceptors, ic)
			}
		}
	}
}

// Use appends one or more client-side interceptors to c. It is safe for
// concurrent use with outgoing RPC calls.
func (c *Client) Use(interceptors ...ClientInterceptor) {
	if c == nil || len(interceptors) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	next := make([]ClientInterceptor, len(c.cfg.interceptors), len(c.cfg.interceptors)+len(interceptors))
	copy(next, c.cfg.interceptors)
	for _, ic := range interceptors {
		if ic != nil {
			next = append(next, ic)
		}
	}
	c.cfg.interceptors = next
}

// clientInterceptors returns the immutable interceptor slice snapshot for c,
// or nil on the zero-allocation fast path when none are configured.
func (c *Client) clientInterceptors() []ClientInterceptor {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	list := c.cfg.interceptors
	c.mu.RUnlock()
	if len(list) == 0 {
		return nil
	}
	return list
}

func procedureKindString(k ProcedureKind) string {
	switch k {
	case KindQuery:
		return "query"
	case KindAction:
		return "action"
	case KindStream:
		return "stream"
	case KindUpload:
		return "upload"
	default:
		return "query"
	}
}

func runClientInterceptors(ctx context.Context, interceptors []ClientInterceptor, req *ClientRequest, invoke ClientInvoker) (*ClientResponse, error) {
	chain := invoke
	for i := len(interceptors) - 1; i >= 0; i-- {
		ic := interceptors[i]
		if ic == nil {
			continue
		}
		next := chain
		chain = func(c context.Context, r *ClientRequest) (*ClientResponse, error) {
			return ic(c, r, next)
		}
	}
	return chain(ctx, req)
}

func headerGetFold(headers map[string]string, name string) string {
	if len(headers) == 0 {
		return ""
	}
	if v, ok := headers[name]; ok {
		return v
	}
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// AuthHeaderInterceptor returns a ClientInterceptor that sets
// "Authorization: Bearer <token>" on outgoing requests whenever tokenFn(ctx)
// returns a non-empty token.
func AuthHeaderInterceptor(tokenFn func(ctx context.Context) string) ClientInterceptor {
	return func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error) {
		if tokenFn != nil {
			if tok := tokenFn(ctx); tok != "" {
				if req.Headers == nil {
					req.Headers = make(map[string]string, 1)
				}
				req.Headers["Authorization"] = "Bearer " + tok
			}
		}
		return next(ctx, req)
	}
}

// HeaderInterceptor returns a ClientInterceptor that injects a static set of
// HTTP headers onto every outgoing RPC request.
func HeaderInterceptor(headers map[string]string) ClientInterceptor {
	if len(headers) == 0 {
		return func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error) {
			return next(ctx, req)
		}
	}
	copied := make(map[string]string, len(headers))
	for k, v := range headers {
		if k != "" {
			copied[k] = v
		}
	}
	return func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error) {
		if req.Headers == nil {
			req.Headers = make(map[string]string, len(copied))
		}
		for k, v := range copied {
			req.Headers[k] = v
		}
		return next(ctx, req)
	}
}
