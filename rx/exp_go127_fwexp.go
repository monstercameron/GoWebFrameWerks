//go:build fwexp && go1.27

package rx

import "context"

// View returns a lazy reactive Getter[U] applying fn to values read from r.
// Reads track r's source when called with a tracked *Track.
func (r *Row[T]) View[U any](fn func(T) U) Getter[U] {
	if r == nil || fn == nil {
		return func(_ *Track) U {
			var zero U
			return zero
		}
	}
	return func(t *Track) U { return fn(r.Get(t)) }
}

// View returns a lazy reactive Getter[U] applying fn to values read from s.
// Reads track s when called with a tracked *Track.
func (s *Signal[T]) View[U any](fn func(T) U) Getter[U] {
	if s == nil || fn == nil {
		return func(_ *Track) U {
			var zero U
			return zero
		}
	}
	return func(t *Track) U {
		return fn(s.Get(t))
	}
}

// Derive creates a memoized derived *Memo[U] bound to ctx's Owner that tracks s
// and transforms its value with fn.
func (s *Signal[T]) Derive[U any](ctx context.Context, fn func(T) U) *Memo[U] {
	return NewMemoEqual(ctx, nil, func(t *Track) U {
		if s == nil || fn == nil {
			var zero U
			return zero
		}
		return fn(s.Get(t))
	})
}

// View returns a lazy reactive Getter[U] applying fn to values read from m.
// Reads track m when called with a tracked *Track.
func (m *Memo[T]) View[U any](fn func(T) U) Getter[U] {
	if m == nil || fn == nil {
		return func(_ *Track) U {
			var zero U
			return zero
		}
	}
	return func(t *Track) U {
		return fn(m.Get(t))
	}
}

// Derive creates a memoized derived *Memo[U] bound to ctx's Owner that tracks m
// and transforms its value with fn.
func (m *Memo[T]) Derive[U any](ctx context.Context, fn func(T) U) *Memo[U] {
	return NewMemoEqual(ctx, nil, func(t *Track) U {
		if m == nil || fn == nil {
			var zero U
			return zero
		}
		return fn(m.Get(t))
	})
}

// Select creates a memoized projection *Memo[U] bound to ctx's Owner that
// reads the store record via s.Get(t) and projects it with get.
func (s *Store[T]) Select[U any](ctx context.Context, get func(T) U) *Memo[U] {
	return NewMemoEqual(ctx, nil, func(t *Track) U {
		if s == nil || get == nil {
			var zero U
			return zero
		}
		return get(s.Get(t))
	})
}

// MapSlice creates a memoized *Memo[[]U] bound to ctx's Owner that tracks the
// list zero-copy via ContentVersion(t) and maps each row via PeekLen/At(Untracked()).
func (l *KeyedList[K, T]) MapSlice[U any](ctx context.Context, fn func(T) U) *Memo[[]U] {
	return NewMemoEqual(ctx, nil, func(t *Track) []U {
		if l == nil || fn == nil {
			return nil
		}
		_ = l.ContentVersion(t)
		n := l.PeekLen()
		if n == 0 {
			return nil
		}
		out := make([]U, 0, n)
		untracked := Untracked()
		for i := 0; i < n; i++ {
			item, ok := l.At(untracked, i)
			if !ok {
				break
			}
			out = append(out, fn(item))
		}
		return out
	})
}
