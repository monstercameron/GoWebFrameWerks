//go:build !js || !wasm

package grpcws

import "context"

// BuildVersionSource reports the build versions an application serves. It is
// satisfied by *app.App, whose BuildVersions returns the values given to
// app.WithBuildVersion and app.WithToleratedBuildVersions. It is defined here,
// at the consumer, so grpcws does not import app.
type BuildVersionSource interface {
	// BuildVersions returns the current build and the tolerated builds. An
	// empty current build means no build is configured.
	BuildVersions() (current string, tolerated []string)
}

// WithBuildVersionSource opts a Server, UpstreamProxy or routed proxy into
// build retirement using the build versions of src, so the application states
// them once. The source is read on every OPEN, so a source whose versions are
// set after the server is built (for example *app.App before Handler is
// called) takes effect as soon as they are set. While the source reports no
// current build nothing is retired. An explicit WithBuildPolicy always wins,
// whichever option comes first, and when a build option is given more than once
// the first one applies. A nil source is ignored.
func WithBuildVersionSource(src BuildVersionSource) ServerOption {
	return func(c *serverConfig) {
		if src == nil || c.buildPolicy != nil {
			return
		}
		c.buildPolicy = func(ctx context.Context, clientBuild string) (string, bool) {
			current, tolerated := src.BuildVersions()
			return NewBuildPolicy(current, tolerated...)(ctx, clientBuild)
		}
	}
}
