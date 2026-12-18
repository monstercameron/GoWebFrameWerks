package idb

import "context"

// KeyRange describes an inclusive or exclusive lexicographical range of string
// primary keys, mirroring IndexedDB's IDBKeyRange semantics.
type KeyRange struct {
	Lower     string
	Upper     string
	LowerOpen bool
	UpperOpen bool
	HasLower  bool
	HasUpper  bool
}

// KeyRangeOnly returns a KeyRange matching only the exact key k.
func KeyRangeOnly(k string) *KeyRange {
	return &KeyRange{
		Lower:    k,
		Upper:    k,
		HasLower: true,
		HasUpper: true,
	}
}

// KeyRangeLower returns a KeyRange matching keys >= lower (or > lower when open is true).
func KeyRangeLower(lower string, open bool) *KeyRange {
	return &KeyRange{
		Lower:     lower,
		LowerOpen: open,
		HasLower:  true,
	}
}

// KeyRangeUpper returns a KeyRange matching keys <= upper (or < upper when open is true).
func KeyRangeUpper(upper string, open bool) *KeyRange {
	return &KeyRange{
		Upper:     upper,
		UpperOpen: open,
		HasUpper:  true,
	}
}

// KeyRangeBound returns a KeyRange bounded by lower and upper with optional
// open (exclusive) endpoints.
func KeyRangeBound(lower, upper string, lowerOpen, upperOpen bool) *KeyRange {
	return &KeyRange{
		Lower:     lower,
		Upper:     upper,
		LowerOpen: lowerOpen,
		UpperOpen: upperOpen,
		HasLower:  true,
		HasUpper:  true,
	}
}

// Contains reports whether key k falls within r. A nil KeyRange matches all keys.
func (r *KeyRange) Contains(k string) bool {
	if r == nil {
		return true
	}
	if r.HasLower {
		if r.LowerOpen {
			if k <= r.Lower {
				return false
			}
		} else if k < r.Lower {
			return false
		}
	}
	if r.HasUpper {
		if r.UpperOpen {
			if k >= r.Upper {
				return false
			}
		} else if k > r.Upper {
			return false
		}
	}
	return true
}

// PageOptions configures range filtering, ordering, and offset/limit pagination
// for TxGetRange, GetRange, TxForEach, and ForEach.
type PageOptions struct {
	Range   *KeyRange
	Offset  int
	Limit   int
	Reverse bool
}

// PageResult holds a paginated slice of records along with pagination metadata.
type PageResult[T any] struct {
	Items      []T
	Total      int
	HasMore    bool
	NextOffset int
}

func filterRangeIndices(keys []string, kr *KeyRange, reverse bool) []int {
	matched := make([]int, 0, len(keys))
	for i, k := range keys {
		if kr == nil || kr.Contains(k) {
			matched = append(matched, i)
		}
	}
	if reverse {
		for l, r := 0, len(matched)-1; l < r; l, r = l+1, r-1 {
			matched[l], matched[r] = matched[r], matched[l]
		}
	}
	return matched
}

func pageWindow(total, offset, limit int) (start, end int, hasMore bool) {
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return total, total, false
	}
	end = total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return offset, end, end < total
}

// TxGetRange schedules a range-filtered, paginated query inside tx without
// yielding to the browser event loop. The resulting PageResult is delivered to fn.
func TxGetRange[T any](tx *Tx, store string, opts PageOptions, fn func(PageResult[T]) error, codec ...Codec[T]) {
	if tx == nil || fn == nil {
		return
	}
	Then(tx, GetAllKeys(tx, store), func(keys []string) error {
		Then(tx, GetAll[[]byte](tx, store), func(rawVals [][]byte) error {
			n := len(keys)
			if len(rawVals) < n {
				n = len(rawVals)
			}
			matched := filterRangeIndices(keys[:n], opts.Range, opts.Reverse)
			total := len(matched)
			start, end, hasMore := pageWindow(total, opts.Offset, opts.Limit)

			items := make([]T, 0, end-start)
			for _, idx := range matched[start:end] {
				val, err := decodeValue[T](rawVals[idx], codec)
				if err != nil {
					return err
				}
				items = append(items, val)
			}
			return fn(PageResult[T]{
				Items:      items,
				Total:      total,
				HasMore:    hasMore,
				NextOffset: end,
			})
		})
		return nil
	})
}

// TxCountRange schedules a range-filtered count of records in store inside tx
// without yielding to the browser event loop, delivering the count to fn.
// When kr is nil, it delegates directly to TxCount.
func TxCountRange(tx *Tx, store string, kr *KeyRange, fn func(int) error) {
	if tx == nil || fn == nil {
		return
	}
	if kr == nil {
		Then(tx, TxCount(tx, store), fn)
		return
	}
	Then(tx, GetAllKeys(tx, store), func(keys []string) error {
		count := 0
		for _, k := range keys {
			if kr.Contains(k) {
				count++
			}
		}
		return fn(count)
	})
}

// TxForEach schedules a range-filtered iteration inside tx without yielding to
// the browser event loop, invoking fn for each record in the selected window
// until all records are visited or fn returns false.
func TxForEach[T any](tx *Tx, store string, opts PageOptions, fn func(T) bool, codec ...Codec[T]) {
	if tx == nil || fn == nil {
		return
	}
	Then(tx, GetAllKeys(tx, store), func(keys []string) error {
		Then(tx, GetAll[[]byte](tx, store), func(rawVals [][]byte) error {
			n := len(keys)
			if len(rawVals) < n {
				n = len(rawVals)
			}
			matched := filterRangeIndices(keys[:n], opts.Range, opts.Reverse)
			start, end, _ := pageWindow(len(matched), opts.Offset, opts.Limit)
			for _, idx := range matched[start:end] {
				val, err := decodeValue[T](rawVals[idx], codec)
				if err != nil {
					return err
				}
				if !fn(val) {
					return nil
				}
			}
			return nil
		})
		return nil
	})
}

// GetRange executes a read transaction to fetch a range-filtered, paginated
// slice of records from store.
func GetRange[T any](ctx context.Context, db *DB, store string, opts PageOptions, codec ...Codec[T]) (PageResult[T], error) {
	var out PageResult[T]
	if db == nil {
		return out, ErrClosed
	}
	err := db.ReadTx(ctx, []string{store}, func(tx *Tx) error {
		TxGetRange[T](tx, store, opts, func(res PageResult[T]) error {
			out = res
			return nil
		}, codec...)
		return nil
	})
	if err != nil {
		return PageResult[T]{}, err
	}
	return out, nil
}

// CountRange executes a read transaction to count records in store whose keys
// match kr (or all records when kr is nil).
func CountRange(ctx context.Context, db *DB, store string, kr *KeyRange) (int, error) {
	var count int
	if db == nil {
		return 0, ErrClosed
	}
	err := db.ReadTx(ctx, []string{store}, func(tx *Tx) error {
		TxCountRange(tx, store, kr, func(n int) error {
			count = n
			return nil
		})
		return nil
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// ForEach executes a read transaction iterating records in store matching opts,
// stopping early when fn returns false.
func ForEach[T any](ctx context.Context, db *DB, store string, opts PageOptions, fn func(T) bool, codec ...Codec[T]) error {
	if db == nil {
		return ErrClosed
	}
	if fn == nil {
		return nil
	}
	return db.ReadTx(ctx, []string{store}, func(tx *Tx) error {
		TxForEach[T](tx, store, opts, fn, codec...)
		return nil
	})
}
