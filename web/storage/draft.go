package storage

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Draft manages a crash-safe synchronous localStorage copy of unsaved edits
// backed by a reactive StoredSignal.
type Draft[T any] struct {
	raw    *StoredSignal[string]
	errSig *rx.Signal[error]
	encode func(T) (string, error)
	decode func(string) (T, error)
}

// NewDraft creates a crash-safe localStorage draft bound to ctx and key.
// If encode or decode is nil and T has a built-in StorageCodec (string, int,
// bool, float64), the built-in codec is used automatically.
func NewDraft[T any](
	ctx context.Context,
	key string,
	encode func(T) (string, error),
	decode func(string) (T, error),
) *Draft[T] {
	if encode == nil || decode == nil {
		var zero T
		if c := defaultCodec(zero); c != nil {
			if encode == nil {
				encode = c.Encode
			}
			if decode == nil {
				decode = c.Decode
			}
		}
	}
	return &Draft[T]{
		raw:    LocalSignal(ctx, key, ""),
		errSig: rx.NewEqual[error](nil, func(a, b error) bool { return a == nil && b == nil }),
		encode: encode,
		decode: decode,
	}
}

// Save encodes val and writes it synchronously to localStorage.
// If encoding fails, the existing stored draft is preserved and Err is updated.
func (d *Draft[T]) Save(val T) {
	if d == nil || d.raw == nil {
		return
	}
	if d.encode == nil {
		d.errSig.Set(ErrNoCodec)
		return
	}
	enc, err := d.encode(val)
	if err != nil {
		d.errSig.Set(err)
		return
	}
	d.errSig.Set(nil)
	d.raw.Set(enc)
}

// Clear removes any stored draft from localStorage and resets reactive state.
func (d *Draft[T]) Clear() {
	if d == nil || d.raw == nil {
		return
	}
	d.errSig.Set(nil)
	d.raw.Remove()
}

// Load reads and decodes the current draft if present and valid.
func (d *Draft[T]) Load() (T, bool) {
	var zero T
	if d == nil || d.raw == nil || d.decode == nil {
		return zero, false
	}
	raw := d.raw.Peek()
	if raw == "" {
		return zero, false
	}
	val, err := d.decode(raw)
	if err != nil {
		return zero, false
	}
	return val, true
}

// HasDraft reactively reports whether a valid draft is currently stored.
func (d *Draft[T]) HasDraft(t *rx.Track) bool {
	if d == nil || d.raw == nil {
		return false
	}
	raw := d.raw.Get(t)
	if raw == "" || d.decode == nil {
		return false
	}
	_, err := d.decode(raw)
	return err == nil
}

// Err reactively returns the most recent encode or storage error on this draft.
func (d *Draft[T]) Err(t *rx.Track) error {
	if d == nil {
		return nil
	}
	if err := d.errSig.Get(t); err != nil {
		return err
	}
	if d.raw == nil {
		return nil
	}
	return d.raw.Err(t)
}

// Reconcile merges an unsaved draft against records loaded from durable storage
// (such as IndexedDB) without mutating persisted:
//   - If no draft is present, returns a copy of persisted with didRecover=false.
//   - If a stored draft is corrupt, clears it and returns a copy of persisted.
//   - If the draft's ID is not in persisted, prepends the draft to merged.
//   - If the draft's ID is in persisted and updatedAt(draft) > updatedAt(existing),
//     replaces that entry with the draft.
//   - Otherwise the draft is stale (already persisted or older): clears the draft
//     and returns a copy of persisted with didRecover=false.
func (d *Draft[T]) Reconcile(
	persisted []T,
	idOf func(T) string,
	updatedAt func(T) int64,
) (merged []T, recovered T, didRecover bool) {
	var zero T
	copyPersisted := func() []T {
		if len(persisted) == 0 {
			return nil
		}
		out := make([]T, len(persisted))
		copy(out, persisted)
		return out
	}

	if d == nil || d.raw == nil {
		return copyPersisted(), zero, false
	}
	raw := d.raw.Peek()
	if raw == "" {
		return copyPersisted(), zero, false
	}
	draft, ok := d.Load()
	if !ok {
		d.Clear()
		return copyPersisted(), zero, false
	}
	if idOf == nil {
		return copyPersisted(), zero, false
	}

	draftID := idOf(draft)
	matchIdx := -1
	for i := range persisted {
		if idOf(persisted[i]) == draftID {
			matchIdx = i
			break
		}
	}

	if matchIdx < 0 {
		out := make([]T, 0, len(persisted)+1)
		out = append(out, draft)
		out = append(out, persisted...)
		return out, draft, true
	}

	var draftTS, existingTS int64
	if updatedAt != nil {
		draftTS = updatedAt(draft)
		existingTS = updatedAt(persisted[matchIdx])
	}
	if draftTS > existingTS {
		out := make([]T, len(persisted))
		copy(out, persisted)
		out[matchIdx] = draft
		return out, draft, true
	}

	d.Clear()
	return copyPersisted(), zero, false
}
