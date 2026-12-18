package router

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Params represents the matched path parameters for a route (param name -> value).
type Params map[string]string

// Get returns the parameter value for key, or "" if absent.
func (p Params) Get(key string) string {
	if p == nil {
		return ""
	}
	return p[key]
}

// Has reports whether key is present in p.
func (p Params) Has(key string) bool {
	if p == nil {
		return false
	}
	_, ok := p[key]
	return ok
}

// ParamsResult holds the parsed typed parameters alongside any parse error.
type ParamsResult[P any] struct {
	Value P
	Err   error
}

// Go navigates imperatively to to using the *Context bound in ctx.
func Go(ctx context.Context, to string, opts ...NavOption) {
	if rc := From(ctx); rc != nil {
		rc.Navigate(to, opts...)
	}
}

// Replace replaces the current history entry with to using the *Context bound in ctx.
func Replace(ctx context.Context, to string, opts ...NavOption) {
	if rc := From(ctx); rc != nil {
		allOpts := make([]NavOption, 0, len(opts)+1)
		allOpts = append(allOpts, WithReplace())
		allOpts = append(allOpts, opts...)
		rc.Navigate(to, allOpts...)
	}
}

// TypedRoute binds a ServeMux route pattern to strongly typed parameter
// formatting and parsing functions so links, imperative navigation, reactive
// parameter reads, and route registration stay type-safe.
type TypedRoute[P any] struct {
	Pattern string
	Format  func(P) string
	Parse   func(Params) (P, error)
}

// NewTypedRoute constructs a TypedRoute for pattern with format and parse codecs.
func NewTypedRoute[P any](
	pattern string,
	format func(P) string,
	parse func(Params) (P, error),
) TypedRoute[P] {
	return TypedRoute[P]{
		Pattern: pattern,
		Format:  format,
		Parse:   parse,
	}
}

// Path formats p into a URL path using r.Format (falling back to r.Pattern if Format is nil).
func (r TypedRoute[P]) Path(p P) string {
	if r.Format == nil {
		return r.Pattern
	}
	return r.Format(p)
}

// Link renders a router.Link pointing to r.Path(p) with additional items.
func (r TypedRoute[P]) Link(p P, items ...h.Item) h.Node {
	return Link(r.Path(p), items...)
}

// Go navigates imperatively to r.Path(p) via the *Context bound in ctx.
func (r TypedRoute[P]) Go(ctx context.Context, p P, opts ...NavOption) {
	Go(ctx, r.Path(p), opts...)
}

// Replace replaces the current history entry with r.Path(p) via the *Context bound in ctx.
func (r TypedRoute[P]) Replace(ctx context.Context, p P, opts ...NavOption) {
	Replace(ctx, r.Path(p), opts...)
}

// ParseParams parses the current route parameters from ctx using r.Parse.
func (r TypedRoute[P]) ParseParams(ctx context.Context) (P, error) {
	var zero P
	if r.Parse == nil {
		return zero, nil
	}
	rc := From(ctx)
	if rc == nil {
		return r.Parse(nil)
	}
	loc := rc.Location(rx.Untracked())
	return r.Parse(Params(loc.Params))
}

// ParamsResultSignal returns a reactive getter that parses the active route's
// parameters into ParamsResult[P] whenever the router location updates.
func (r TypedRoute[P]) ParamsResultSignal(ctx context.Context) rx.Getter[ParamsResult[P]] {
	rc := From(ctx)
	if rc == nil {
		return func(*rx.Track) ParamsResult[P] {
			if r.Parse == nil {
				return ParamsResult[P]{}
			}
			v, err := r.Parse(nil)
			if err != nil {
				var zero P
				return ParamsResult[P]{Value: zero, Err: err}
			}
			return ParamsResult[P]{Value: v}
		}
	}
	return func(t *rx.Track) ParamsResult[P] {
		if t == nil {
			t = rx.Untracked()
		}
		if rc.live != nil && !rc.committed.Load() {
			_ = rc.live.locSig.Get(t)
		}
		loc := rc.Location(t)
		if r.Parse == nil {
			return ParamsResult[P]{}
		}
		v, err := r.Parse(Params(loc.Params))
		if err != nil {
			var zero P
			return ParamsResult[P]{Value: zero, Err: err}
		}
		return ParamsResult[P]{Value: v}
	}
}

// ParamsSignal returns a reactive getter that parses the active route's
// parameters into P. When parsing fails, it falls back to the zero value of P;
// use ParamsResultSignal when the parse error itself must be observed reactively.
func (r TypedRoute[P]) ParamsSignal(ctx context.Context) rx.Getter[P] {
	resSig := r.ParamsResultSignal(ctx)
	return func(t *rx.Track) P {
		res := resSig(t)
		if res.Err != nil {
			var zero P
			return zero
		}
		return res.Value
	}
}

// Page adapts a typed view function into a standard PageFunc. If r.Parse
// returns an error, it reports the error through the active router error
// boundary (per-layout WithLayoutError or global ErrorPage).
func (r TypedRoute[P]) Page(view func(ctx context.Context, params P) h.Node) PageFunc {
	if view == nil {
		return nil
	}
	return func(ctx context.Context, rc *Context) h.Node {
		var params P
		if r.Parse != nil {
			var raw Params
			if rc != nil {
				raw = Params(rc.Location(rx.Untracked()).Params)
			}
			var err error
			params, err = r.Parse(raw)
			if err != nil {
				if rc != nil {
					rc.setLoadError(err)
				}
				return nil
			}
		}
		return view(ctx, params)
	}
}

// Handle registers r.Pattern on m using view and optional RouteOptions.
func (r TypedRoute[P]) Handle(m *Mux, view func(ctx context.Context, params P) h.Node, opts ...RouteOption) {
	if m == nil {
		return
	}
	m.Handle(r.Pattern, r.Page(view), opts...)
}

// Prefetch pre-triggers lazy binary and loader prefetching for r.Path(p).
func (r TypedRoute[P]) Prefetch(ctx context.Context, p P) {
	Prefetch(ctx, r.Path(p))
}

// PrefetchOnIntent returns an h.Item that prefetches r.Path(p) on hover or focus.
func (r TypedRoute[P]) PrefetchOnIntent(ctx context.Context, p P) h.Item {
	return PrefetchOnIntent(ctx, r.Path(p))
}
