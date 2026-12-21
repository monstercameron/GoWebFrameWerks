//go:build !js || !wasm

package app

import (
	"slices"
	"sync"
)

// buildVersions holds the rolling-deploy build settings the latest Handler
// call was built with. The zero value means no build version is configured.
type buildVersions struct {
	mu        sync.Mutex
	current   string
	tolerated []string
}

func (b *buildVersions) set(current string, tolerated []string) {
	b.mu.Lock()
	b.current = current
	b.tolerated = slices.Clone(tolerated)
	b.mu.Unlock()
}

// BuildVersions returns the build version and tolerated build versions the
// application serves, as given to WithBuildVersion and
// WithToleratedBuildVersions on the most recent Handler call. It returns an
// empty current build and no tolerated builds until Handler has been called
// with WithBuildVersion. The result is a copy. App satisfies
// grpcws.BuildVersionSource, so an application states its builds once:
// grpcws.NewServer(grpcws.WithBuildVersionSource(application)).
func (a *App) BuildVersions() (current string, tolerated []string) {
	a.builds.mu.Lock()
	defer a.builds.mu.Unlock()
	return a.builds.current, slices.Clone(a.builds.tolerated)
}
