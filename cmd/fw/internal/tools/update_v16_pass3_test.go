package tools

import (
	"strings"
	"testing"
)

const updateV16Pass3Header = `package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/auth"
	"github.com/monstercameron/GoWebFrameWerks/column"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/media"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
	"github.com/monstercameron/GoWebFrameWerks/web/push"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
	idbsync "github.com/monstercameron/GoWebFrameWerks/web/storage/idb/sync"
)

var _ = context.Background
var _ = auth.RequestPasskey
var _ = column.DictCol{}
var _ = h.T
var _ = i18n.Locale
var _ = rx.New
var _ = device.Network
var _ = media.UserMedia
var _ = observers.PrefersDark
var _ = push.Subscription
var _ = pwa.Online
var _ = realtime.NewPresence
var _ = storage.Cookie
var _ = idb.All
var _ = idbsync.NewCollection

`

func TestUpdateV16Pass3Rewrites(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
		gone []string
	}{
		{
			name: "get prefix removed",
			body: `func f(ctx context.Context, tx *idb.Tx, db *idb.DB) {
	_, _ = auth.GetPasskey(ctx, auth.PasskeyRequestOptions{})
	_, _ = device.GetCurrentPosition(ctx)
	_, _ = device.GetNetworkInfo(ctx)
	_, _ = media.GetUserMedia(ctx, media.MediaConstraints{})
	_, _ = push.GetSubscription(ctx)
	_, _ = storage.GetCookie(ctx, "a")
	_ = idb.GetAll[string](tx, "s")
	_ = idb.GetAllKeys(tx, "s")
	_, _ = idb.GetRange[string](ctx, db, "s", idb.PageOptions{})
	idb.TxGetRange[string](tx, "s", idb.PageOptions{}, nil)
	_ = idb.TxGetByIndex[string](tx, "s", "i", "k")
	_ = idb.Get[string]
}`,
			want: []string{"auth.RequestPasskey(ctx", "device.CurrentPosition(ctx)", "device.Network(ctx)", "media.UserMedia(ctx", "push.Subscription(ctx)", `storage.Cookie(ctx, "a")`, "idb.All[string](tx", "idb.AllKeys(tx", "idb.Range[string](ctx", "idb.TxRange[string](tx", "idb.TxByIndex[string](tx", "idb.Get[string]"},
			gone: []string{"GetPasskey", "GetCurrentPosition", "GetNetworkInfo", "GetUserMedia", "GetSubscription", "GetCookie", "GetAll", "GetRange", "TxGet"},
		},
		{
			name: "getter results drop Get and Peek",
			body: `func f(ctx context.Context, t *rx.Track) {
	_ = observers.PrefersDark(ctx).Get(t)
	_ = h.If(observers.ReducedMotion(ctx).Get, nil)
	_ = i18n.Locale(ctx).Get(t)
	_ = pwa.Online(ctx).Peek()
	_ = rx.Const(1).Get(t)
	_ = rx.TransitionPending(ctx).Get(rx.Untracked())
	_ = device.ObserveMotion(ctx).Get(t)
}`,
			want: []string{"observers.PrefersDark(ctx)(t)", "h.If(observers.ReducedMotion(ctx), nil)", "i18n.Locale(ctx)(t)", "pwa.Online(ctx)(rx.Untracked())", "rx.Const(1)(t)", "rx.TransitionPending(ctx)(rx.Untracked())", "device.ObserveMotion(ctx)(t)"},
			gone: []string{".Get", ".Peek"},
		},
		{
			name: "variables holding a getter follow it",
			body: `func f(ctx context.Context, t *rx.Track) {
	dark := observers.PrefersDark(ctx)
	_ = dark.Get(t)
	_ = dark.Peek()
	_ = h.If(dark.Get, nil)
}`,
			want: []string{"_ = dark(t)", "_ = dark(rx.Untracked())", "h.If(dark, nil)"},
			gone: []string{"dark.Get", "dark.Peek"},
		},
		{
			name: "chained handles become tracked reads",
			body: `func f(reg *pwa.Registration, prompt *pwa.InstallPrompt, bp *observers.Breakpoints, db *idb.DB, sess *auth.Session, list *idbsync.SyncedList[int], el *realtime.LeaderElection, pr *realtime.Presence[int], coll *idbsync.Collection[int], t *rx.Track) {
	_ = reg.UpdateAvailable().Get(t)
	_ = prompt.CanInstall()(t)
	_ = bp.AtLeast("md").Get(t)
	_ = bp.Below("md")(t)
	_ = db.VersionOutdated().Get(t)
	_ = list.Ready().Get(t)
	_ = sess.Authenticated()(t)
	_ = el.IsLeader().Get(t)
	_ = el.LeaderID().Peek()
	_ = pr.Peers().Get(t)
	_ = coll.Err().Get(t)
	_ = coll.Status().Peek()
	_ = coll.PendingCount()(t)
	_ = coll.Presence().Get(t)
}`,
			want: []string{"reg.IsUpdateAvailable(t)", "prompt.CanInstall(t)", `bp.IsAtLeast(t, "md")`, `bp.IsBelow(t, "md")`, "db.IsVersionOutdated(t)", "list.IsReady(t)", "sess.IsAuthenticated(t)", "el.IsLeader(t)", "el.LeaderID(rx.Untracked())", "pr.Peers(t)", "coll.Err(t)", "coll.Status(rx.Untracked())", "coll.PendingCount(t)", "coll.Presence(t)"},
			gone: []string{".Get(t)", ")(t)", ".Peek()"},
		},
		{
			name: "plain renames",
			body: `func f(q *pwa.Queue, d *column.DictCol, t *rx.Track) {
	_ = q.Paused(t)
	_ = d.GetString(1)
	d.SetString(1, "a")
	_ = d.GetID(1)
}`,
			want: []string{"q.IsPaused(t)", "d.Get(1)", `d.Set(1, "a")`, "d.ID(1)"},
			gone: []string{".Paused(", "GetString", "SetString", "GetID"},
		},
		{
			name: "versioned codec swaps only the old order",
			body: `func f() {
	_ = idb.NewVersionedCodec[int](2, func(int) ([]byte, error) { return nil, nil }, map[uint16]func([]byte) (int, error){}, nil)
}`,
			want: []string{"idb.NewVersionedCodec[int](2, map[uint16]func([]byte) (int, error){}, func(int)"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, got, _ := updateV16Run(t, updateV16Pass3Header+tc.body+"\n", false)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("rewritten file lacks %q:\n%s", w, got)
				}
			}
			body := strings.TrimPrefix(got, updateV16Pass3Header)
			for _, g := range tc.gone {
				if strings.Contains(body, g) {
					t.Errorf("rewritten file still has %q:\n%s", g, got)
				}
			}
			if edits, _ := updateV16Count(res, updateV16Rule); edits == 0 {
				t.Fatalf("no %s edits reported", updateV16Rule)
			}
			res2, got2, _ := updateV16Run(t, got, false)
			if edits2, _ := updateV16Count(res2, updateV16Rule); edits2 != 0 || got2 != got {
				t.Errorf("second run not idempotent: %d edits\n%s", edits2, got2)
			}
		})
	}
}

func TestUpdateV16Pass3ReportOnlyAndUntouched(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string // suggestion that must be reported; empty means nothing is reported
	}{
		{"session get", "_ = sess.Get()", "sess.Peek()"},
		{"session track", "_ = sess.Track(t)", "sess.Get(t)"},
		{"versioned codec new order", "_ = idb.NewVersionedCodec[int](2, map[uint16]func([]byte) (int, error){}, func(int) ([]byte, error) { return nil, nil }, nil)", ""},
		{"versioned codec unknown order", "_ = idb.NewVersionedCodec[int](2, a, b, nil)", "NewVersionedCodec"},
		{"locale type assertion", "_ = i18n.Locale(ctx).(*rx.Signal[string])", "i18n.WithLocaleSignal(ctx, sig)"},
		{"bare err is silent", "_ = coll.Err()", ""},
		{"bare status is silent", "_ = coll.Status()", ""},
		{"error method is silent", "_ = err.Error()", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := updateV16Pass3Header + "func f(ctx context.Context, t *rx.Track) {\n\t" + tc.body + "\n}\n"
			res, got, _ := updateV16Run(t, src, false)
			if got != src {
				t.Fatalf("report-only run changed the file:\n%s", got)
			}
			var found []string
			for _, h := range res.Hints {
				found = append(found, h.Replacement, h.Symbol)
			}
			if tc.want == "" {
				if len(res.Hints) != 0 {
					t.Fatalf("got hints %+v, want none", res.Hints)
				}
				return
			}
			for _, f := range found {
				if f == tc.want {
					return
				}
			}
			t.Fatalf("no hint suggesting %q: %+v", tc.want, res.Hints)
		})
	}
}

func TestUpdateV16Pass3ImplementationsAreReported(t *testing.T) {
	src := updateV16Pass3Header + `type provider struct{}

func (provider) GetUserMedia(ctx context.Context, c media.MediaConstraints) (*media.MediaStream, error) {
	return nil, nil
}

type election struct{}

func (election) IsLeader() *rx.Signal[bool] { return nil }
`
	res, got, _ := updateV16Run(t, src, false)
	if got != src {
		t.Fatalf("file was changed:\n%s", got)
	}
	if len(res.Hints) != 2 {
		t.Fatalf("got %d hints, want 2: %+v", len(res.Hints), res.Hints)
	}
}

func TestUpdateV16Pass3GetterWithoutRxImportIsReported(t *testing.T) {
	src := "package main\n\nimport \"github.com/monstercameron/GoWebFrameWerks/web/pwa\"\n\nfunc f(ctx any) { _ = pwa.Online(ctx).Peek() }\n"
	res, got, _ := updateV16Run(t, src, false)
	if got != src || len(res.Hints) != 1 {
		t.Fatalf("got %d hints, changed=%t, want 1 hint and no change", len(res.Hints), got != src)
	}
}

func TestUpdateV16Pass3UnimportedPackagesAreUntouched(t *testing.T) {
	src := `package main

import (
	"example.com/other/auth"
	"example.com/other/device"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var _ = rx.New

func f(ctx any, t *rx.Track, x interface{ Err() func(*rx.Track) error }) {
	_, _ = auth.GetPasskey(ctx)
	_, _ = device.GetNetworkInfo(ctx)
	_ = x.Err().Get(t)
}
`
	res, got, _ := updateV16Run(t, src, false)
	if got != src || len(res.Edits) != 0 {
		t.Fatalf("foreign packages were rewritten: %+v\n%s", res.Edits, got)
	}
}
