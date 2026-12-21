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

// WithServerBuildVersion opts a Server or UpstreamProxy into build retirement
// using the same values passed to app.WithBuildVersion (current) and
// app.WithToleratedBuildVersions (tolerated), so the application states its
// builds once. It is the same as WithBuildPolicy(NewBuildPolicy(current,
// tolerated...)): a call from the current build, a tolerated build or a legacy
// client that sends no fw-build is accepted, and any other build is ended with
// the terminal reload-required status. An explicit WithBuildPolicy always wins,
// whichever option comes first, and when this option is given more than once
// the first one applies. Without either option nothing is retired.
func WithServerBuildVersion(current string, tolerated ...string) ServerOption {
	return func(c *serverConfig) {
		if c.buildPolicy == nil {
			c.buildPolicy = NewBuildPolicy(current, tolerated...)
		}
	}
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
