// Package offlinepwa implements GoWebFrameWerks graduated example 08:
// an offline-first notes PWA combining storage.LocalSignal, IndexedDB
// migrations and transactional Fut/Then chains, reactive online/update
// status, and a durable MutationQueue with 409 conflict resolution.
package offlinepwa

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

const (
	appBuildHash = "ex08-v1"
	notesDBName  = "ex08-offline-notes"
	notesStore   = "notes"
	metaStore    = "meta"
	titleIndex   = "by_title"
)

var (
	errCorruptNote = errors.New("offlinepwa: corrupt encoded note")

	pageStyle = css.Style(
		css.MaxWidth(css.Px(760)),
		css.MarginAuto(),
		css.Padding(css.Rem(1.5)),
		css.FontSans(),
	)
	darkThemeStyle = css.Style(
		css.Bg("#0f172a"),
		css.Color("#f8fafc"),
	)
	lightThemeStyle = css.Style(
		css.Bg("#ffffff"),
		css.Color("#0f172a"),
	)
	bannerStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.PaddingX(css.Rem(1)),
		css.PaddingY(css.Rem(0.75)),
		css.MarginY(css.Rem(0.75)),
		css.Radius(css.Px(8)),
		css.Bg("#fef3c7"),
		css.Color("#92400e"),
	)
	headerRowStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.75)),
		css.MarginY(css.Rem(0.75)),
	)
	badgeOnlineStyle = css.Style(
		css.PaddingX(css.Rem(0.6)),
		css.PaddingY(css.Rem(0.25)),
		css.RadiusFull(),
		css.Bg("#dcfce7"),
		css.Color("#166534"),
		css.FontSizeSM(),
	)
	badgeOfflineStyle = css.Style(
		css.PaddingX(css.Rem(0.6)),
		css.PaddingY(css.Rem(0.25)),
		css.RadiusFull(),
		css.Bg("#fee2e2"),
		css.Color("#991b1b"),
		css.FontSizeSM(),
	)
	cardStyle = css.Style(
		css.Padding(css.Rem(0.9)),
		css.MarginY(css.Rem(0.5)),
		css.Border("1px solid #cbd5e1"),
		css.Radius(css.Px(8)),
	)
	formStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(0.6)),
		css.MarginY(css.Rem(1)),
	)
	inputStyle = css.Style(
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.5)),
		css.Border("1px solid #94a3b8"),
		css.Radius(css.Px(6)),
	)
	buttonStyle = css.Style(
		css.PaddingX(css.Rem(0.9)),
		css.PaddingY(css.Rem(0.5)),
		css.Radius(css.Px(6)),
		css.Bg("#2563eb"),
		css.Color("#ffffff"),
		css.CursorPointer(),
	)
)

// Note represents an offline-first note persisted in IndexedDB and synced via MutationQueue.
type Note struct {
	ID        string
	Title     string
	Body      string
	Version   int
	UpdatedAt int64
}

// NoteIDBCodec is a zero-reflection idb.Codec[Note].
type NoteIDBCodec struct{}

// Encode serializes n into a deterministic length-prefixed byte slice.
func (NoteIDBCodec) Encode(n Note) ([]byte, error) {
	return []byte(encodeNote(n)), nil
}

// Decode parses a Note serialized by Encode.
func (NoteIDBCodec) Decode(data []byte) (Note, error) {
	return decodeNote(string(data))
}

// NoteStorageCodec is a zero-reflection storage.StorageCodec[Note].
type NoteStorageCodec struct{}

// Encode serializes n into a deterministic length-prefixed string.
func (NoteStorageCodec) Encode(n Note) (string, error) {
	return encodeNote(n), nil
}

// Decode parses a Note serialized by Encode.
func (NoteStorageCodec) Decode(raw string) (Note, error) {
	return decodeNote(raw)
}

func appendField(b []byte, s string) []byte {
	b = strconv.AppendInt(b, int64(len(s)), 10)
	b = append(b, ':')
	return append(b, s...)
}

func readField(raw string) (val, rest string, err error) {
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return "", "", errCorruptNote
	}
	n, err := strconv.Atoi(raw[:colon])
	if err != nil || n < 0 {
		return "", "", errCorruptNote
	}
	after := raw[colon+1:]
	if len(after) < n {
		return "", "", errCorruptNote
	}
	return after[:n], after[n:], nil
}

func encodeNote(n Note) string {
	buf := make([]byte, 0, len(n.ID)+len(n.Title)+len(n.Body)+32)
	buf = appendField(buf, n.ID)
	buf = appendField(buf, n.Title)
	buf = appendField(buf, n.Body)
	buf = strconv.AppendInt(buf, int64(n.Version), 10)
	buf = append(buf, ':')
	buf = strconv.AppendInt(buf, n.UpdatedAt, 10)
	return string(buf)
}

func decodeNote(raw string) (Note, error) {
	var n Note
	var rest string
	var err error
	if n.ID, rest, err = readField(raw); err != nil {
		return Note{}, err
	}
	if n.Title, rest, err = readField(rest); err != nil {
		return Note{}, err
	}
	if n.Body, rest, err = readField(rest); err != nil {
		return Note{}, err
	}
	colon := strings.IndexByte(rest, ':')
	if colon <= 0 {
		return Note{}, errCorruptNote
	}
	ver, err := strconv.Atoi(rest[:colon])
	if err != nil {
		return Note{}, errCorruptNote
	}
	ts, err := strconv.ParseInt(rest[colon+1:], 10, 64)
	if err != nil {
		return Note{}, errCorruptNote
	}
	n.Version = ver
	n.UpdatedAt = ts
	return n, nil
}

// DBMigrations returns the strictly ascending IndexedDB schema migrations.
func DBMigrations() []idb.Migration {
	return []idb.Migration{
		{
			Version: 1,
			Up: func(u *idb.Upgrader) error {
				if err := u.CreateStore(idb.StoreSchema{Name: notesStore, KeyPath: "id"}); err != nil {
					return err
				}
				return u.CreateStore(idb.StoreSchema{Name: metaStore, KeyPath: "key"})
			},
		},
		{
			Version: 2,
			Up: func(u *idb.Upgrader) error {
				return u.AddIndex(notesStore, idb.IndexSchema{
					Name:    titleIndex,
					KeyPath: "title",
				})
			},
		},
	}
}

// OpenNotesDB opens the IndexedDB database with ascending schema migrations.
func OpenNotesDB(ctx context.Context) (*idb.DB, error) {
	return idb.Open(ctx, notesDBName, idb.OpenOpts{
		Migrations: DBMigrations(),
	})
}

// SaveNoteTx persists n, updates its title index, and atomically records the
// updated note count in the meta store using non-yielding Fut/Then chaining.
func SaveNoteTx(ctx context.Context, db *idb.DB, n Note) error {
	if db == nil {
		return idb.ErrClosed
	}
	return db.WriteTx(ctx, []string{notesStore, metaStore}, func(tx *idb.Tx) error {
		putFut := idb.TxPut(tx, notesStore, n.ID, n, NoteIDBCodec{})
		idb.Then(tx, putFut, func(_ struct{}) error {
			idxFut := idb.TxPutIndex(tx, notesStore, titleIndex, n.Title, n.ID)
			idb.Then(tx, idxFut, func(_ struct{}) error {
				countFut := idb.TxCount(tx, notesStore)
				idb.Then(tx, countFut, func(count int) error {
					idb.TxPut(tx, metaStore, "note_count", count)
					return nil
				})
				return nil
			})
			return nil
		})
		return nil
	})
}

// NewNotesQueue creates a durable MutationQueue[Note] with 409 conflict resolution.
func NewNotesQueue(
	ctx context.Context,
	send func(context.Context, pwa.QueuedMutation[Note]) pwa.MutationSendResult,
	onRollback func(context.Context, Note, int, error),
) (*pwa.MutationQueue[Note], error) {
	return pwa.NewMutationQueue(ctx, pwa.MutationQueueOpts[Note]{
		Name:       "ex08-notes",
		Codec:      NoteStorageCodec{},
		Send:       send,
		OnRollback: onRollback,
		OnConflict: func(_ context.Context, local Note, serverBody []byte) (Note, bool, error) {
			serverVer := local.Version
			bodyStr := string(serverBody)
			if strings.HasPrefix(bodyStr, "version:") {
				if parsed, err := strconv.Atoi(strings.TrimPrefix(bodyStr, "version:")); err == nil && parsed > serverVer {
					serverVer = parsed
				}
			}
			local.Version = serverVer + 1
			return local, true, nil
		},
	})
}

// NewApp constructs the offline-first notes GoWebFrameWerks application.
func NewApp() *app.App {
	mux := router.New()
	mux.Handle("/", notesPage)
	return app.New(mux, app.WithBuildHash(appBuildHash))
}

func defaultNoteSend(_ context.Context, _ pwa.QueuedMutation[Note]) pwa.MutationSendResult {
	return pwa.MutationSendResult{Status: 200}
}

func notesPage(ctx context.Context, _ *router.Context) h.Node {
	theme := storage.LocalSignal(ctx, "ex08:theme", "light")
	online := pwa.Online(ctx)

	reg, _ := pwa.Register(ctx, "/sw.js")
	var updateAvail rx.Read[bool] = rx.Const(false)
	if reg != nil {
		updateAvail = reg.UpdateAvailable()
	}

	db, _ := OpenNotesDB(ctx)
	rx.OnCleanup(ctx, func() {
		if db != nil {
			_ = db.Close()
		}
	})

	mq, _ := NewNotesQueue(ctx, defaultNoteSend, nil)
	notesList := rx.NewKeyedList(nil, func(n Note) string { return n.ID })
	titleInput := rx.New("")
	bodyInput := rx.New("")
	nextID := rx.New(1)

	rx.Effect(ctx, func(effCtx context.Context, t *rx.Track) {
		if online.Get(t) && mq != nil && mq.PendingCount(rx.Untracked) > 0 {
			app.Go(effCtx, func(bg context.Context) {
				_ = mq.Flush(bg)
			})
		}
	})

	saveNote := func() {
		title := strings.TrimSpace(titleInput.Peek())
		if title == "" {
			return
		}
		idNum := nextID.Peek()
		nextID.Set(idNum + 1)
		n := Note{
			ID:      "note-" + strconv.Itoa(idNum),
			Title:   title,
			Body:    strings.TrimSpace(bodyInput.Peek()),
			Version: 1,
		}
		if db != nil {
			_ = SaveNoteTx(ctx, db, n)
		}
		notesList.Append(n)
		if mq != nil {
			_ = mq.Enqueue(ctx, n)
			if online.Peek() {
				app.Go(ctx, func(bg context.Context) {
					_ = mq.Flush(bg)
				})
			}
		}
		titleInput.Set("")
		bodyInput.Set("")
	}

	return h.Main(
		head.Title("Offline-First Notes — GoWebFrameWerks"),
		pageStyle,
		css.When(func(t *rx.Track) bool { return theme.Get(t) == "dark" }, css.Bg("#0f172a"), css.Color("#f8fafc")),
		h.IfElse(
			func(t *rx.Track) bool { return theme.Get(t) == "dark" },
			func(_ context.Context) h.Node { return h.Div(darkThemeStyle, h.Data("theme", "dark")) },
			func(_ context.Context) h.Node { return h.Div(lightThemeStyle, h.Data("theme", "light")) },
		),
		h.If(
			func(t *rx.Track) bool { return updateAvail.Get(t) },
			func(_ context.Context) h.Node {
				return h.Div(
					h.TestID("update-banner"),
					bannerStyle,
					h.Span(h.Text("A new version of Offline Notes is ready.")),
					h.Button(
						h.TestID("apply-update"),
						h.Type("button"),
						buttonStyle,
						h.Text("Update Now"),
						h.OnClick(func(_ h.Event) {
							if reg != nil {
								_ = reg.ApplyUpdate(ctx)
							}
						}),
					),
				)
			},
		),
		h.Header(
			headerRowStyle,
			h.H1(h.Text("Offline-First Notes")),
			h.Div(
				h.IfElse(
					func(t *rx.Track) bool { return online.Get(t) },
					func(_ context.Context) h.Node {
						return h.Span(h.TestID("net-status"), badgeOnlineStyle, h.Text("Online"))
					},
					func(_ context.Context) h.Node {
						return h.Span(h.TestID("net-status"), badgeOfflineStyle, h.Text("Offline"))
					},
				),
				h.Button(
					h.TestID("theme-toggle"),
					h.Type("button"),
					buttonStyle,
					h.BindText(func(t *rx.Track) string {
						if theme.Get(t) == "dark" {
							return "Theme: Dark"
						}
						return "Theme: Light"
					}),
					h.OnClick(func(_ h.Event) {
						theme.Update(func(cur string) string {
							if cur == "dark" {
								return "light"
							}
							return "dark"
						})
					}),
				),
			),
		),
		h.P(
			h.TestID("queue-stats"),
			h.Text("Pending sync: "),
			h.BindInt(func(t *rx.Track) int {
				if mq == nil {
					return 0
				}
				return mq.PendingCount(t)
			}),
			h.Text(" | Dead letters: "),
			h.BindInt(func(t *rx.Track) int {
				if mq == nil {
					return 0
				}
				return mq.DeadLetterCount(t)
			}),
		),
		h.Form(
			formStyle,
			h.OnSubmit(func(_ h.Event) { saveNote() }, h.Prevent()),
			h.Input(
				h.TestID("note-title"),
				h.Type("text"),
				h.Placeholder("Note title"),
				inputStyle,
				h.BindValue(titleInput),
			),
			h.Textarea(
				h.TestID("note-body"),
				h.Placeholder("Write offline note..."),
				inputStyle,
				h.BindValue(bodyInput),
			),
			h.Button(
				h.TestID("save-note"),
				h.Type("submit"),
				buttonStyle,
				h.Text("Save Note"),
			),
		),
		h.Section(
			h.TestID("notes-list"),
			h.For(notesList, func(_ context.Context, item rx.Read[Note], _ rx.Read[int]) h.Node {
				return h.Article(
					cardStyle,
					h.H2(h.BindText(func(t *rx.Track) string { return item.Get(t).Title })),
					h.P(h.BindText(func(t *rx.Track) string { return item.Get(t).Body })),
				)
			}),
		),
	)
}
