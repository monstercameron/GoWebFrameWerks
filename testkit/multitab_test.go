//go:build !js || !wasm

package testkit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func TestMultiTabSharedIDBAndIsolation(t *testing.T) {
	mt := testkit.NewMultiTab(t)
	if mt.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", mt.Len())
	}
	if mt.TabA() == nil || mt.TabB() == nil || mt.TabA() == mt.TabB() {
		t.Fatalf("expected two distinct non-nil tabs")
	}
	if mt.Tab(-1) != nil || mt.Tab(2) != nil {
		t.Fatalf("expected nil for out-of-range tab index")
	}

	opts := idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: "notes"})
				},
			},
		},
	}

	ctxA := mt.Context(0)
	ctxB := mt.Context(1)

	dbA, err := idb.Open(ctxA, "appdb", opts)
	if err != nil {
		t.Fatalf("TabA idb.Open err = %v", err)
	}
	dbB, err := idb.Open(ctxB, "appdb", opts)
	if err != nil {
		t.Fatalf("TabB idb.Open err = %v", err)
	}

	// Tab A and Tab B write distinct keys into the shared IndexedDB without overwriting each other.
	if err := idb.Put(ctxA, dbA, "notes", "a-1", "from-tab-a"); err != nil {
		t.Fatalf("TabA Put err = %v", err)
	}
	if err := idb.Put(ctxB, dbB, "notes", "b-1", "from-tab-b"); err != nil {
		t.Fatalf("TabB Put err = %v", err)
	}

	gotFromB, ok, err := idb.Get[string](ctxB, dbB, "notes", "a-1")
	if err != nil || !ok || gotFromB != "from-tab-a" {
		t.Fatalf("TabB Get(a-1) = (%q, %v, %v), want (from-tab-a, true, nil)", gotFromB, ok, err)
	}
	gotFromA, ok, err := idb.Get[string](ctxA, dbA, "notes", "b-1")
	if err != nil || !ok || gotFromA != "from-tab-b" {
		t.Fatalf("TabA Get(b-1) = (%q, %v, %v), want (from-tab-b, true, nil)", gotFromA, ok, err)
	}

	// Verify both records remain intact in the shared store.
	var all []string
	if err := dbA.ReadTx(ctxA, []string{"notes"}, func(tx *idb.Tx) error {
		idb.Then(tx, idb.GetAll[string](tx, "notes"), func(vals []string) error {
			all = vals
			return nil
		})
		return nil
	}); err != nil {
		t.Fatalf("ReadTx GetAll err = %v", err)
	}
	if len(all) != 2 || all[0] != "from-tab-a" || all[1] != "from-tab-b" {
		t.Fatalf("GetAll = %v, want [from-tab-a from-tab-b]", all)
	}

	// Verify reactive DOMs remain isolated per tab.
	domA := mt.Mount(0, func(_ context.Context) h.Node {
		sig := rx.New("A-init")
		return h.Div(
			h.P(h.Attr("data-testid", "label"), h.BindText(sig.Get)),
			h.Button(h.T("Update"), h.Click(func() { sig.Set("A-updated") })),
		)
	})
	domB := mt.Mount(1, func(_ context.Context) h.Node {
		sig := rx.New("B-init")
		return h.Div(
			h.P(h.Attr("data-testid", "label"), h.BindText(sig.Get)),
			h.Button(h.T("Update"), h.Click(func() { sig.Set("B-updated") })),
		)
	})

	domA.ByRole("button", "Update").Click()
	if got := domA.ByTestID("label").Text(); got != "A-updated" {
		t.Fatalf("TabA label = %q, want A-updated", got)
	}
	if got := domB.ByTestID("label").Text(); got != "B-init" {
		t.Fatalf("TabB label = %q, want B-init (isolated from TabA)", got)
	}
}

func TestMultiTabBroadcastChannel(t *testing.T) {
	mt := testkit.NewMultiTab(t, 3)
	if mt.Len() != 3 {
		t.Fatalf("Len() = %d, want 3", mt.Len())
	}
	if got := testkit.BroadcastHubFromContext(mt.Context(0)); got != mt.Hub() {
		t.Fatalf("BroadcastHubFromContext(0) = %v, want %v", got, mt.Hub())
	}

	chA, err := mt.OpenChannel(0, "tasks-sync")
	if err != nil {
		t.Fatalf("OpenChannel(0) err = %v", err)
	}
	chB, err := mt.OpenChannel(1, "tasks-sync")
	if err != nil {
		t.Fatalf("OpenChannel(1) err = %v", err)
	}
	chC, err := realtime.OpenChannelWithHub(mt.Context(2), testkit.BroadcastHubFromContext(mt.Context(2)), "tasks-sync")
	if err != nil {
		t.Fatalf("OpenChannelWithHub(2) err = %v", err)
	}

	// Separate MultiTab instance must not receive messages from mt.
	other := testkit.NewMultiTab(t)
	chOther, err := other.OpenChannel(0, "tasks-sync")
	if err != nil {
		t.Fatalf("other.OpenChannel(0) err = %v", err)
	}

	var gotA, gotB, gotC, gotOther []string
	chA.OnMessage(func(b []byte) { gotA = append(gotA, string(b)) })
	chB.OnMessage(func(b []byte) { gotB = append(gotB, string(b)) })
	chC.OnMessage(func(b []byte) { gotC = append(gotC, string(b)) })
	chOther.OnMessage(func(b []byte) { gotOther = append(gotOther, string(b)) })

	if err := chA.Post([]byte("task:created:1")); err != nil {
		t.Fatalf("chA.Post err = %v", err)
	}
	if err := chB.Post([]byte("task:updated:2")); err != nil {
		t.Fatalf("chB.Post err = %v", err)
	}

	if len(gotA) != 1 || gotA[0] != "task:updated:2" {
		t.Fatalf("TabA received %v, want [task:updated:2]", gotA)
	}
	if len(gotB) != 1 || gotB[0] != "task:created:1" {
		t.Fatalf("TabB received %v, want [task:created:1]", gotB)
	}
	if len(gotC) != 2 || gotC[0] != "task:created:1" || gotC[1] != "task:updated:2" {
		t.Fatalf("TabC received %v, want [task:created:1 task:updated:2]", gotC)
	}
	if len(gotOther) != 0 {
		t.Fatalf("isolated MultiTab received %v, want empty", gotOther)
	}
}

func TestMultiTabSharedStorageAndEvents(t *testing.T) {
	mt := testkit.NewMultiTab(t)

	themeA := storage.LocalSignal(mt.Context(0), "theme", "light")
	themeA.Set("dark")

	themeB := storage.LocalSignal(mt.Context(1), "theme", "light")
	if got := themeB.Peek(); got != "dark" {
		t.Fatalf("TabB initial LocalSignal = %q, want dark", got)
	}

	// Simulate cross-tab storage event and verify both tabs observe the update.
	mt.Storage().SimulateStorageEvent(storage.AreaLocal, "theme", "solarized", true)
	mt.TabA().Flush()
	mt.TabB().Flush()

	if got := themeA.Peek(); got != "solarized" {
		t.Fatalf("TabA after storage event = %q, want solarized", got)
	}
	if got := themeB.Peek(); got != "solarized" {
		t.Fatalf("TabB after storage event = %q, want solarized", got)
	}
}

func TestBlockStorageFallback(t *testing.T) {
	env := testkit.New(t)
	blockedCtx := testkit.BlockStorage(env.Ctx())

	// Direct idb.Open must fail with ErrSecurity.
	opts := idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: "items"})
				},
			},
		},
	}
	if _, err := idb.Open(blockedCtx, "localdb", opts); !errors.Is(err, idb.ErrSecurity) {
		t.Fatalf("idb.Open err = %v, want idb.ErrSecurity", err)
	}

	// idb.OpenWithFallback must degrade cleanly to in-memory DB and support CRUD.
	db, degraded, err := idb.OpenWithFallback(blockedCtx, "localdb", opts)
	if err != nil {
		t.Fatalf("idb.OpenWithFallback err = %v", err)
	}
	if !degraded {
		t.Fatalf("expected degraded = true when storage is blocked")
	}
	if err := idb.Put(blockedCtx, db, "items", "k1", "fallback-val"); err != nil {
		t.Fatalf("degraded idb.Put err = %v", err)
	}
	got, ok, err := idb.Get[string](blockedCtx, db, "items", "k1")
	if err != nil || !ok || got != "fallback-val" {
		t.Fatalf("degraded idb.Get = (%q, %v, %v), want (fallback-val, true, nil)", got, ok, err)
	}

	// storage.LocalSignal and SessionSignal must fall back in-memory and report ErrSecurity.
	localSig := storage.LocalSignal(blockedCtx, "filter", "all")
	if got := localSig.Peek(); got != "all" {
		t.Fatalf("LocalSignal default = %q, want all", got)
	}
	if err := localSig.Err(rx.Untracked()); !errors.Is(err, storage.ErrSecurity) {
		t.Fatalf("LocalSignal init Err = %v, want storage.ErrSecurity", err)
	}
	localSig.Set("active")
	if got := localSig.Peek(); got != "active" {
		t.Fatalf("LocalSignal in-memory fallback after Set = %q, want active", got)
	}
	if err := localSig.Err(rx.Untracked()); !errors.Is(err, storage.ErrSecurity) {
		t.Fatalf("LocalSignal write Err = %v, want storage.ErrSecurity", err)
	}

	sessSig := storage.SessionSignal(blockedCtx, "draft", "")
	sessSig.Set("hello")
	if got := sessSig.Peek(); got != "hello" {
		t.Fatalf("SessionSignal in-memory fallback = %q, want hello", got)
	}
	if err := sessSig.Err(rx.Untracked()); !errors.Is(err, storage.ErrSecurity) {
		t.Fatalf("SessionSignal Err = %v, want storage.ErrSecurity", err)
	}

	// Verify WithBlockedStorage supports custom error injection.
	customCtx := testkit.WithBlockedStorage(env.Ctx(), storage.ErrQuotaExceeded, idb.ErrUnavailable)
	if _, err := idb.Open(customCtx, "customdb", opts); !errors.Is(err, idb.ErrUnavailable) {
		t.Fatalf("WithBlockedStorage idb.Open err = %v, want idb.ErrUnavailable", err)
	}
	customSig := storage.LocalSignal(customCtx, "quota-key", "init")
	if err := customSig.Err(rx.Untracked()); !errors.Is(err, storage.ErrQuotaExceeded) {
		t.Fatalf("WithBlockedStorage LocalSignal Err = %v, want storage.ErrQuotaExceeded", err)
	}
}

func TestMultiTabCloseAndSetStorageBlocked(t *testing.T) {
	mt := testkit.NewMultiTab(t)
	ch, err := mt.OpenChannel(0, "lifecycle")
	if err != nil {
		t.Fatalf("OpenChannel err = %v", err)
	}

	mt.SetStorageBlocked(true)
	opts := idb.OpenOpts{
		Migrations: []idb.Migration{
			{Version: 1, Up: func(u *idb.Upgrader) error { return u.CreateStore(idb.StoreSchema{Name: "s"}) }},
		},
	}
	if _, err := idb.Open(mt.Context(0), "blocked-mt", opts); !errors.Is(err, idb.ErrSecurity) {
		t.Fatalf("SetStorageBlocked(true) idb.Open err = %v, want ErrSecurity", err)
	}
	mt.SetStorageBlocked(false)
	if _, err := idb.Open(mt.Context(0), "blocked-mt", opts); err != nil {
		t.Fatalf("SetStorageBlocked(false) idb.Open err = %v, want nil", err)
	}

	mt.Close()
	mt.Close() // idempotent

	if err := ch.Post([]byte("after-close")); !errors.Is(err, realtime.ErrClosed) {
		t.Fatalf("ch.Post after Close err = %v, want realtime.ErrClosed", err)
	}
}

func TestMultiTabContextScopedRealtimeAndStorageIsolation(t *testing.T) {
	mt1 := testkit.NewMultiTab(t, 2)
	mt2 := testkit.NewMultiTab(t, 2)

	// App code calling production realtime.OpenChannel(ctx, name) directly
	// must route through its MultiTab's isolated BroadcastHub (not global defaultHub).
	rtA1, err := realtime.OpenChannel(mt1.Context(0), "app-sync")
	if err != nil {
		t.Fatalf("mt1 tab0 realtime.OpenChannel err = %v", err)
	}
	rtB1, err := realtime.OpenChannel(mt1.Context(1), "app-sync")
	if err != nil {
		t.Fatalf("mt1 tab1 realtime.OpenChannel err = %v", err)
	}
	rtA2, err := realtime.OpenChannel(mt2.Context(0), "app-sync")
	if err != nil {
		t.Fatalf("mt2 tab0 realtime.OpenChannel err = %v", err)
	}
	globalRT, err := realtime.OpenChannel(context.Background(), "app-sync")
	if err != nil {
		t.Fatalf("global realtime.OpenChannel err = %v", err)
	}
	defer func() { _ = globalRT.Close() }()

	var gotRTB1, gotRTA2, gotGlobalRT []string
	rtB1.OnMessage(func(b []byte) { gotRTB1 = append(gotRTB1, string(b)) })
	rtA2.OnMessage(func(b []byte) { gotRTA2 = append(gotRTA2, string(b)) })
	globalRT.OnMessage(func(b []byte) { gotGlobalRT = append(gotGlobalRT, string(b)) })

	if err := rtA1.Post([]byte("note:42")); err != nil {
		t.Fatalf("rtA1.Post err = %v", err)
	}
	if len(gotRTB1) != 1 || gotRTB1[0] != "note:42" {
		t.Fatalf("mt1 tab1 realtime received %v, want [note:42]", gotRTB1)
	}
	if len(gotRTA2) != 0 {
		t.Fatalf("mt2 tab0 realtime leaked message from mt1: %v", gotRTA2)
	}
	if len(gotGlobalRT) != 0 {
		t.Fatalf("global realtime channel leaked message from mt1: %v", gotGlobalRT)
	}

	// App code calling production storage.OpenChannel(ctx, name) and storage.LocalSignal
	// must sync across tabs within mt1 while staying 100% isolated from mt2 and global storage.
	stChA1, err := storage.OpenChannel(mt1.Context(0), "notes-bus")
	if err != nil {
		t.Fatalf("mt1 tab0 storage.OpenChannel err = %v", err)
	}
	stChB1, err := storage.OpenChannel(mt1.Context(1), "notes-bus")
	if err != nil {
		t.Fatalf("mt1 tab1 storage.OpenChannel err = %v", err)
	}
	stChA2, err := storage.OpenChannel(mt2.Context(0), "notes-bus")
	if err != nil {
		t.Fatalf("mt2 tab0 storage.OpenChannel err = %v", err)
	}
	globalStCh, err := storage.OpenChannel(context.Background(), "notes-bus")
	if err != nil {
		t.Fatalf("global storage.OpenChannel err = %v", err)
	}
	defer func() { _ = globalStCh.Close() }()

	var gotStB1, gotStA2, gotGlobalSt []string
	stChB1.Subscribe(func(msg string) { gotStB1 = append(gotStB1, msg) })
	stChA2.Subscribe(func(msg string) { gotStA2 = append(gotStA2, msg) })
	globalStCh.Subscribe(func(msg string) { gotGlobalSt = append(gotGlobalSt, msg) })

	if err := stChA1.Post("reload-notes"); err != nil {
		t.Fatalf("stChA1.Post err = %v", err)
	}
	if len(gotStB1) != 1 || gotStB1[0] != "reload-notes" {
		t.Fatalf("mt1 tab1 storage.OpenChannel received %v, want [reload-notes]", gotStB1)
	}
	if len(gotStA2) != 0 {
		t.Fatalf("mt2 tab0 storage.OpenChannel leaked message from mt1: %v", gotStA2)
	}
	if len(gotGlobalSt) != 0 {
		t.Fatalf("global storage.OpenChannel leaked message from mt1: %v", gotGlobalSt)
	}

	// Verify LocalSignal stays isolated between mt1 and mt2 while syncing within mt1.
	sig1A := storage.LocalSignal(mt1.Context(0), "iso-theme", "light")
	sig1A.Set("nord")
	sig1B := storage.LocalSignal(mt1.Context(1), "iso-theme", "light")
	sig2A := storage.LocalSignal(mt2.Context(0), "iso-theme", "light")
	if got := sig1B.Peek(); got != "nord" {
		t.Fatalf("mt1 tab1 LocalSignal = %q, want nord", got)
	}
	if got := sig2A.Peek(); got != "light" {
		t.Fatalf("mt2 tab0 LocalSignal = %q, want light (isolated from mt1)", got)
	}
}
