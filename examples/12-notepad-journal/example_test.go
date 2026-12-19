//go:build !js || !wasm

package notepad

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

// waitUntil settles the synctest bubble until cond holds. Goroutines started by
// the notepad (IndexedDB, BroadcastChannel, flush workers) run until they block
// durably in synctest.Wait, so no wall-clock polling is needed. The only timer
// in the example is the autosave rx.Debouncer, so between rounds the bubble's
// fake clock advances by autosaveDelay to let it fire.
func waitUntil(t *testing.T, desc string, flush func(), cond func() bool) {
	t.Helper()
	const rounds = 4
	for round := 0; round <= rounds; round++ {
		if flush != nil {
			flush()
		}
		synctest.Wait()
		if cond() {
			return
		}
		if round < rounds {
			time.Sleep(autosaveDelay)
		}
	}
	t.Fatalf("condition never held while waiting for %s", desc)
}

func TestRecordCodecAndLegacyFallback(t *testing.T) {
	want := Note{
		ID:        "note-42",
		Title:     "Hello | Win95",
		Body:      "Line 1\nLine 2 | pipes: ok 🚀",
		CreatedAt: 1700000001000,
		UpdatedAt: 1700000002000,
	}
	raw, err := noteCodec.Encode(want)
	if err != nil {
		t.Fatalf("noteCodec.Encode err = %v", err)
	}
	got, err := noteCodec.Decode(raw)
	if err != nil {
		t.Fatalf("noteCodec.Decode err = %v", err)
	}
	if got != want {
		t.Fatalf("round-trip got %+v, want %+v", got, want)
	}

	// Backward-compatible decode of legacy "v1|..." record payloads.
	legacy := []byte("v1|leg-1|1700000000000|1700000005000|6:LegacyHello world")
	gotLegacy, err := noteCodec.Decode(legacy)
	if err != nil {
		t.Fatalf("noteCodec.Decode(legacy) err = %v", err)
	}
	if gotLegacy.ID != "leg-1" || gotLegacy.Title != "Legacy" || gotLegacy.Body != "Hello world" {
		t.Fatalf("legacy decode got %+v", gotLegacy)
	}
}

func TestCreateEditAutosaveReloadAndDelete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mt := testkit.NewMultiTab(t, 2)

		// Session 1 (Tab 0): create a note, edit it, let 500ms debouncer autosave, verify status & counts.
		dom := mt.Mount(0, Notepad)
		waitUntil(t, "initial load ready", dom.Flush, func() bool {
			return dom.ByTestID("status-text").Text() == "Ready"
		})
		if got := dom.ByTestID("status-storage").Text(); got != "IndexedDB" {
			t.Fatalf("status-storage = %q, want IndexedDB", got)
		}
		if !dom.ByTestID("empty-state").Exists() {
			t.Fatal("expected empty state when no notes exist")
		}

		// Create entry from empty state button.
		dom.ByTestID("empty-new-btn").Click()
		waitUntil(t, "new entry persisted", dom.Flush, func() bool {
			return dom.ByTestID("note-title").Exists() && dom.ByTestID("status-text").Text() == "Saved"
		})

		// Type title and body; verify draft + live word/char counts + debounced autosave.
		dom.ByTestID("note-title").Input("Morning Pages")
		dom.ByTestID("note-body").Input("Classic Windows 95 Notepad in Go Wasm.")
		if got := dom.ByTestID("status-text").Text(); got != "Unsaved changes..." {
			t.Fatalf("status after input = %q, want Unsaved changes...", got)
		}
		if got := dom.ByTestID("status-words").Text(); got != "7 words" {
			t.Fatalf("status-words = %q, want 7 words", got)
		}
		if got := dom.ByTestID("status-chars").Text(); got != "38 chars" {
			t.Fatalf("status-chars = %q, want 38 chars", got)
		}
		if got := dom.Title(); got != "*Morning Pages - Journal" {
			t.Fatalf("document title while dirty = %q, want *Morning Pages - Journal", got)
		}

		// Wait for 500ms rx.Debouncer autosave to flush to IndexedDB.
		waitUntil(t, "debounced autosave", dom.Flush, func() bool {
			return dom.ByTestID("status-text").Text() == "Saved"
		})
		if got := dom.Title(); got != "Morning Pages - Journal" {
			t.Fatalf("document title after save = %q, want Morning Pages - Journal", got)
		}

		// Session 2 (Tab 1 sharing the same IDB/Storage simulates full reload): note must reload intact.
		dom2 := mt.Mount(1, Notepad)
		waitUntil(t, "reloaded note", dom2.Flush, func() bool {
			return dom2.ByTestID("note-title").Exists() && dom2.ByTestID("note-title").Value() == "Morning Pages"
		})
		if got := dom2.ByTestID("note-body").Value(); got != "Classic Windows 95 Notepad in Go Wasm." {
			t.Fatalf("reloaded body = %q", got)
		}
		if got := dom2.ByTestID("entry-count").Text(); got != "1 entry" {
			t.Fatalf("entry-count = %q, want 1 entry", got)
		}

		// Delete via File -> Delete... dialog and verify empty state + persistence removal.
		dom2.ByTestID("menu-trigger-file").Click()
		dom2.ByText("Delete...").Click()
		if !dom2.ByTestID("delete-dialog").Exists() {
			t.Fatal("expected delete confirmation dialog to open")
		}
		dom2.ByTestID("confirm-delete-btn").Click()
		waitUntil(t, "note deleted", dom2.Flush, func() bool {
			return dom2.ByTestID("empty-state").Exists() && dom2.ByTestID("status-text").Text() == "Deleted"
		})
		if got := dom2.ByTestID("entry-count").Text(); got != "0 entries" {
			t.Fatalf("entry-count after delete = %q, want 0 entries", got)
		}

		// Verify IDB store is actually empty.
		db, err := idb.Open(mt.Context(1), dbName, noteDBOpts())
		if err != nil {
			t.Fatalf("idb.Open err = %v", err)
		}
		defer func() { _ = db.Close() }()
		var all []Note
		if err := db.ReadTx(mt.Context(1), []string{notesStore}, func(tx *idb.Tx) error {
			idb.Then(tx, idb.GetAll[Note](tx, notesStore, noteCodec), func(items []Note) error {
				all = items
				return nil
			})
			return nil
		}); err != nil {
			t.Fatalf("ReadTx err = %v", err)
		}
		if len(all) != 0 {
			t.Fatalf("expected 0 notes in IDB after delete, got %d", len(all))
		}
	})
}

func TestDraftRecoveryAndBeforeUnloadFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mt := testkit.NewMultiTab(t, 2)

		// Seed an unsaved crash-safe draft directly in shared localStorage (newer than anything in IDB).
		seedDraft := storage.NewDraft(mt.Context(0), draftKey, encodeDraft, decodeDraft)
		seedDraft.Save(Note{
			ID:        "draft-recovered-1",
			Title:     "Crash Recovery",
			Body:      "Survived abrupt tab close!",
			CreatedAt: 1700000000000,
			UpdatedAt: 1700000099000,
		})

		dom := mt.Mount(0, Notepad)
		waitUntil(t, "draft recovered and persisted", dom.Flush, func() bool {
			return dom.ByTestID("note-title").Exists() &&
				dom.ByTestID("note-title").Value() == "Crash Recovery" &&
				dom.ByTestID("status-text").Text() == "Saved"
		})
		if got := dom.ByTestID("note-body").Value(); got != "Survived abrupt tab close!" {
			t.Fatalf("recovered body = %q", got)
		}

		// Now make an unsaved edit and trigger app.FlushBeforeUnload (simulating pagehide/beforeunload).
		dom.ByTestID("note-body").Input("Flushed right before unload.")
		app.FlushBeforeUnload(mt.Context(0))
		waitUntil(t, "beforeunload flush saved", dom.Flush, func() bool {
			return dom.ByTestID("status-text").Text() == "Saved"
		})

		// Mount a fresh tab on the same IDB and confirm the flushed content was persisted.
		dom2 := mt.Mount(1, Notepad)
		waitUntil(t, "fresh tab loads flushed edit", dom2.Flush, func() bool {
			return dom2.ByTestID("note-body").Exists() && dom2.ByTestID("note-body").Value() == "Flushed right before unload."
		})
	})
}

func TestBlockedStorageFallsBackToMemoryOnlyWithoutCrashing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mt := testkit.NewMultiTab(t, 1)
		blockedCtx := testkit.BlockStorage(mt.Context(0))

		// Mount Notepad directly with testkit.BlockStorage(ctx) — must degrade to "Memory only" without crashing.
		blockedDOM := mt.Mount(0, func(_ context.Context) h.Node {
			return Notepad(blockedCtx)
		})

		waitUntil(t, "memory-only fallback ready", blockedDOM.Flush, func() bool {
			return blockedDOM.ByTestID("status-storage").Text() == "Memory only" &&
				blockedDOM.ByTestID("status-text").Text() == "Ready"
		})

		// Creating, editing, and saving still works seamlessly in memory.
		blockedDOM.ByTestID("empty-new-btn").Click()
		waitUntil(t, "in-memory note created", blockedDOM.Flush, func() bool {
			return blockedDOM.ByTestID("note-title").Exists() && blockedDOM.ByTestID("status-text").Text() == "Saved"
		})
		blockedDOM.ByTestID("note-title").Input("Private Tab Note")
		blockedDOM.ByTestID("note-body").Input("Works even when storage is blocked.")
		blockedDOM.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
		waitUntil(t, "in-memory note saved", blockedDOM.Flush, func() bool {
			return blockedDOM.ByTestID("status-text").Text() == "Saved"
		})
		if got := blockedDOM.ByTestID("status-storage").Text(); got != "Memory only" {
			t.Fatalf("status-storage = %q, want Memory only", got)
		}

		// Also verify direct testkit.BlockStorage(ctx) works with idb.OpenWithFallback.
		db, degraded, err := idb.OpenWithFallback(blockedCtx, dbName, noteDBOpts())
		if err != nil || !degraded || db == nil {
			t.Fatalf("OpenWithFallback(BlockStorage) = (%v, %v, %v), want (non-nil, true, nil)", db, degraded, err)
		}
		_ = db.Close()
	})
}

func TestMultiTabIndependentSavesDoNotOverwriteEachOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mt := testkit.NewMultiTab(t, 2)

		domA := mt.Mount(0, Notepad)
		domB := mt.Mount(1, Notepad)

		waitUntil(t, "both tabs ready", func() { domA.Flush(); domB.Flush() }, func() bool {
			return domA.ByTestID("status-text").Text() == "Ready" &&
				domB.ByTestID("status-text").Text() == "Ready"
		})

		// Tab A creates and edits its own note.
		domA.ByTestID("sidebar-new-btn").Click()
		waitUntil(t, "tab A note open", domA.Flush, func() bool {
			return domA.ByTestID("note-title").Exists()
		})
		domA.ByTestID("note-title").Input("Entry From Tab A")
		domA.ByTestID("note-body").Input("Written in Tab A")

		// Tab B creates and edits a DIFFERENT note simultaneously.
		domB.ByTestID("sidebar-new-btn").Click()
		waitUntil(t, "tab B note open", domB.Flush, func() bool {
			return domB.ByTestID("note-title").Exists()
		})
		domB.ByTestID("note-title").Input("Entry From Tab B")
		domB.ByTestID("note-body").Input("Written in Tab B")

		// Save both tabs via Ctrl+S.
		domA.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
		domB.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})

		// Both tabs must converge to 2 entries via IndexedDB + BroadcastChannel without overwriting each other!
		waitUntil(t, "both tabs see 2 entries", func() { domA.Flush(); domB.Flush() }, func() bool {
			return domA.ByTestID("entry-count").Text() == "2 entries" &&
				domB.ByTestID("entry-count").Text() == "2 entries"
		})

		// Confirm neither tab clobbered the other's open editor.
		if got := domA.ByTestID("note-title").Value(); got != "Entry From Tab A" {
			t.Fatalf("Tab A active title = %q, want Entry From Tab A", got)
		}
		if got := domB.ByTestID("note-title").Value(); got != "Entry From Tab B" {
			t.Fatalf("Tab B active title = %q, want Entry From Tab B", got)
		}

		// Confirm both records exist intact in the shared IndexedDB store.
		db, err := idb.Open(mt.Context(0), dbName, noteDBOpts())
		if err != nil {
			t.Fatalf("idb.Open err = %v", err)
		}
		defer func() { _ = db.Close() }()
		var all []Note
		if err := db.ReadTx(mt.Context(0), []string{notesStore}, func(tx *idb.Tx) error {
			idb.Then(tx, idb.GetAll[Note](tx, notesStore, noteCodec), func(items []Note) error {
				all = items
				return nil
			})
			return nil
		}); err != nil {
			t.Fatalf("ReadTx err = %v", err)
		}
		if len(all) != 2 {
			t.Fatalf("shared IDB note count = %d, want 2", len(all))
		}
		titles := map[string]string{}
		for _, n := range all {
			titles[n.Title] = n.Body
		}
		if titles["Entry From Tab A"] != "Written in Tab A" || titles["Entry From Tab B"] != "Written in Tab B" {
			t.Fatalf("shared IDB notes corrupted: %+v", titles)
		}
	})
}

func TestMenuKeyboardFocusReactiveDisabledAndModSShortcut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mt := testkit.NewMultiTab(t, 1)
		dom := mt.Mount(0, Embedded)

		waitUntil(t, "embedded notepad ready", dom.Flush, func() bool {
			return dom.ByTestID("status-text").Text() == "Ready"
		})

		// Open File menu via keyboard ArrowDown on trigger: focus should land on "New Entry"
		// and "Save" / "Delete..." must be reactively aria-disabled="true" when no entry is open.
		fileTrigger := dom.ByTestID("menu-trigger-file")
		fileTrigger.KeyDown("ArrowDown")

		if got := dom.FocusedID(); got != "notepad-file-new" {
			t.Fatalf("focused item on File open = %q, want notepad-file-new", got)
		}

		saveItem := dom.ByRole("menuitem", "Save")
		delItem := dom.ByRole("menuitem", "Delete...")
		if v, _ := saveItem.Attr("aria-disabled"); v != "true" {
			t.Fatalf("Save aria-disabled when empty = %q, want true", v)
		}
		if v, _ := delItem.Attr("aria-disabled"); v != "true" {
			t.Fatalf("Delete aria-disabled when empty = %q, want true", v)
		}

		// ArrowDown skips disabled items (loops back to New Entry when Save & Delete are disabled).
		dom.ByRole("menu").KeyDown("ArrowDown")
		if got := dom.FocusedID(); got != "notepad-file-new" {
			t.Fatalf("ArrowDown with disabled siblings focused = %q, want notepad-file-new", got)
		}

		// Escape closes File menu and returns focus to File trigger.
		dom.ByRole("menu").KeyDown("Escape")
		if got := dom.FocusedID(); !strings.HasSuffix(got, "-trigger") {
			t.Fatalf("Escape focused = %q, want File trigger id ending in -trigger", got)
		}

		// Re-open File menu and press Enter to select "New Entry".
		fileTrigger.KeyDown("ArrowDown")
		dom.ByRole("menu").KeyDown("Enter")
		waitUntil(t, "entry created from keyboard menu", dom.Flush, func() bool {
			return dom.ByTestID("note-title").Exists() && dom.ByTestID("status-text").Text() == "Saved"
		})

		// Now reopen File menu: Save and Delete... must be reactively enabled (aria-disabled="false")
		// and ArrowDown moves DOM focus cleanly from New Entry -> Save -> Delete...
		fileTrigger.KeyDown("ArrowDown")
		if got := dom.FocusedID(); got != "notepad-file-new" {
			t.Fatalf("focused item = %q, want notepad-file-new", got)
		}
		if v, _ := dom.ByRole("menuitem", "Save").Attr("aria-disabled"); v != "false" {
			t.Fatalf("Save aria-disabled with open note = %q, want false", v)
		}
		if v, _ := dom.ByRole("menuitem", "Delete...").Attr("aria-disabled"); v != "false" {
			t.Fatalf("Delete aria-disabled with open note = %q, want false", v)
		}

		dom.ByRole("menu").KeyDown("ArrowDown")
		if got := dom.FocusedID(); got != "notepad-file-save" {
			t.Fatalf("ArrowDown focused = %q, want notepad-file-save", got)
		}
		dom.ByRole("menu").KeyDown("ArrowDown")
		if got := dom.FocusedID(); got != "notepad-file-delete" {
			t.Fatalf("second ArrowDown focused = %q, want notepad-file-delete", got)
		}

		// Close menu with Escape, edit note, and verify Mod+S (Ctrl+S) document shortcut saves immediately.
		dom.ByRole("menu").KeyDown("Escape")
		dom.ByTestID("note-title").Input("Shortcut Test")
		dom.ByTestID("note-body").Input("Saved via document-level Mod+S shortcut.")
		if got := dom.ByTestID("status-text").Text(); got != "Unsaved changes..." {
			t.Fatalf("status before Mod+S = %q, want Unsaved changes...", got)
		}

		prevented := dom.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
		if !prevented {
			t.Fatal("expected Mod+S document shortcut to call PreventDefault()")
		}
		waitUntil(t, "Mod+S shortcut save", dom.Flush, func() bool {
			return dom.ByTestID("status-text").Text() == "Saved"
		})

		// Verify Format -> Larger Text updates --fs CSS var, View -> Status Bar toggles status bar,
		// and Embedded Maximize/Restore toggles button glyph.
		dom.ByTestID("menu-trigger-format").Click()
		dom.ByText("Larger Text").Click()
		if fs, ok := dom.ByTestID("note-body").CSSVar("--fs"); !ok || fs != "16px" {
			t.Fatalf("--fs after Larger Text = (%q, %v), want (16px, true)", fs, ok)
		}

		dom.ByTestID("menu-trigger-view").Click()
		dom.ByText("Status Bar").Click()
		if dom.ByTestID("status-bar").Exists() {
			t.Fatal("expected status bar to hide after toggling View -> Status Bar")
		}

		maxBtn := dom.ByTestID("titlebar-maximize-btn")
		if got := maxBtn.Text(); got != "□" {
			t.Fatalf("maximize glyph = %q, want □", got)
		}
		maxBtn.Click()
		if got := maxBtn.Text(); got != "❐" {
			t.Fatalf("restore glyph = %q, want ❐", got)
		}

		// Verify Help -> About Journal opens About dialog and OK closes it.
		dom.ByTestID("menu-trigger-help").Click()
		dom.ByText("About Journal").Click()
		if !dom.ByTestID("about-dialog").Exists() {
			t.Fatal("expected About dialog to open")
		}
		dom.ByTestID("about-ok-btn").Click()
		if dom.ByTestID("about-dialog").Exists() {
			t.Fatal("expected About dialog to close on OK")
		}
	})
}

func TestDeleteConfirmationTargetsCapturedNoteAfterRemoteDelete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mt := testkit.NewMultiTab(t, 2)

		domA := mt.Mount(0, Notepad)
		domB := mt.Mount(1, Notepad)
		flushBoth := func() { domA.Flush(); domB.Flush() }

		waitUntil(t, "both tabs ready", flushBoth, func() bool {
			return domA.ByTestID("status-text").Text() == "Ready" &&
				domB.ByTestID("status-text").Text() == "Ready"
		})

		// Create and save Note One in Tab A.
		domA.ByTestID("sidebar-new-btn").Click()
		waitUntil(t, "note one created", flushBoth, func() bool {
			return domA.ByTestID("note-title").Exists() && domA.ByTestID("status-text").Text() == "Saved"
		})
		domA.ByTestID("note-title").Input("Note One")
		domA.ByTestID("note-body").Input("Keep this note safe!")
		domA.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
		waitUntil(t, "note one saved", flushBoth, func() bool {
			return domA.ByTestID("status-text").Text() == "Saved"
		})

		// Create and save Note Two in Tab A.
		domA.ByTestID("sidebar-new-btn").Click()
		waitUntil(t, "note two created", flushBoth, func() bool {
			return domA.ByTestID("entry-count").Text() == "2 entries" && domA.ByTestID("status-text").Text() == "Saved"
		})
		domA.ByTestID("note-title").Input("Note Two")
		domA.ByTestID("note-body").Input("To be deleted remotely.")
		domA.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
		waitUntil(t, "both tabs see 2 entries", flushBoth, func() bool {
			return domA.ByTestID("status-text").Text() == "Saved" &&
				domB.ByTestID("entry-count").Text() == "2 entries"
		})

		// Tab A opens File -> Delete... for Note Two.
		domA.ByTestID("menu-trigger-file").Click()
		domA.ByText("Delete...").Click()
		if !domA.ByTestID("delete-dialog").Exists() {
			t.Fatal("expected delete confirmation dialog open in Tab A")
		}
		if got := domA.ByTestID("delete-target-title").Text(); got != "Note Two" {
			t.Fatalf("delete dialog title = %q, want Note Two", got)
		}

		// While Tab A's dialog is open, Tab B opens Note Two (newest first, or click it) and deletes it!
		domB.ByText("Note Two").Click()
		waitUntil(t, "tab B selects Note Two", domB.Flush, func() bool {
			return domB.ByTestID("note-title").Exists() && domB.ByTestID("note-title").Value() == "Note Two"
		})
		domB.ByTestID("menu-trigger-file").Click()
		domB.ByText("Delete...").Click()
		domB.ByTestID("confirm-delete-btn").Click()

		// Wait for Tab A to receive the remote delete so Note One becomes active in Tab A.
		waitUntil(t, "tab A syncs remote delete", flushBoth, func() bool {
			return domA.ByTestID("entry-count").Text() == "1 entry" &&
				domA.ByTestID("note-title").Value() == "Note One"
		})

		// Tab A's still-open confirm dialog must STILL reference "Note Two", NOT "Note One"!
		if got := domA.ByTestID("delete-target-title").Text(); got != "Note Two" {
			t.Fatalf("delete dialog title mutated after remote delete: got %q, want Note Two", got)
		}

		// Confirming Tab A's stale delete dialog must close cleanly WITHOUT deleting Note One!
		domA.ByTestID("confirm-delete-btn").Click()
		flushBoth()
		if domA.ByTestID("delete-dialog").Exists() {
			t.Fatal("expected delete dialog to close after confirm")
		}
		if got := domA.ByTestID("entry-count").Text(); got != "1 entry" {
			t.Fatalf("entry-count after stale confirm = %q, want 1 entry", got)
		}
		if got := domA.ByTestID("note-title").Value(); got != "Note One" {
			t.Fatalf("active note after stale confirm = %q, want Note One", got)
		}

		// Confirm Note One is still intact in IndexedDB.
		db, err := idb.Open(mt.Context(0), dbName, noteDBOpts())
		if err != nil {
			t.Fatalf("idb.Open err = %v", err)
		}
		defer func() { _ = db.Close() }()
		var all []Note
		if err := db.ReadTx(mt.Context(0), []string{notesStore}, func(tx *idb.Tx) error {
			idb.Then(tx, idb.GetAll[Note](tx, notesStore, noteCodec), func(items []Note) error {
				all = items
				return nil
			})
			return nil
		}); err != nil {
			t.Fatalf("ReadTx err = %v", err)
		}
		if len(all) != 1 || all[0].Title != "Note One" {
			t.Fatalf("shared IDB notes = %+v, want only Note One", all)
		}
	})
}

func TestMemoryOnlyModePreservesLocalStorageDraftAcrossReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mt := testkit.NewMultiTab(t, 2)

		// Block ONLY IndexedDB while keeping shared localStorage working.
		mgr := idb.NewMemoryManager()
		mgr.SetOpenError(idb.ErrSecurity)

		dom1 := mt.Mount(0, func(ctx context.Context) h.Node {
			return Notepad(idb.WithManager(ctx, mgr))
		})
		waitUntil(t, "memory-only tab ready", dom1.Flush, func() bool {
			return dom1.ByTestID("status-storage").Text() == "Memory only" &&
				dom1.ByTestID("status-text").Text() == "Ready"
		})

		dom1.ByTestID("empty-new-btn").Click()
		waitUntil(t, "memory-only note created", dom1.Flush, func() bool {
			return dom1.ByTestID("note-title").Exists() && dom1.ByTestID("status-text").Text() == "Saved"
		})
		dom1.ByTestID("note-title").Input("Survives Reload")
		dom1.ByTestID("note-body").Input("Draft must stay in localStorage when IDB is memory-only.")
		dom1.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
		waitUntil(t, "memory-only save completes", dom1.Flush, func() bool {
			return dom1.ByTestID("status-text").Text() == "Saved"
		})

		// Simulate page reload in Tab 1 (fresh memory-only IDB, same localStorage): draft must recover!
		dom2 := mt.Mount(1, func(ctx context.Context) h.Node {
			return Notepad(idb.WithManager(ctx, mgr))
		})
		waitUntil(t, "reloaded memory-only tab recovers draft", dom2.Flush, func() bool {
			return dom2.ByTestID("note-title").Exists() &&
				dom2.ByTestID("note-title").Value() == "Survives Reload" &&
				dom2.ByTestID("note-body").Value() == "Draft must stay in localStorage when IDB is memory-only."
		})
	})
}

func TestNotepadARIAStructureAndMenuCheckboxes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mt := testkit.NewMultiTab(t, 1)
		dom := mt.Mount(0, Notepad)

		waitUntil(t, "ready", dom.Flush, func() bool {
			return dom.ByTestID("status-text").Text() == "Ready"
		})

		// Menubar exists and its triggers have role="menuitem"; entry-count is outside role="menubar".
		bar := dom.ByRole("menubar", "Journal menu bar")
		if !bar.Exists() {
			t.Fatal("expected role=menubar with aria-label='Journal menu bar'")
		}
		if strings.Contains(bar.Text(), "entries") || strings.Contains(bar.Text(), "entry") {
			t.Fatalf("entry-count badge must be outside role=menubar, got menubar text %q", bar.Text())
		}
		if v, _ := dom.ByTestID("menu-trigger-file").Attr("role"); v != "menuitem" {
			t.Fatalf("File trigger role = %q, want menuitem", v)
		}

		// Entry list uses semantic <nav> (not mismatched role="listbox"/"option") with aria-current="true".
		entryList := dom.ByTestID("entry-list")
		if v, ok := entryList.Attr("role"); ok && v == "listbox" {
			t.Fatal("entry-list must not have mismatched role=listbox")
		}
		dom.ByTestID("empty-new-btn").Click()
		waitUntil(t, "note created", dom.Flush, func() bool {
			return dom.ByTestID("note-title").Exists() && dom.ByTestID("status-text").Text() == "Saved"
		})
		if len(dom.QueryAll("option")) != 0 {
			t.Fatal("entry list items must not have mismatched role=option")
		}
		foundCurrent := false
		for _, btn := range dom.QueryAll("button") {
			if tid, ok := btn.Attr("data-testid"); ok && strings.HasPrefix(tid, "entry-item-") {
				if v, _ := btn.Attr("aria-current"); v == "true" {
					foundCurrent = true
				}
			}
		}
		if !foundCurrent {
			t.Fatal("expected active entry button inside entry-list to have aria-current='true'")
		}

		// Word Wrap and Status Bar menu items have role="menuitemcheckbox" and reactive aria-checked.
		dom.ByTestID("menu-trigger-format").Click()
		wrapItem := dom.ByRole("menuitemcheckbox", "Word Wrap")
		if !wrapItem.Exists() {
			t.Fatal("expected Word Wrap to have role=menuitemcheckbox")
		}
		if v, _ := wrapItem.Attr("aria-checked"); v != "true" {
			t.Fatalf("Word Wrap initial aria-checked = %q, want true", v)
		}
		wrapItem.Click()
		dom.ByTestID("menu-trigger-format").Click()
		if v, _ := dom.ByRole("menuitemcheckbox", "Word Wrap").Attr("aria-checked"); v != "false" {
			t.Fatalf("Word Wrap toggled aria-checked = %q, want false", v)
		}

		dom.ByTestID("menu-trigger-view").Click()
		statusItem := dom.ByRole("menuitemcheckbox", "Status Bar")
		if !statusItem.Exists() {
			t.Fatal("expected Status Bar to have role=menuitemcheckbox")
		}
		if v, _ := statusItem.Attr("aria-checked"); v != "true" {
			t.Fatalf("Status Bar initial aria-checked = %q, want true", v)
		}
		statusItem.Click()
		dom.ByTestID("menu-trigger-view").Click()
		if v, _ := dom.ByRole("menuitemcheckbox", "Status Bar").Attr("aria-checked"); v != "false" {
			t.Fatalf("Status Bar toggled aria-checked = %q, want false", v)
		}
	})
}

func TestOwnerCleanupFlushesPendingAutosaveAndSaveUpsertsAfterRemoteUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mt := testkit.NewMultiTab(t, 2)

		// 1. Mount Tab 0 inside h.If, create a note, type an edit, and unmount immediately before 500ms debouncer fires.
		mounted := rx.New(true)
		dom0 := mt.Mount(0, func(_ context.Context) h.Node {
			return h.If(mounted.Get, Notepad)
		})
		waitUntil(t, "tab 0 ready", dom0.Flush, func() bool {
			return dom0.ByTestID("status-text").Text() == "Ready"
		})
		dom0.ByTestID("empty-new-btn").Click()
		waitUntil(t, "note created", dom0.Flush, func() bool {
			return dom0.ByTestID("note-title").Exists() && dom0.ByTestID("status-text").Text() == "Saved"
		})
		dom0.ByTestID("note-title").Input("Flushed On Unmount")
		dom0.ByTestID("note-body").Input("Saved during owner cleanup.")
		mounted.Set(false)
		dom0.Flush()

		// Mount Tab 1: cleanup flush (draft + IDB) must preserve the edit!
		dom1 := mt.Mount(1, Notepad)
		waitUntil(t, "unmount-flushed note loaded in tab 1", dom1.Flush, func() bool {
			return dom1.ByTestID("note-title").Exists() &&
				dom1.ByTestID("note-title").Value() == "Flushed On Unmount" &&
				dom1.ByTestID("note-body").Value() == "Saved during owner cleanup."
		})

		// 2. Mount Tab 0 again; edit locally in Tab 0 without saving, save a remote edit from Tab 1,
		// then save Tab 0 -> sidebar list and IDB must upsert Tab 0's saved snapshot!
		domA := mt.Mount(0, Notepad)
		flushBoth := func() { domA.Flush(); dom1.Flush() }
		waitUntil(t, "tab A loaded", flushBoth, func() bool {
			return domA.ByTestID("note-title").Exists() && domA.ByTestID("note-title").Value() == "Flushed On Unmount"
		})

		domA.ByTestID("note-title").Input("Local Winner")
		domA.ByTestID("note-body").Input("Local body wins on explicit save.")

		dom1.ByTestID("note-title").Input("Remote Intermediate")
		dom1.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
		waitUntil(t, "tab 1 remote save", flushBoth, func() bool {
			return dom1.ByTestID("status-text").Text() == "Saved"
		})

		// Now Tab A saves its local edits: sidebar list must reflect "Local Winner" and sync to Tab 1!
		domA.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
		waitUntil(t, "tab A save upserts over remote update", flushBoth, func() bool {
			return domA.ByTestID("status-text").Text() == "Saved" &&
				strings.Contains(domA.ByTestID("entry-list").Text(), "Local Winner") &&
				dom1.ByTestID("note-title").Value() == "Local Winner"
		})
	})
}
