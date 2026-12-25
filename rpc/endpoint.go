package rpc

import (
	"context"
	"strings"
)

// DefaultRPCPrefix is the default URL path prefix for RPC procedures.
const DefaultRPCPrefix = "/_fw/rpc/"

type baseURLKey struct{}
type pathPrefixKey struct{}

func normalizeBaseURL(baseURL string) string {
	return strings.TrimRight(strings.TrimSpace(baseURL), "/")
}

func normalizeRPCPrefix(prefix string) string {
	p := strings.TrimSpace(prefix)
	if p == "" {
		return DefaultRPCPrefix
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

// WithBaseURL configures the target base URL for HTTP RPC client calls,
// streams, uploads, and batches on both native and js/wasm targets (for
// example "https://sync.example" or httptest.Server.URL in tests). Passing ""
// clears any base URL inherited from a Client so js/wasm calls stay relative
// to the page origin.
func WithBaseURL(ctx context.Context, baseURL string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, baseURLKey{}, normalizeBaseURL(baseURL))
}

// WithEndpoint configures both the target base URL and path prefix for HTTP RPC
// client calls, streams, uploads, and batches on both native and js/wasm
// targets. An empty prefix defaults to DefaultRPCPrefix ("/_fw/rpc/"). Passing
// an empty baseURL selects same-origin relative URLs on js/wasm, overriding
// any base URL configured on the Client.
func WithEndpoint(ctx context.Context, baseURL, prefix string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithValue(ctx, baseURLKey{}, normalizeBaseURL(baseURL))
	return context.WithValue(ctx, pathPrefixKey{}, normalizeRPCPrefix(prefix))
}

// WithClientEndpoint configures the default target base URL and path prefix on
// a Client constructed via NewClient. Per-call WithBaseURL or WithEndpoint
// values override the corresponding client defaults. An empty prefix keeps
// DefaultRPCPrefix ("/_fw/rpc/").
func WithClientEndpoint(baseURL, prefix string) ClientOption {
	normBase := normalizeBaseURL(baseURL)
	var normPrefix string
	if strings.TrimSpace(prefix) != "" {
		normPrefix = normalizeRPCPrefix(prefix)
	}
	return func(c *clientConfig) {
		c.baseURL = normBase
		c.pathPrefix = normPrefix
	}
}

func resolveBaseURL(ctx context.Context) (string, bool) {
	if ctx != nil {
		if u, ok := ctx.Value(baseURLKey{}).(string); ok {
			return u, u != ""
		}
		if c := clientFromCtx(ctx); c != nil && c.cfg.baseURL != "" {
			return c.cfg.baseURL, true
		}
	}
	return "", false
}

func resolvePathPrefix(ctx context.Context) string {
	if ctx != nil {
		if p, ok := ctx.Value(pathPrefixKey{}).(string); ok && p != "" {
			return p
		}
		if c := clientFromCtx(ctx); c != nil && c.cfg.pathPrefix != "" {
			return c.cfg.pathPrefix
		}
	}
	return DefaultRPCPrefix
}

func resolveProcEndpoint(ctx context.Context, name string) string {
	base, _ := resolveBaseURL(ctx)
	return base + resolvePathPrefix(ctx) + name
}

func resolveTargetURL(ctx context.Context, pathOrURL string) (string, bool) {
	if strings.HasPrefix(pathOrURL, "http://") || strings.HasPrefix(pathOrURL, "https://") {
		return pathOrURL, true
	}
	base, ok := resolveBaseURL(ctx)
	if !ok {
		return pathOrURL, false
	}
	return base + "/" + strings.TrimLeft(pathOrURL, "/"), true
}
