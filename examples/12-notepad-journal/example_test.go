//go:build !js || !wasm

package notepad

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func waitUntil(t *testing.T, timeout time.Duration, desc string, flush func(), cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if flush != nil {
			flush()
		}
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", timeout, desc)
		}
		time.Sleep(5 * time.Millisecond)
	}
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
	mt := testkit.NewMultiTab(t, 2)

	// Session 1 (Tab 0): create a note, edit it, let 500ms debouncer autosave, verify status & counts.
	dom := mt.Mount(0, Notepad)
	waitUntil(t, 2*time.Second, "initial load ready", dom.Flush, func() bool {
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
	waitUntil(t, 2*time.Second, "new entry persisted", dom.Flush, func() bool {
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
	waitUntil(t, 2*time.Second, "debounced autosave", dom.Flush, func() bool {
		return dom.ByTestID("status-text").Text() == "Saved"
	})
	if got := dom.Title(); got != "Morning Pages - Journal" {
		t.Fatalf("document title after save = %q, want Morning Pages - Journal", got)
	}

	// Session 2 (Tab 1 sharing the same IDB/Storage simulates full reload): note must reload intact.
	dom2 := mt.Mount(1, Notepad)
	waitUntil(t, 2*time.Second, "reloaded note", dom2.Flush, func() bool {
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
	waitUntil(t, 2*time.Second, "note deleted", dom2.Flush, func() bool {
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
}

func TestDraftRecoveryAndBeforeUnloadFlush(t *testing.T) {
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
	waitUntil(t, 2*time.Second, "draft recovered and persisted", dom.Flush, func() bool {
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
	waitUntil(t, 2*time.Second, "beforeunload flush saved", dom.Flush, func() bool {
		return dom.ByTestID("status-text").Text() == "Saved"
	})

	// Mount a fresh tab on the same IDB and confirm the flushed content was persisted.
	dom2 := mt.Mount(1, Notepad)
	waitUntil(t, 2*time.Second, "fresh tab loads flushed edit", dom2.Flush, func() bool {
		return dom2.ByTestID("note-body").Exists() && dom2.ByTestID("note-body").Value() == "Flushed right before unload."
	})
}

func TestBlockedStorageFallsBackToMemoryOnlyWithoutCrashing(t *testing.T) {
	mt := testkit.NewMultiTab(t, 1)
	blockedCtx := testkit.BlockStorage(mt.Context(0))

	// Mount Notepad directly with testkit.BlockStorage(ctx) — must degrade to "Memory only" without crashing.
	blockedDOM := mt.Mount(0, func(_ context.Context) h.Node {
		return Notepad(blockedCtx)
	})

	waitUntil(t, 2*time.Second, "memory-only fallback ready", blockedDOM.Flush, func() bool {
		return blockedDOM.ByTestID("status-storage").Text() == "Memory only" &&
			blockedDOM.ByTestID("status-text").Text() == "Ready"
	})

	// Creating, editing, and saving still works seamlessly in memory.
	blockedDOM.ByTestID("empty-new-btn").Click()
	waitUntil(t, 2*time.Second, "in-memory note created", blockedDOM.Flush, func() bool {
		return blockedDOM.ByTestID("note-title").Exists() && blockedDOM.ByTestID("status-text").Text() == "Saved"
	})
	blockedDOM.ByTestID("note-title").Input("Private Tab Note")
	blockedDOM.ByTestID("note-body").Input("Works even when storage is blocked.")
	blockedDOM.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
	waitUntil(t, 2*time.Second, "in-memory note saved", blockedDOM.Flush, func() bool {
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
}

func TestMultiTabIndependentSavesDoNotOverwriteEachOther(t *testing.T) {
	mt := testkit.NewMultiTab(t, 2)

	domA := mt.Mount(0, Notepad)
	domB := mt.Mount(1, Notepad)

	waitUntil(t, 2*time.Second, "both tabs ready", func() { domA.Flush(); domB.Flush() }, func() bool {
		return domA.ByTestID("status-text").Text() == "Ready" &&
			domB.ByTestID("status-text").Text() == "Ready"
	})

	// Tab A creates and edits its own note.
	domA.ByTestID("sidebar-new-btn").Click()
	waitUntil(t, 2*time.Second, "tab A note open", domA.Flush, func() bool {
		return domA.ByTestID("note-title").Exists()
	})
	domA.ByTestID("note-title").Input("Entry From Tab A")
	domA.ByTestID("note-body").Input("Written in Tab A")

	// Tab B creates and edits a DIFFERENT note simultaneously.
	domB.ByTestID("sidebar-new-btn").Click()
	waitUntil(t, 2*time.Second, "tab B note open", domB.Flush, func() bool {
		return domB.ByTestID("note-title").Exists()
	})
	domB.ByTestID("note-title").Input("Entry From Tab B")
	domB.ByTestID("note-body").Input("Written in Tab B")

	// Save both tabs via Ctrl+S.
	domA.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
	domB.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})

	// Both tabs must converge to 2 entries via IndexedDB + BroadcastChannel without overwriting each other!
	waitUntil(t, 3*time.Second, "both tabs see 2 entries", func() { domA.Flush(); domB.Flush() }, func() bool {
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
}

func TestMenuKeyboardFocusReactiveDisabledAndModSShortcut(t *testing.T) {
	mt := testkit.NewMultiTab(t, 1)
	dom := mt.Mount(0, Embedded)

	waitUntil(t, 2*time.Second, "embedded notepad ready", dom.Flush, func() bool {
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
	waitUntil(t, 2*time.Second, "entry created from keyboard menu", dom.Flush, func() bool {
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
	waitUntil(t, 2*time.Second, "Mod+S shortcut save", dom.Flush, func() bool {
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
}
