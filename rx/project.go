package rx

// Integer constrains every built-in integer type and types derived from them.
// It excludes floats on purpose: precision is a formatting decision.
type Integer interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr
}

// View returns a Getter[B] that reads src and applies fn to the result. It is
// the cheap projection for one field, a formatter or a method expression:
//
//	h.Text(rx.View(item.Get, Book.Author))
//
// View needs no context and no owner, keeps no cache, and a read allocates
// nothing: the returned closure is the only allocation. Because it is a plain
// closure, reads made through src are tracked by whichever binding calls the
// Getter. Use Map instead when fn is expensive or many bindings share the
// result, since Map memoises. If src or fn is nil the Getter yields the zero
// value of B.
func View[A, B any](src Getter[A], fn func(A) B) Getter[B] {
	// One closure per instantiation: the nil checks live inside it, because
	// every extra closure is linked again for each type shape in the client.
	return func(t *Track) B {
		if src == nil || fn == nil {
			var zero B
			return zero
		}
		return fn(src(t))
	}
}

// Eq returns a Getter[bool] that reports whether src currently equals v. A nil
// src yields a Getter that always reports false.
func Eq[T comparable](src Getter[T], v T) Getter[bool] {
	return func(t *Track) bool {
		return src != nil && src(t) == v
	}
}

// Choose returns a Getter[T] that yields yes while cond is true and no
// otherwise. A nil cond is treated as false. It is named Choose rather than If
// because h.If means conditional rendering.
func Choose[T any](cond Getter[bool], yes, no T) Getter[T] {
	return func(t *Track) T {
		if cond != nil && cond(t) {
			return yes
		}
		return no
	}
}
