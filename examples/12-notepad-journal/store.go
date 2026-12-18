// Package notepad implements a Classic Windows 95 Notepad Journal application
// showcasing GoWebFrameWerks v1.1.0 local-first primitives: IndexedDB with
// graceful in-memory fallback, zero-reflection RecordCodec, serialized FIFO
// WriteQueue with completion callbacks, crash-safe storage.Draft recovery,
// owner-scoped rx.Debouncer autosave, app.OnBeforeUnload flush, BroadcastChannel
// multi-tab live sync, and headless WAI-ARIA Menubar, Menu, and Dialog widgets.
package notepad

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

const (
	dbName        = "gwfw-notepad-journal"
	notesStore    = "notes"
	draftKey      = "gwfw:notepad:draft"
	prefWrapKey   = "gwfw:notepad:word-wrap"
	prefStatusKey = "gwfw:notepad:status-bar"
	prefFontKey   = "gwfw:notepad:font-size"
	channelName   = "gwfw-notepad"

	defaultFontSize = 14
	minFontSize     = 10
	maxFontSize     = 28
	autosaveDelay   = 500 * time.Millisecond
)

var globalNoteSeq atomic.Uint64

// Note represents a single journal entry persisted in IndexedDB.
type Note struct {
	ID        string
	Title     string
	Body      string
	CreatedAt int64 // Unix milliseconds
	UpdatedAt int64 // Unix milliseconds
}

// noteRecordCodec encodes and decodes Note values using GoWebFrameWerks'
// zero-reflection, length-prefixed, version-checked binary record format.
var noteRecordCodec = idb.RecordCodec[Note](
	1,
	func(w *idb.RecordWriter, n Note) {
		w.String(n.ID).
			String(n.Title).
			String(n.Body).
			Int64(n.CreatedAt).
			Int64(n.UpdatedAt)
	},
	func(r *idb.RecordReader) (Note, error) {
		return Note{
			ID:        r.String(),
			Title:     r.String(),
			Body:      r.String(),
			CreatedAt: r.Int64(),
			UpdatedAt: r.Int64(),
		}, nil
	},
)

// noteCodec wraps noteRecordCodec with backward-compatible decoding for legacy
// "v1|<id>|<created>|<updated>|<titleLen>:<title><body>" records.
var noteCodec = idb.NewFuncCodec[Note](
	func(n Note) ([]byte, error) {
		return noteRecordCodec.Encode(n)
	},
	func(data []byte) (Note, error) {
		if n, err := noteRecordCodec.Decode(data); err == nil {
			return n, nil
		}
		if len(data) >= 3 && data[0] == 'v' && data[1] == '1' && data[2] == '|' {
			return decodeLegacyV1Note(string(data))
		}
		return noteRecordCodec.Decode(data)
	},
)

func decodeLegacyV1Note(raw string) (Note, error) {
	rest := strings.TrimPrefix(raw, "v1|")
	parts := strings.SplitN(rest, "|", 4)
	if len(parts) != 4 {
		return Note{}, idb.ErrCodec
	}
	created, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return Note{}, idb.ErrCodec
	}
	updated, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return Note{}, idb.ErrCodec
	}
	lenStr, payload, ok := strings.Cut(parts[3], ":")
	if !ok {
		return Note{}, idb.ErrCodec
	}
	titleLen, err := strconv.Atoi(lenStr)
	if err != nil || titleLen < 0 || titleLen > len(payload) {
		return Note{}, idb.ErrCodec
	}
	return Note{
		ID:        parts[0],
		Title:     payload[:titleLen],
		Body:      payload[titleLen:],
		CreatedAt: created,
		UpdatedAt: updated,
	}, nil
}

func encodeDraft(n Note) (string, error) {
	b, err := noteRecordCodec.Encode(n)
	if err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(b), nil
}

func decodeDraft(raw string) (Note, error) {
	b, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil {
		return Note{}, err
	}
	return noteCodec.Decode(b)
}

func noteDBOpts() idb.OpenOpts {
	return idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: notesStore})
				},
			},
		},
	}
}

func noteID(n Note) string       { return n.ID }
func noteUpdatedAt(n Note) int64 { return n.UpdatedAt }

func sortNotesNewestFirst(items []Note) {
	slices.SortFunc(items, func(a, b Note) int {
		if a.UpdatedAt != b.UpdatedAt {
			if a.UpdatedAt > b.UpdatedAt {
				return -1
			}
			return 1
		}
		if a.CreatedAt != b.CreatedAt {
			if a.CreatedAt > b.CreatedAt {
				return -1
			}
			return 1
		}
		return strings.Compare(b.ID, a.ID)
	})
}

func displayTitle(title string) string {
	t := strings.TrimSpace(title)
	if t == "" {
		return "Untitled"
	}
	return t
}

func formatTimestamp(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04")
}

// journal manages reactive state, IndexedDB persistence, crash-safe drafts,
// debounced autosave, and cross-tab BroadcastChannel synchronization.
type journal struct {
	ctx         context.Context
	notes       *rx.KeyedList[string, Note]
	activeID    *rx.Signal[string]
	title       *rx.Signal[string]
	body        *rx.Signal[string]
	status      *rx.Signal[string]
	storageMode *rx.Signal[string]
	memoryOnly  *rx.Signal[bool]
	dirty       *rx.Signal[bool]
	loading     *rx.Signal[bool]
	ready       *rx.Signal[bool]

	wordWrap   *storage.StoredSignal[bool]
	showStatus *storage.StoredSignal[bool]
	fontSize   *storage.StoredSignal[int]
	draft      *storage.Draft[Note]

	queue     *idb.WriteQueue
	debouncer *rx.Debouncer
	bus       *realtime.BroadcastBus
	titleRef  *h.ElRef

	mu       sync.Mutex
	db       *idb.DB
	dbErr    error
	dbReady  chan struct{}
	lastTS   int64
	disposed bool
}

func newJournal(ctx context.Context) *journal {
	j := &journal{
		ctx:         ctx,
		notes:       rx.NewKeyedList[string, Note](nil, noteID),
		activeID:    rx.New(""),
		title:       rx.New(""),
		body:        rx.New(""),
		status:      rx.New("Loading..."),
		storageMode: rx.New("IndexedDB"),
		memoryOnly:  rx.New(false),
		dirty:       rx.New(false),
		loading:     rx.New(true),
		ready:       rx.New(false),
		wordWrap:    storage.LocalSignal(ctx, prefWrapKey, true),
		showStatus:  storage.LocalSignal(ctx, prefStatusKey, true),
		fontSize:    storage.LocalSignal(ctx, prefFontKey, defaultFontSize),
		draft:       storage.NewDraft(ctx, draftKey, encodeDraft, decodeDraft),
		queue:       idb.NewWriteQueue(ctx),
		titleRef:    &h.ElRef{},
		dbReady:     make(chan struct{}),
	}
	j.debouncer = rx.NewDebouncer(ctx, autosaveDelay, j.saveActive)

	// Flush pending unsaved edits on pagehide / beforeunload.
	app.OnBeforeUnload(ctx, j.flush)

	// Open cross-tab BroadcastChannel for live multi-tab synchronization.
	if bus, err := realtime.OpenChannel(ctx, channelName); err == nil {
		j.bus = bus
		bus.OnMessage(j.onBroadcast)
	}

	rx.OnCleanup(ctx, func() {
		var flushNote Note
		var shouldFlush bool
		if j.ready.Peek() && (j.dirty.Peek() || j.debouncer.Pending()) {
			if note, ok := j.snapshotForSave(); ok {
				j.draft.Save(note)
				flushNote = note
				shouldFlush = true
			}
		}

		j.mu.Lock()
		j.disposed = true
		db := j.db
		bus := j.bus
		j.bus = nil
		j.mu.Unlock()

		j.debouncer.Cancel()
		j.queue.Close()
		if bus != nil {
			_ = bus.Close()
		}
		if db != nil {
			if shouldFlush && !j.memoryOnly.Peek() {
				go func(db *idb.DB, note Note) {
					flushCtx, cancel := context.WithTimeout(context.WithoutCancel(j.ctx), 2*time.Second)
					defer cancel()
					if err := idb.Put(flushCtx, db, notesStore, note.ID, note, noteCodec); err == nil {
						if d, ok := j.draft.Load(); ok && d.ID == note.ID && d.UpdatedAt <= note.UpdatedAt {
							j.draft.Clear()
						}
					}
					_ = db.Close()
				}(db, flushNote)
			} else {
				_ = db.Close()
			}
		}
	})

	// Open IndexedDB asynchronously (degrading cleanly to in-memory storage if blocked).
	app.Go(ctx, func(bgCtx context.Context) {
		j.initDB(bgCtx)
	})

	return j
}

func (j *journal) isDisposed() bool {
	j.mu.Lock()
	d := j.disposed
	j.mu.Unlock()
	return d || j.ctx.Err() != nil
}

func (j *journal) nextTimestamp(minTS int64) int64 {
	now := time.Now().UnixMilli()
	j.mu.Lock()
	if now <= j.lastTS {
		now = j.lastTS + 1
	}
	if now <= minTS {
		now = minTS + 1
	}
	j.lastTS = now
	j.mu.Unlock()
	return now
}

func (j *journal) waitDB(ctx context.Context) (*idb.DB, error) {
	select {
	case <-j.dbReady:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	j.mu.Lock()
	db, err := j.db, j.dbErr
	j.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if db == nil {
		return nil, idb.ErrClosed
	}
	return db, nil
}

func (j *journal) initDB(bgCtx context.Context) {
	db, degraded, err := idb.OpenWithFallback(bgCtx, dbName, noteDBOpts())
	j.mu.Lock()
	disposed := j.disposed
	if !disposed {
		j.db = db
		j.dbErr = err
	}
	close(j.dbReady)
	j.mu.Unlock()

	if disposed {
		if db != nil {
			_ = db.Close()
		}
		return
	}
	if err != nil {
		j.memoryOnly.Set(true)
		j.storageMode.Set("Memory only")
		j.status.Set("Storage error: " + err.Error())
		j.loading.Set(false)
		return
	}
	if degraded {
		j.memoryOnly.Set(true)
		j.storageMode.Set("Memory only")
	} else {
		j.memoryOnly.Set(false)
		j.storageMode.Set("IndexedDB")
	}

	var persisted []Note
	readErr := db.ReadTx(bgCtx, []string{notesStore}, func(tx *idb.Tx) error {
		idb.Then(tx, idb.GetAll[Note](tx, notesStore, noteCodec), func(all []Note) error {
			persisted = all
			return nil
		})
		return nil
	})
	if readErr != nil && !errors.Is(readErr, idb.ErrNotFound) {
		j.status.Set("Load failed: " + readErr.Error())
		j.loading.Set(false)
		return
	}
	if j.isDisposed() {
		return
	}

	merged, recovered, didRecover := j.draft.Reconcile(persisted, noteID, noteUpdatedAt)

	// Preserve any note created by the user before initial IndexedDB load finished.
	inMemory := j.notes.PeekAll()
	if len(inMemory) > 0 {
		byID := make(map[string]Note, len(merged)+len(inMemory))
		for _, n := range merged {
			byID[n.ID] = n
		}
		for _, n := range inMemory {
			if existing, ok := byID[n.ID]; !ok || n.UpdatedAt >= existing.UpdatedAt {
				byID[n.ID] = n
			}
		}
		merged = make([]Note, 0, len(byID))
		for _, n := range byID {
			merged = append(merged, n)
		}
	}

	sortNotesNewestFirst(merged)

	rx.Batch(j.ctx, func() {
		j.notes.SetAll(merged)
		j.loading.Set(false)
		j.ready.Set(true)
		if didRecover && j.activeID.Peek() == "" {
			j.activeID.Set(recovered.ID)
			j.title.Set(recovered.Title)
			j.body.Set(recovered.Body)
			j.dirty.Set(true)
			j.status.Set("Recovered unsaved draft")
		} else if j.activeID.Peek() == "" && len(merged) > 0 {
			first := merged[0]
			j.activeID.Set(first.ID)
			j.title.Set(first.Title)
			j.body.Set(first.Body)
			j.dirty.Set(false)
			j.status.Set("Ready")
		} else if j.activeID.Peek() == "" {
			j.status.Set("Ready")
		}
	})

	if didRecover {
		j.persistNote(recovered, true)
	}
}

func (j *journal) findNote(id string) (Note, bool) {
	if id == "" {
		return Note{}, false
	}
	for _, n := range j.notes.PeekAll() {
		if n.ID == id {
			return n, true
		}
	}
	return Note{}, false
}

func (j *journal) snapshotForSave() (Note, bool) {
	id := j.activeID.Peek()
	if id == "" {
		return Note{}, false
	}
	base, ok := j.findNote(id)
	title := j.title.Peek()
	body := j.body.Peek()
	if !ok {
		now := j.nextTimestamp(0)
		return Note{
			ID:        id,
			Title:     title,
			Body:      body,
			CreatedAt: now,
			UpdatedAt: now,
		}, true
	}
	updated := base
	updated.Title = title
	updated.Body = body
	if j.dirty.Peek() || base.Title != title || base.Body != body {
		updated.UpdatedAt = j.nextTimestamp(base.UpdatedAt)
	}
	return updated, true
}

func (j *journal) upsertInList(note Note) {
	all := j.notes.PeekAll()
	out := make([]Note, 0, len(all)+1)
	found := false
	for _, item := range all {
		if item.ID == note.ID {
			out = append(out, note)
			found = true
		} else {
			out = append(out, item)
		}
	}
	if !found {
		out = append(out, note)
	}
	sortNotesNewestFirst(out)
	j.notes.SetAll(out)
}

func (j *journal) removeFromList(id string) []Note {
	all := j.notes.PeekAll()
	out := make([]Note, 0, len(all))
	for _, item := range all {
		if item.ID != id {
			out = append(out, item)
		}
	}
	j.notes.SetAll(out)
	return out
}

func (j *journal) newEntry() {
	if !j.ready.Peek() {
		return
	}
	if j.dirty.Peek() {
		j.flush()
	}
	now := j.nextTimestamp(0)
	seq := globalNoteSeq.Add(1)
	id := "note-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.FormatUint(seq, 36)
	note := Note{
		ID:        id,
		Title:     "",
		Body:      "",
		CreatedAt: now,
		UpdatedAt: now,
	}

	rx.Batch(j.ctx, func() {
		j.upsertInList(note)
		j.activeID.Set(note.ID)
		j.title.Set("")
		j.body.Set("")
		j.dirty.Set(false)
		j.status.Set("Saving...")
	})
	j.persistNote(note, false)
	rx.AfterCommit(j.ctx, func() {
		if j.titleRef != nil && j.titleRef.IsConnected() {
			j.titleRef.Focus()
		}
	})
}

func (j *journal) openNote(id string) {
	if !j.ready.Peek() || id == "" || id == j.activeID.Peek() {
		return
	}
	if j.dirty.Peek() {
		j.flush()
	}
	note, ok := j.findNote(id)
	if !ok {
		return
	}
	rx.Batch(j.ctx, func() {
		j.activeID.Set(note.ID)
		j.title.Set(note.Title)
		j.body.Set(note.Body)
		j.dirty.Set(false)
		j.status.Set("Ready")
	})
}

func (j *journal) editTitle(val string) {
	j.applyEdit(val, j.body.Peek())
}

func (j *journal) editBody(val string) {
	j.applyEdit(j.title.Peek(), val)
}

func (j *journal) applyEdit(title, body string) {
	if !j.ready.Peek() {
		return
	}
	id := j.activeID.Peek()
	if id == "" {
		return
	}
	prev, ok := j.findNote(id)
	if !ok {
		now := j.nextTimestamp(0)
		prev = Note{ID: id, CreatedAt: now, UpdatedAt: now}
	}
	updated := Note{
		ID:        prev.ID,
		Title:     title,
		Body:      body,
		CreatedAt: prev.CreatedAt,
		UpdatedAt: j.nextTimestamp(prev.UpdatedAt),
	}

	rx.Batch(j.ctx, func() {
		j.title.Set(title)
		j.body.Set(body)
		j.upsertInList(updated)
		j.dirty.Set(true)
		j.status.Set("Unsaved changes...")
	})
	j.draft.Save(updated)
	j.debouncer.Trigger()
}

func (j *journal) saveNow(_ h.Event) {
	if !j.ready.Peek() || j.activeID.Peek() == "" {
		return
	}
	j.saveActive()
}

func (j *journal) saveActive() {
	if !j.ready.Peek() {
		return
	}
	note, ok := j.snapshotForSave()
	if !ok {
		return
	}
	j.debouncer.Cancel()
	j.upsertInList(note)
	j.draft.Save(note)
	j.persistNote(note, true)
}

func (j *journal) flush() {
	if !j.ready.Peek() || (!j.dirty.Peek() && !j.debouncer.Pending()) {
		return
	}
	note, ok := j.snapshotForSave()
	if !ok {
		return
	}
	// Synchronous crash-safe localStorage snapshot before enqueueing IDB write.
	j.draft.Save(note)
	j.debouncer.Cancel()
	j.upsertInList(note)
	j.persistNote(note, true)
}

func (j *journal) persistNote(note Note, clearDraft bool) {
	j.status.Set("Saving...")
	j.queue.EnqueueDone(
		func(qCtx context.Context) error {
			db, err := j.waitDB(qCtx)
			if err != nil {
				return err
			}
			return idb.Put(qCtx, db, notesStore, note.ID, note, noteCodec)
		},
		func(err error) {
			if j.isDisposed() {
				return
			}
			if err != nil {
				j.status.Set("Save failed: " + err.Error())
				return
			}
			if clearDraft && !j.memoryOnly.Peek() {
				if d, ok := j.draft.Load(); ok && d.ID == note.ID && d.UpdatedAt <= note.UpdatedAt {
					j.draft.Clear()
				}
			}
			cur, hasCur := j.findNote(note.ID)
			if !hasCur || cur.UpdatedAt < note.UpdatedAt {
				j.upsertInList(note)
				cur = note
				hasCur = true
			}
			if j.activeID.Peek() == note.ID && (!hasCur || cur.UpdatedAt <= note.UpdatedAt) {
				rx.Batch(j.ctx, func() {
					j.dirty.Set(false)
					j.status.Set("Saved")
				})
			} else if !j.dirty.Peek() {
				j.status.Set("Saved")
			}
			j.broadcast("put:" + note.ID)
		},
	)
}

func (j *journal) deleteByID(id string) {
	if !j.ready.Peek() || id == "" {
		return
	}
	if _, exists := j.findNote(id); !exists {
		if d, ok := j.draft.Load(); ok && d.ID == id {
			j.draft.Clear()
		}
		return
	}
	deletingActive := j.activeID.Peek() == id
	if deletingActive {
		j.debouncer.Cancel()
	}
	if d, ok := j.draft.Load(); ok && d.ID == id {
		j.draft.Clear()
	}

	remaining := j.removeFromList(id)
	rx.Batch(j.ctx, func() {
		if deletingActive {
			if len(remaining) > 0 {
				next := remaining[0]
				j.activeID.Set(next.ID)
				j.title.Set(next.Title)
				j.body.Set(next.Body)
			} else {
				j.activeID.Set("")
				j.title.Set("")
				j.body.Set("")
			}
			j.dirty.Set(false)
			j.status.Set("Deleting...")
		} else if !j.dirty.Peek() {
			j.status.Set("Deleting...")
		}
	})

	j.queue.EnqueueDone(
		func(qCtx context.Context) error {
			db, err := j.waitDB(qCtx)
			if err != nil {
				return err
			}
			return idb.Delete(qCtx, db, notesStore, id)
		},
		func(err error) {
			if j.isDisposed() {
				return
			}
			if err != nil {
				j.status.Set("Delete failed: " + err.Error())
				return
			}
			if !j.dirty.Peek() {
				j.status.Set("Deleted")
			}
			j.broadcast("del:" + id)
		},
	)
}

func (j *journal) broadcast(msg string) {
	j.mu.Lock()
	bus := j.bus
	j.mu.Unlock()
	if bus != nil {
		_ = bus.Post([]byte(msg))
	}
}

func (j *journal) onBroadcast(data []byte) {
	if j.isDisposed() {
		return
	}
	kind, id, ok := strings.Cut(string(data), ":")
	if !ok || id == "" {
		return
	}
	switch kind {
	case "put":
		app.Go(j.ctx, func(bgCtx context.Context) {
			db, err := j.waitDB(bgCtx)
			if err != nil {
				return
			}
			remote, found, err := idb.Get[Note](bgCtx, db, notesStore, id, noteCodec)
			if err != nil || !found || j.isDisposed() {
				return
			}
			j.applyRemotePut(remote)
		})
	case "del":
		j.applyRemoteDelete(id)
	}
}

func (j *journal) applyRemotePut(remote Note) {
	curID := j.activeID.Peek()
	if curID == remote.ID && j.dirty.Peek() {
		// Never clobber in-progress local edits if local timestamp is newer.
		if local, ok := j.findNote(remote.ID); ok && local.UpdatedAt > remote.UpdatedAt {
			return
		}
	}

	rx.Batch(j.ctx, func() {
		j.upsertInList(remote)
		if curID == remote.ID && !j.dirty.Peek() {
			j.title.Set(remote.Title)
			j.body.Set(remote.Body)
		}
		if !j.dirty.Peek() {
			j.status.Set("Synced from another tab")
		}
	})
}

func (j *journal) applyRemoteDelete(id string) {
	curID := j.activeID.Peek()
	remaining := j.removeFromList(id)
	rx.Batch(j.ctx, func() {
		if curID == id && !j.dirty.Peek() {
			if len(remaining) > 0 {
				next := remaining[0]
				j.activeID.Set(next.ID)
				j.title.Set(next.Title)
				j.body.Set(next.Body)
			} else {
				j.activeID.Set("")
				j.title.Set("")
				j.body.Set("")
			}
		}
		if !j.dirty.Peek() {
			j.status.Set("Synced from another tab")
		}
	})
}

func (j *journal) toggleWordWrap() {
	j.wordWrap.Set(!j.wordWrap.Peek())
}

func (j *journal) toggleStatusBar() {
	j.showStatus.Set(!j.showStatus.Peek())
}

func (j *journal) largerText() {
	cur := j.fontSize.Peek()
	if cur < maxFontSize {
		j.fontSize.Set(cur + 2)
	}
}

func (j *journal) smallerText() {
	cur := j.fontSize.Peek()
	if cur > minFontSize {
		j.fontSize.Set(cur - 2)
	}
}

func (j *journal) resetTextSize() {
	j.fontSize.Set(defaultFontSize)
}

func (j *journal) activeCreatedText(t *rx.Track) string {
	id := j.activeID.Get(t)
	if id == "" {
		return "—"
	}
	for _, n := range j.notes.All(t) {
		if n.ID == id {
			return "Created: " + formatTimestamp(n.CreatedAt)
		}
	}
	return "—"
}
