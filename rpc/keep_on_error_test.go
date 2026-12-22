//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var errKeepOffline = errors.New("offline")

// keepOnErrorTransport answers "<input>1" until *fail is set.
func keepOnErrorTransport(fail *bool) TransportFunc {
	return func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
		if *fail {
			return errKeepOffline
		}
		*(outPtr.(*string)) = in.(string) + "1"
		return nil
	}
}

// keepReader is what QueryHandle, LiveQueryHandle and rx.Resource have in common.
type keepReader interface {
	Data(*rx.Track) (string, bool)
	Err(*rx.Track) error
	Refetch()
}

func checkKeepReader(t *testing.T, step string, q keepReader, want string, wantOK bool, wantErr error) {
	t.Helper()
	synctest.Wait()
	v, ok := q.Data(rx.Untracked())
	err := q.Err(rx.Untracked())
	if v != want || ok != wantOK || !errors.Is(err, wantErr) {
		t.Fatalf("%s: got (%q, %v, %v), want (%q, %v, %v)", step, v, ok, err, want, wantOK, wantErr)
	}
}

// TestQueryKeepOnError covers #212 for the readers built on rx.Resource: the
// value stays after a failed refetch or invalidation of the same input only, and
// only when asked for.
func TestQueryKeepOnError(t *testing.T) {
	tests := []struct {
		name string
		open func(ctx context.Context, def *QueryDef[string, string], in rx.Getter[string]) keepReader
		keep bool
	}{
		{"Resource with WithKeepPrevious", func(ctx context.Context, def *QueryDef[string, string], in rx.Getter[string]) keepReader {
			return def.Resource(ctx, in, rx.WithKeepPrevious[string]())
		}, false},
		{"Resource with WithKeepOnError", func(ctx context.Context, def *QueryDef[string, string], in rx.Getter[string]) keepReader {
			return def.Resource(ctx, in, rx.WithKeepOnError[string]())
		}, true},
		{"UseQuery with WithKeepPreviousData", func(ctx context.Context, def *QueryDef[string, string], in rx.Getter[string]) keepReader {
			return UseQuery(ctx, def, in, WithKeepPreviousData(true), WithKeepDataOnError(false))
		}, false},
		{"UseQuery with WithKeepDataOnError", func(ctx context.Context, def *QueryDef[string, string], in rx.Getter[string]) keepReader {
			return UseQuery(ctx, def, in, WithKeepDataOnError(true))
		}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				def := Query[string, string](NewRegistry(), "keep.query")
				fail := false
				ctx, owner := newQueryMutationTestCtx(t, NewQueryCache(), keepOnErrorTransport(&fail))
				defer owner.Dispose()
				in := rx.New("a")
				q := tc.open(ctx, def, in.Get)
				checkKeepReader(t, "loaded", q, "a1", true, nil)

				kept := ""
				if tc.keep {
					kept = "a1"
				}
				fail = true
				q.Refetch()
				checkKeepReader(t, "refetch failed", q, kept, tc.keep, errKeepOffline)
				def.Invalidate(ctx)
				checkKeepReader(t, "invalidation failed", q, kept, tc.keep, errKeepOffline)

				in.Set("b")
				checkKeepReader(t, "other input failed", q, "", false, errKeepOffline)
				fail = false
				q.Refetch()
				checkKeepReader(t, "recovered", q, "b1", true, nil)
			})
		})
	}
}

// TestUseQueryKeepDataOnErrorOptimistic checks that an optimistic patch stays on
// top of the kept value and that its rollback restores that value, not a blank.
func TestUseQueryKeepDataOnErrorOptimistic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		def := Query[string, string](NewRegistry(), "keep.optimistic")
		fail := false
		ctx, owner := newQueryMutationTestCtx(t, NewQueryCache(), keepOnErrorTransport(&fail))
		defer owner.Dispose()
		in := rx.New("a")
		q := UseQuery(ctx, def, in.Get, WithKeepDataOnError(true))
		checkKeepReader(t, "loaded", q, "a1", true, nil)

		rollback := q.SetOptimistic(func(v string) string { return v + "+patch" })
		fail = true
		q.Refetch()
		checkKeepReader(t, "failed under a patch", q, "a1+patch", true, errKeepOffline)
		rollback()
		checkKeepReader(t, "rolled back", q, "a1", true, errKeepOffline)

		in.Set("b")
		checkKeepReader(t, "other input failed", q, "", false, errKeepOffline)
		rollback = q.SetOptimistic(func(v string) string { return v + "+patch" })
		checkKeepReader(t, "patch without a value", q, "+patch", true, errKeepOffline)
		rollback()
		checkKeepReader(t, "rolled back without a value", q, "", false, errKeepOffline)
	})
}

// TestUseLiveQueryKeepsDataOnError pins that a live query already keeps its data
// after a failed refetch, without an option.
func TestUseLiveQueryKeepsDataOnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		def := Query[string, string](NewRegistry(), "keep.live")
		fail := false
		ctx, owner := newQueryMutationTestCtx(t, NewQueryCache(), keepOnErrorTransport(&fail))
		defer owner.Dispose()
		q := UseLiveQuery[string, string, string](ctx, def, nil, "a", nil)
		checkKeepReader(t, "loaded", q, "a1", true, nil)
		fail = true
		q.Refetch()
		checkKeepReader(t, "refetch failed", q, "a1", true, errKeepOffline)
	})
}
