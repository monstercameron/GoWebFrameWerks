//go:build !js || !wasm

package grpcws

import (
	"context"
	"strings"
)

// BuildPolicy decides whether a client build may open calls. It returns the
// server's current build and whether the client build is retired. It is called
// once per OPEN, without any lock held.
type BuildPolicy func(ctx context.Context, clientBuild string) (current string, retired bool)

// NewBuildPolicy returns the policy that matches app.WithBuildVersion and
// app.WithToleratedBuildVersions: the current build and every tolerated build
// are accepted. A client that sends no build (a legacy client) is accepted,
// exactly as the HTTP 426 check accepts a request without X-FW-Build, and an
// empty current build disables retirement.
func NewBuildPolicy(current string, tolerated ...string) BuildPolicy {
	current = strings.TrimSpace(current)
	allowed := make(map[string]struct{}, len(tolerated))
	for _, v := range tolerated {
		if v = strings.TrimSpace(v); v != "" {
			allowed[v] = struct{}{}
		}
	}
	return func(_ context.Context, clientBuild string) (string, bool) {
		clientBuild = strings.TrimSpace(clientBuild)
		if current == "" || clientBuild == "" || clientBuild == current {
			return current, false
		}
		_, ok := allowed[clientBuild]
		return current, !ok
	}
}

// WithBuildPolicy retires calls from client builds the policy rejects. The
// call ends with a terminal FailedPrecondition that carries the
// fw-reload-required and fw-build trailers, before any handler or upstream
// runs, so no request is executed. It applies to Server and UpstreamProxy.
func WithBuildPolicy(p BuildPolicy) ServerOption {
	return func(c *serverConfig) { c.buildPolicy = p }
}

// retireTrailers returns the terminal payload for a retired OPEN, or false
// when the call may proceed.
func (c *serverConfig) retireTrailers(ctx context.Context, open OpenPayload) (TrailersPayload, bool) {
	if c.buildPolicy == nil {
		return TrailersPayload{}, false
	}
	current, retired := c.buildPolicy(ctx, firstValue(open.Metadata, MetadataFWBuild))
	if !retired {
		return TrailersPayload{}, false
	}
	return TrailersPayload{
		Code:    FailedPrecondition,
		Message: "client build is retired; reload required",
		Trailers: Metadata{
			MetadataFWReloadRequired: {"1"},
			MetadataFWBuild:          {current},
		},
	}, true
}
