package rx

import "context"

// Map returns a reactive Getter[B] derived by applying fn to the value read
// from src. When ctx carries an active rx.Owner, the derivation is backed by
// an Owner-scoped Memo so repeated reads are cached until src's dependencies
// change. If ctx has no active Owner, Map falls back to a direct reactive
// closure calling fn(src(t)). If src or fn is nil, the returned getter yields
// the zero value of B.
//
// Map is the memoised variant of View: prefer it when fn is expensive or many
// bindings subscribe to the result. For a cheap projection (one field, a
// comparison, a formatter) use View, which needs no context.
func Map[A, B any](ctx context.Context, src Getter[A], fn func(A) B) Getter[B] {
	return MapEqual(ctx, src, nil, fn)
}

// MapEqual returns a reactive Getter[B] derived by applying fn to src, using eq
// to suppress downstream notifications when the mapped output is unchanged.
// When ctx carries an active rx.Owner, the derivation is backed by NewMemoEqual.
// If ctx has no active Owner, MapEqual falls back to a direct reactive closure
// calling fn(src(t)). If src or fn is nil, the returned getter yields the zero
// value of B.
func MapEqual[A, B any](ctx context.Context, src Getter[A], eq func(a, b B) bool, fn func(A) B) Getter[B] {
	if src == nil || fn == nil {
		return func(_ *Track) B {
			var zero B
			return zero
		}
	}
	owner, ok := OwnerFromContext(ctx)
	if !ok || owner == nil || owner.Disposed() {
		return func(t *Track) B {
			return fn(src(t))
		}
	}
	m := NewMemoEqual(ctx, eq, func(t *Track) B {
		return fn(src(t))
	})
	return m.Get
}
