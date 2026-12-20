# 19 — Domain-First Apps: Architecture of the Restaurant Demo

Most guides in this series start from the screen: a component, its signals, its events. This one starts from the rules. [`examples/15-restaurant`](../examples/15-restaurant) is a complete restaurant terminal (floor plan, ordering, kitchen display, split billing, reports, six languages, undo, two-tab sync) and it is the clearest argument this repository makes for building real applications in Go. Its shape is simple to state: **all business rules live in plain Go packages that know nothing about the browser or the framework, and the UI only renders them.**

The numbers, measured from the source: about 3,500 lines of domain code (`money`, `menu`, `pos`, `sim`, `report`; 3,700 with the `wire` codec) hold every rule, and about 1,000 lines of ordinary Go tests cover them natively, with no browser. The UI layer in the example's root package is about 5,000 lines and only turns state into DOM. A browser end-to-end script ([e2e.mjs](../examples/15-restaurant/e2e.mjs), about 840 lines) then checks that the screens are wired to the state, which is all it has to prove.

Read [00 — Core Concepts](00-concepts.md) and [15 — Component Patterns](15-component-patterns.md) first. This guide assumes you know `rx.Signal`, `rx.KeyedList` and `h.For`.

---

## 1. When to Use This Pattern

| Situation | Use | Why |
| --- | --- | --- |
| Rules touch many entities at once (paying a bill closes an order, frees a table, writes a report row) | **Domain-first** | One mutation must update several lists atomically. Per-component state makes each screen re-derive the same facts and drift apart. |
| The same state shows on several screens (floor plan, table page, kitchen display, reports) | **Domain-first** | One source of truth. Screens are views over it. |
| You need undo/redo, snapshots, save/restore, or tab sync | **Domain-first** | They are easy to build on one value and hard to build on state scattered across components. |
| You want to test rules without a browser, or drive the app from a script | **Domain-first** | A plain Go package runs in `go test`, in a simulator, and in the browser unchanged. |
| A form, a toggle, a modal, a search box | Per-component state | `rx.New`, `rx.NewStore` and `rx.Field` from [15 §2](15-component-patterns.md) are the right size. Do not model a dialog's open flag in the domain. |
| A list of independent records with no cross-record rules (notes, todos, bookmarks) | Per-component state plus a keyed collection | See [§9](#9-which-storage-to-use-when). |

The two coexist inside the demo: transient UI state (which dialog is open, the selected seat, a draft discount) stays in signals owned by the component that needs it. Only facts the restaurant itself would recognise belong in the domain.

A useful test: if you could describe the state to a colleague without mentioning the screen ("table 4 has an open order with three lines and a pending ticket"), it is domain state.

---

## 2. The Layers and the Dependency Rule

```text
examples/15-restaurant/
├── money/     amounts in minor units, currencies, basis-point rates
├── menu/      the catalogue: items, modifier groups, prices
├── pos/       the World: tables, orders, tickets, bills, payments, rules
├── sim/       deterministic seeded guests and kitchen; generated bill history
├── report/    aggregation and search over closed bills
├── wire/      reflection-free binary codec for snapshots
└── (root)     the state layer (store.go, persist.go, loop.go) and the screens
```

The dependency rule is the whole design:

> **Domain packages never import the framework.** `money`, `menu`, `pos`, `sim` and `report` import only the standard library and each other. The root package imports them, never the other way round.

You can check it with one command:

```bash
go list -deps ./examples/15-restaurant/pos ./examples/15-restaurant/sim ./examples/15-restaurant/report | grep GoWebFrameWerks
```

Only the demo's own domain packages should appear. This is what lets the same `pos.World` run in `go test` on your laptop, inside the simulator, in the Wasm client, and during server-side rendering. It also keeps the rule code free of `rx.Track` and context plumbing, so reading it requires no knowledge of the framework.

Two details keep the boundary honest:

- **Rules report errors as data.** `pos` returns a typed `*pos.Error` carrying a short code such as `sold_out`. The state layer turns the code into a translated toast. The domain never formats a user-facing string.
- **Time is an input.** The domain reads `World.Now`, never a clock. The state layer advances it with `World.Advance`, the simulator advances it with `Sim.Step`, and tests advance it by hand.

---

## 3. The Domain: Plain Data and Plain Methods

`pos.World` is an ordinary struct: tables, orders by ID, tickets, waitlist, reservations, closed bills, settings, and counters for the next ID of each kind. Every rule is a method that validates, mutates and returns an error (from [pos/order.go](../examples/15-restaurant/pos/order.go), abridged):

<!-- docsnippets:skip abridged excerpt of pos/order.go; names come from the pos package -->
```go
func (w *World) AddLine(orderID int, item string, qty, seat int, sel []menu.Sel, note string) (int, error) {
	o, err := w.order(orderID)
	if err != nil {
		return 0, err
	}
	if !o.editable() {
		return 0, fail("order_locked")
	}
	if w.SoldOut[item] {
		return 0, fail("sold_out")
	}
	if qty < 1 || qty > 99 {
		return 0, fail("quantity")
	}
	// ... validate seat and modifiers, merge into an identical draft line ...
	w.touchOrder(o) // bump Order.Rev and World.Rev
	w.refresh(o)    // recompute the owning table's status
	return id, nil
}
```

Two conventions make the rest of the architecture possible:

1. **A mutation either succeeds completely or returns an error without partial effects.** Checks come first, changes after.
2. **Every mutation bumps a revision.** `touchOrder` and `touchTable` (in [pos/types.go](../examples/15-restaurant/pos/types.go)) increment `Rev` on the changed entity and on the world. Revisions are how the UI later learns what changed without comparing whole structures.

The domain also provides `World.Clone`, `World.SnapshotOrder`, `World.RestoreOrder`, `World.Encode`/`pos.Decode` and `World.Digest`. Those five are what undo, persistence and testing are built from.

---

## 4. The State Layer: `Store.Do` and Reconciliation

The root package's `Store` ([store.go](../examples/15-restaurant/store.go)) holds the `*pos.World` and a set of reactive projections of it: `rx.KeyedList` values for tables, orders, tickets, the waitlist and reservations, plus a few signals for the clock and settings. Screens read the projections; **nothing writes to them except `sync`**.

### 4.1 One doorway for changes

<!-- docsnippets:skip abridged excerpt of examples/15-restaurant, which compiles in that module -->
```go
// Do runs a domain mutation. Rule violations are shown to the user as a
// translated toast; the return value is false when the mutation was refused.
func (s *Store) Do(fn func(w *pos.World) error) bool {
	if err := fn(s.W); err != nil {
		s.Fail(err)
		return false
	}
	s.syncAll()
	return true
}
```

Every button handler goes through it, so there is exactly one place where "something changed" is decided. From [floor.go](../examples/15-restaurant/floor.go):

<!-- docsnippets:skip abridged excerpt of examples/15-restaurant, which compiles in that module -->
```go
h.Click(func() { st.Do(func(w *pos.World) error { w.CancelReservation(r.ID); return nil }) })
```

The handler contains no rule and no state update, only the name of a domain operation. Refusals, announcements to assistive technology and saving all happen behind `Do` and `Fail`, so no screen can forget them.

### 4.2 Views, keyed lists and revisions

A table tile needs more than a `pos.Table`: it also shows the running total and the number of lines still in the kitchen. The store defines a view type that adds those figures ([store.go](../examples/15-restaurant/store.go)):

```go
package restaurant

import (
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
)

type TableView struct {
	pos.Table
	Total   money.Amount
	Lines   int
	Pending int
}
```

After every change, `sync` builds the views from the world and hands them to `rx.Reconcile` or `rx.ReconcileEqual`. These diff the fresh slice against the live `rx.KeyedList` by key inside one `rx.Batch`: unchanged rows keep their identity and notify nobody, changed rows update in place, and inserts, removals and reorders are applied to the list. Orders and tickets are large structs, so the store gives their lists an equality function that compares only the ID and the revision, which the domain bumped:

```go
package restaurant

import "github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"

func eqOrder(a, b pos.Order) bool { return a.ID == b.ID && a.Rev == b.Rev }
```

The list and the sync step use it:

<!-- docsnippets:skip abridged excerpt of examples/15-restaurant, which compiles in that module -->
```go
s.Orders = rx.NewKeyedListEqual(nil, func(o pos.Order) int { return o.ID }, eqOrder)

// inside sync, abridged:
rx.Batch(s.ctx, func() {
	views := make([]TableView, len(s.W.Tables))
	for i, t := range s.W.Tables {
		views[i] = TableView{Table: t}
		if o := s.W.Orders[t.Order]; o != nil {
			views[i].Total, views[i].Lines, views[i].Pending = orderSummary(o)
		}
	}
	add(rx.Reconcile(s.ctx, s.Tables, views))
	add(rx.ReconcileEqual(s.ctx, s.Orders, orders, eqOrder))
	// ... tickets, waitlist, reservations, clock, settings ...
})
```

`Reconcile` returns a `rx.ReconcileStats` (`Updated`, `Inserted`, `Removed`, `Unchanged`, `Reordered`); the demo sums the first three to show "rows repainted per tick" in its performance panel ([perf.go](../examples/15-restaurant/perf.go)). Seeing that number stay near zero while the clock ticks is the quickest way to confirm the design is working.

### 4.3 Screens only render

A screen binds each tile to its row. Fine-grained bindings update one text node or attribute when that row's value changes ([floor.go](../examples/15-restaurant/floor.go), abridged):

<!-- docsnippets:skip abridged excerpt of examples/15-restaurant, which compiles in that module -->
```go
h.ForEach(view, func(ctx context.Context, row rx.Read[TableView]) h.Node {
	return tableTile(ctx, st, d, row)
})

// in tableTile:
statusOf := func(t *rx.Track) pos.Status { return row.Get(t).Status }
h.BindAttr("data-status", func(t *rx.Track) string { return statusOf(t).Key() })
```

The tile function runs once per row. After that, only the bindings that read a changed field re-run. So paying one bill repaints one tile, not the floor.

### 4.4 Roles, guards and languages

Roles are domain data (`pos.Role`: `Server`, `Bartender`, `Manager`); the signed-in role is a persisted signal on the store. Manager-only screens sit behind route guards ([app.go](../examples/15-restaurant/app.go)):

<!-- docsnippets:skip abridged excerpt of examples/15-restaurant, which compiles in that module -->
```go
func managerGuard(ctx context.Context, _ *router.Context) router.GuardResult {
	if useStore(ctx).CurrentRole(rx.Untracked()) == pos.Manager {
		return router.Allow()
	}
	return router.SafeLocalRedirect("/floor?denied=1", "/floor", 302)
}
```

Routes opt in per screen:

<!-- docsnippets:skip abridged excerpt of examples/15-restaurant, which compiles in that module -->
```go
r.Handle("/reports", safe(reportsPage), router.WithGuard(managerGuard))
```

The store reaches screens through scoped dependency injection: `app.WithProvideFactory(storeKey, NewStore)` registers it per app (and per server-side request), and `useStore(ctx)` calls `rx.MustUse`. There is no package-level store, which keeps concurrent SSR renders isolated (see the zero-global-state rule in [AGENTS.md](../AGENTS.md)).

Six languages come from the `i18n` bundle ([msgs.go](../examples/15-restaurant/msgs.go) and the `msgs_*.go` catalogs), with names and money formatted per locale. The domain stays language-free: menu items carry a name per locale, and error codes map to translated messages in the store. A test, `TestEveryReferencedMessageExists` in [msgs_test.go](../examples/15-restaurant/msgs_test.go), scans the sources for message keys and fails if any catalog lacks one.

---

## 5. Undo, Redo and Snapshots

Because the world is one value with `Clone` and snapshot helpers, undo is a few lines. The store records an `rx.Command` holding before and after snapshots of the one order that changed ([store.go](../examples/15-restaurant/store.go)):

<!-- docsnippets:skip abridged excerpt of examples/15-restaurant, which compiles in that module -->
```go
func (s *Store) Undoable(orderID int, label string, fn func(w *pos.World) error) bool {
	before := s.W.SnapshotOrder(orderID)
	if !s.Do(fn) {
		return false
	}
	after := s.W.SnapshotOrder(orderID)
	s.History.Record(rx.Command{
		Label: label,
		Do:    func() { s.W.RestoreOrder(after); s.syncAll() },
		Undo:  func() { s.W.RestoreOrder(before); s.syncAll() },
	})
	return true
}
```

`History` is an `rx.CommandHistory` (`rx.NewCommandHistory(ctx)`); `Undo`, `Redo` and the reactive `CanUndo`/`CanRedo` come with it. Three choices are worth copying:

- **Snapshot the smallest unit that can change.** An order is small, so a whole-order snapshot is cheap. Snapshotting the entire world per keystroke would not be.
- **Restore through the domain.** `RestoreOrder` copies the snapshot, keeps the live revision counter moving forward, and calls `touchOrder`, so the reconciler sees the change like any other.
- **Scope what is undoable.** Ordering changes are undoable; paying a bill is not, because money has moved. Clear the history when the state under it is replaced wholesale (`History.Clear()` after adopting a snapshot or resetting).

Whole-world snapshots exist too, but for a different job: persistence and tab sync, below.

---

## 6. Persistence and Tab Sync

The domain knows how to write itself. `World.Encode(*wire.Writer)` and `pos.Decode(*wire.Reader)` use the small [wire](../examples/15-restaurant/wire/wire.go) codec: varints, length-prefixed strings, URL-safe base64, no `reflect`, no `encoding/json`. That is a deliberate size decision for the Wasm client (the package comment says `encoding/json` cost this app megabytes), and it means a decode failure is a returned error, not a panic.

The store ([persist.go](../examples/15-restaurant/persist.go)) saves the whole snapshot and reuses the same string for cross-tab sync:

<!-- docsnippets:skip abridged excerpt of examples/15-restaurant, which compiles in that module -->
```go
saved := storage.LocalSignal(s.ctx, saveKey, "")
bus := realtime.OpenTabBus(s.ctx, "fw.restaurant.sync", realtime.Codec[string](stringCodec{}))

save := func() {
	raw, err := s.encode()
	if err != nil {
		return
	}
	saved.Set(raw) // localStorage
	s.broadcast(raw) // other tabs
}
s.saveSoon = func() { dirty = true; throttled() } // throttled = rx.Throttle(ctx, 400ms, save)
```

On the receiving side, a tab decodes the snapshot, replaces its world, clears undo history and reconciles. A tab ignores its own messages by embedding a per-tab ID at the head of the snapshot, and `adopt` reports whether the snapshot came from another tab so the receiver can sync without saving again (the "echo" that would otherwise bounce forever):

<!-- docsnippets:skip abridged excerpt of examples/15-restaurant, which compiles in that module -->
```go
bus.Subscribe(func(raw string) {
	if s.adopt(raw) {
		s.syncAll0() // reconcile, but do not schedule a save
	}
})
```

The conflict rule is written down in the file: **whole state, last writer wins**. That is the right trade for one device with two tabs. It is not a multi-user protocol; for that you need the operations themselves (see [§8](#8-where-it-stops-scaling)).

Two smaller points: a pending save is flushed when the page hides, so a change made inside the throttle window survives a reload; and a tab with nothing pending writes nothing, so it cannot clobber a newer state written by another tab.

---

## 7. Testing: Domain Natively, UI Thinly

### 7.1 Rules as table tests

Domain tests need no browser, no framework and no test harness. They follow the repo's table-driven style (adapted from [pos/pos_test.go](../examples/15-restaurant/pos/pos_test.go)):

<!-- docsnippets:skip excerpt of pos/pos_test.go, which compiles inside package pos -->
```go
package pos

import (
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
)

func TestAddLineRules(t *testing.T) {
	tests := []struct {
		name    string
		soldOut bool
		qty     int
		want    string // error code, "" for success
	}{
		{"accepts a normal line", false, 1, ""},
		{"refuses a sold-out item", true, 1, "sold_out"},
		{"refuses a zero quantity", false, 0, "quantity"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWorld(menu.Default())
			o, err := w.Seat(1, 2, "s1", "")
			if err != nil {
				t.Fatalf("Seat: %v", err)
			}
			w.SoldOut["fries"] = tc.soldOut
			_, err = w.AddLine(o.ID, "fries", tc.qty, 0, nil, "")
			var pe *Error
			got := ""
			if errors.As(err, &pe) {
				got = pe.Code
			}
			if got != tc.want {
				t.Errorf("AddLine error code got %q, want %q", got, tc.want)
			}
		})
	}
}
```

Because the money is integer minor units and rates are basis points (`money.Amount`, `money.BasisPoints`), totals, tax modes, split bills and refunds are exact and testable with plain `==`.

### 7.2 A thin end-to-end layer

What the native tests cannot show is that a click reaches `Store.Do` and the right tile repaints. That is the job of [e2e.mjs](../examples/15-restaurant/e2e.mjs) in a real browser, plus a handful of Go tests that render screens through `testkit` (for example `TestScreenPanicShowsRecoveryScreen` in [crash_test.go](../examples/15-restaurant/crash_test.go), which checks the `h.ErrorBoundary` wrapper renders a recovery screen with a way back instead of a blank page). When something fails, the first question is "domain or wiring?", and the split answers it: the native domain suite is green, so look at the screen.

---

## 8. A Deterministic Simulator as Test and Demo Driver

`sim.Sim` plays a restaurant evening: guests arrive, are seated, order in rounds, the kitchen cooks, bills are split, paid and tipped. It is built to be reproducible:

- Its random source is a tiny SplitMix64 generator whose state is an exported field ([sim/rand.go](../examples/15-restaurant/sim/rand.go)), so a running simulation can be saved and resumed mid-evening.
- It never reads a clock. `Sim.Step(w, seconds)` advances the world's own clock, so the same seed and the same sequence of steps always give the same evening.
- It drives the world only through the same public methods the UI calls (`Seat`, `AddLine`, `Pay`, ...). It is a second client of the domain, not a back door.

That gives you three things for free.

**Property tests.** `World.Digest` is an FNV-1a fingerprint of observable state, so "same seed, same evening" is one comparison ([sim/sim_test.go](../examples/15-restaurant/sim/sim_test.go), abridged):

<!-- docsnippets:skip excerpt of sim/sim_test.go, which compiles inside package sim -->
```go
func playService(t *testing.T, seed uint64, seconds int64) *pos.World {
	t.Helper()
	w := pos.NewWorld(menu.Default())
	s := New(seed)
	for done := int64(0); done < seconds; done += 60 {
		s.Step(w, 60)
	}
	return w
}

func TestSameSeedSameEvening(t *testing.T) {
	a, b := playService(t, 42, 4*3600), playService(t, 42, 4*3600)
	if a.Digest() != b.Digest() {
		t.Errorf("digest got %x, want %x", b.Digest(), a.Digest())
	}
}
```

The suite also checks that step size does not change the evening, and that every closed bill reconciles to its payments. Four simulated hours exercise more rule combinations than any hand-written scenario.

**A demo driver.** The `/sim` screen's play button flips `Store.Running`. The service loop in [loop.go](../examples/15-restaurant/loop.go) (`rx.Every` at 100 ms) then calls `Sim.Step` instead of `World.Advance`, runs `sync`, and the floor comes alive with real, rule-checked traffic at a chosen speed, including a rush-hour mode. Nothing in the UI is faked.

**Load.** `sim` also generates thousands of closed bills for the reports ([sim/history.go](../examples/15-restaurant/sim/history.go)) from a seed instead of shipping a fixture file. The history is regenerated on load, so it does not bloat the saved state.

---

## 9. Which Storage to Use When

The demo saves one snapshot of one model. That is not the only shape of app, and the framework has two storage families for the other shapes. Pick by the shape of your data and how it changes.

| Your data | Use | Why |
| --- | --- | --- |
| Small preferences (role, theme, language, last filter) | `storage.LocalSignal` / `storage.SessionSignal` | A reactive signal backed by Web Storage. Typed codecs for `string`, `int`, `bool`, `float64`, or your own via `storage.WithCodec`; `storage.WithVersion` adds a schema version and a migration function. Failures (blocked storage, quota) keep the in-memory value and surface through `Err(t)`. |
| One unsaved draft that must survive a crash | `storage.NewDraft` | Synchronous buffer with `Save`, `Load`, `Clear`. |
| **One domain model that changes as a unit** (this demo) | A single snapshot: `LocalSignal[string]` holding an encoded world, plus `realtime.OpenTabBus` for tab sync | Cross-entity rules and undo want one value. A snapshot is the simplest thing that keeps it consistent. Limited by size ([§10](#10-where-it-stops-scaling)). |
| **A list of independent records** (notes, tasks, contacts, messages) | `idb.NewCollection` or `idb.NewKeyedCollection` on an `idb.DB` from `idb.OpenWithFallback` | One IndexedDB row per record. Put and delete only what changed, never rewrite the rest. |
| Large blobs or files | `storage.WriteFile` / `storage.ReadFile` (OPFS) | Not in a signal, not in a record. |
| Records that must also sync to a server | `idbsync` (`web/storage/idb/sync`) | A local-first engine over `idb` with an outbox queue and conflict resolution such as `LastWriteWins`. |

How the keyed collections behave, from the package documentation:

- `idb.NewCollection[T](ctx, db, idb.CollectionOptions[T]{...})` binds an object store to a live, sorted `*rx.KeyedList[string, T]`, reachable as `col.List()`. `idb.KeyedCollection[K, T]` is the same with a typed key and a `FormatKey` function; `Collection[T]` is an alias for `KeyedCollection[string, T]`.
- Options include `Store`, `Codec`, `Key`, `Equal` (row equality, as in `ReconcileEqual`), `Less` (display order), `Channel` (cross-tab sync over a named `BroadcastChannel`) and `ExistingList`, which attaches persistence to a list you already created so there is a single copy in memory.
- `Put`, `PutMany`, `Delete`, `DeleteMany` and `Replace` update the list optimistically and enqueue the IndexedDB write on a FIFO write queue; `Flush` waits for pending writes; `Err(t)` and `IsLoading(t)` are reactive. Use the `...Many` forms for bulk changes: they cost one transaction and one reactive publish ([13 — Performance Playbook, Rule 7](13-performance-and-scaling-playbook.md)).
- `idb.OpenWithFallback` returns a usable in-memory database plus a `degraded` flag when IndexedDB is blocked, so private browsing and native tests keep working ([18 — Troubleshooting](18-troubleshooting.md)).

A minimal list-of-records setup (names from `web/storage/idb`; the `Note` type and its codec are yours):

```go
package notes

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

type Note struct {
	ID      string
	Title   string
	Updated int64
}

func OpenNotes(ctx context.Context, codec idb.Codec[Note]) (*idb.Collection[Note], error) {
	db, _, err := idb.OpenWithFallback(ctx, "notes", idb.OpenOpts{})
	if err != nil {
		return nil, err
	}
	col := idb.NewCollection(ctx, db, idb.CollectionOptions[Note]{
		Store:   "notes",
		Codec:   codec,
		Key:     func(n Note) string { return n.ID },
		Equal:   func(a, b Note) bool { return a == b },
		Less:    func(a, b Note) bool { return a.Updated > b.Updated },
		Channel: "notes-sync",
	})
	return col, nil
}
```

Rule of thumb: **if deleting one record never affects another, use a keyed collection. If one action must change several things consistently, keep a domain model and decide how to persist it.** The two combine: the keyed collection can hold the domain's append-only parts (closed bills, an event log) while a small snapshot holds the live state. That is the recommended direction in the next section.

---

## 10. Where It Stops Scaling

The demo is honest about its limits. Three costs grow with the data, and each has a known fix.

### 10.1 Full rebuild per change vs. dirty tracking

`sync` today builds a view for every table and a copy for every order on every call, then lets `Reconcile` throw away the unchanged ones. The repaint is minimal, but the *rebuild* is O(world) per change and per clock tick. With 26 tables and a few dozen open orders that costs microseconds; with thousands of live entities it becomes the frame budget.

**Recommended approach: incremental sync driven by the revisions the domain already keeps.** The state layer remembers the last `Rev` it saw for each entity (or the domain records a touched set), and a sync only rebuilds views for entities whose revision moved, then applies them with `KeyedList` `Set` and `Remove` operations, while a bare clock tick touches nothing. The ingredient that makes this safe is the discipline from [§3](#3-the-domain-plain-data-and-plain-methods): every mutation bumps a revision, so "what changed" is data, not a diff. Keep a debug check that compares an incremental sync with a full rebuild after random operations; the simulator is the ideal source of those operations.

### 10.2 Whole-state saves vs. append-only archives

The snapshot is rewritten in full after every throttled change, and the whole string is broadcast to other tabs. That cost grows with *history*: every closed bill makes every future save larger.

**Recommended approach: split the state by how it changes.**

- Live state (open orders, tickets, the clock) is small and changes constantly: keep saving it as a snapshot.
- Closed bills, refunds and similar records are immutable after the fact: append each one once to an `idb.KeyedCollection` (using `PutMany` for batches), and load them lazily for the reports screen.
- Tab sync broadcasts the small live snapshot plus a notice of the new archive keys, not the archive.

This also changes the conflict story from "last writer wins over everything" to "archive records never conflict; only the small live state does".

### 10.3 Storage quotas

`localStorage` holds roughly 5 MB per origin (the exact limit is browser-defined). A string snapshot that grows with history will eventually hit `storage.ErrQuotaExceeded`. A `StoredSignal` degrades gracefully, since the in-memory value is kept and `Err(t)` reports the failure, but nothing is saved. Mitigations, in order of effort:

1. Keep history out of the snapshot ([§10.2](#102-whole-state-saves-vs-append-only-archives)); the demo already regenerates its generated history from a seed.
2. Move the archive to IndexedDB, whose quota is much larger and negotiated by the browser; watch it with `storage.Estimate` (`StorageEstimate.NearQuota`) and ask for durability with `storage.Persist`.
3. Put large blobs in OPFS (`storage.WriteFile`).

### 10.4 Other limits to expect

- **Last-writer-wins is not collaboration.** Two people editing one world need operations, not snapshots: send domain commands to a server (`rpc.Action`, [05](05-rpc-grpcws-parallel.md)), apply them with the same `pos.World` on both sides, and let the server order them. Because the domain is plain Go with no browser imports, the server can import it unchanged.
- **Heavy compute belongs off the main thread.** A report over ten thousand bills is fast here, but a heavier one should run in `parallel` workers ([13](13-performance-and-scaling-playbook.md)).
- **Wasm memory only grows.** A domain model that keeps all history in RAM spends linear memory permanently ([13, Rule 8](13-performance-and-scaling-playbook.md)); archives in IndexedDB cost none.

---

## 11. Checklist: Starting Your Own

1. Write the domain as a plain package first. No `rx`, no `h`, no `context` unless the rule needs one. Money as integers.
2. Make every mutation a method that checks, then changes, then bumps a revision. Return typed errors with short codes.
3. Add `Clone`, snapshot/restore for the smallest undoable unit, `Encode`/`Decode`, and a `Digest`.
4. Write table tests. Then write a seeded simulator that uses only the public methods, and a determinism test using `Digest`.
5. Build the store: one `Do`, one `sync`, keyed lists with revision equality, scoped through `app.WithProvideFactory`.
6. Build screens that only bind rows and call `Do`. Keep transient UI state in signals.
7. Persist: a snapshot for live state, keyed collections for anything that only grows.
8. Add one thin browser test per screen. Run the simulator in the browser as your demo.

Related reading: [15 — Component Patterns](15-component-patterns.md) for the per-component side, [13 — Performance Playbook](13-performance-and-scaling-playbook.md) for list and memory limits, [16 — Cookbook](16-cookbook.md) for `rx.History` and multi-tab recipes (its `sim.NewHarness` is the framework's own simulation harness, distinct from the demo's `sim` package), and [08 — Examples](08-examples-and-benchmarks.md) for running the demo.
