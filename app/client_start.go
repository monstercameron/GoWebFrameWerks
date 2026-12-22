package app

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/clientmount"
)

// clientConfig returns the parts of a that a client start uses. MountContext
// reads it in the browser and testkit reads it through clientmount.ConfigOf.
func (a *App) clientConfig() clientmount.Config {
	c := clientmount.Config{
		Mux:       a.mux,
		BindI18n:  a.bindI18n,
		BindFlags: a.bindFlags,
		Setup:     a.setupFn,
		OnError:   a.onError,
		OnMount:   a.onMount,
		StartURL:  startURL,
	}
	if a.parallel != nil {
		c.Parallel = a.parallel
	}
	return c
}

// startURL returns the route URL for the parts of a browser location. In hash
// mode the route is the fragment. search and hash keep their "?" and "#".
func startURL(pathname, search, hash string, hashMode bool) string {
	if hashMode {
		if route := strings.TrimPrefix(hash, "#"); route != "" {
			return route
		}
		return "/"
	}
	return normalizeIndexPath(pathname) + search + hash
}
