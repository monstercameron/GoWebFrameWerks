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
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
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
		css.MinHeightScreen(),
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.FontSans(),
		css.Padding(css.Var("--space-lg")),
	)
	shellStyle = css.Style(
		css.MaxWidth(css.Px(760)),
		css.MarginX(css.Auto),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-md")),
	)
	bannerStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--warning-border)"),
		css.Bg("var(--warning-bg)"),
		css.Color("var(--warning-fg)"),
		css.FontSizeSM(),
	)
	dangerBannerStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--danger)"),
		css.Bg("var(--danger-bg)"),
		css.Color("var(--danger-fg)"),
		css.FontSizeSM(),
	)
	headerRowStyle = css.Style(
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
		css.Padding(css.Var("--space-md")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
	)
	headerActionsStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
	)
	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Margin(css.Zero),
	)
	mutedTextStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
		css.Margin(css.Zero),
	)
	badgeOnlineStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.Bg("var(--success-bg)"),
		css.Color("var(--success-fg)"),
		css.Border("1px solid var(--success)"),
		css.FontSizeSM(),
		css.FontMedium(),
	)
	badgeOfflineStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.Bg("var(--danger-bg)"),
		css.Color("var(--danger-fg)"),
		css.Border("1px solid var(--danger)"),
		css.FontSizeSM(),
		css.FontMedium(),
	)
	monoBadgeStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border)"),
	)
	syncPanelStyle = css.Style(
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
		css.Padding(css.Var("--space-md")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
	)
	meterTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(8)),
		css.RadiusFull(),
		css.Bg("var(--surface-alt)"),
		css.Border("1px solid var(--border)"),
		css.Overflow("hidden"),
	)
	meterFillStyle = css.Style(
		css.HeightFull(),
		css.Width(css.Var("--sync-progress")),
		css.Bg("var(--success)"),
		css.RadiusFull(),
	)
	cardStyle = css.Style(
		css.Padding(css.Var("--space-md")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
	)
	notesListStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
		css.Position("relative"),
	)
	formStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
		css.Padding(css.Var("--space-md")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
	)
	inputStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-sm")),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-sm")),
		css.Bg("var(--surface-alt)"),
		css.Color("var(--fg)"),
		css.FontSizeSM(),
		css.Focus(
			css.Outline("2px solid var(--accent)"),
			css.BorderColor("var(--accent)"),
		),
	)
	buttonStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-sm")),
		css.Border("1px solid var(--accent)"),
		css.Bg("var(--accent)"),
		css.Color("#ffffff"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.Bg("var(--accent-hover)")),
		css.FocusVisible(css.Outline("2px solid var(--accent)")),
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
				if err := u.CreateStore(idb.StoreSchema{Name: notesStore}); err != nil {
					return err
				}
				return u.CreateStore(idb.StoreSchema{Name: metaStore})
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
	return app.New(
		mux,
		app.WithBuildHash(appBuildHash),
		app.WithGlobalCSS(
			css.Reset(css.BoxSizing("border-box")),
			css.RootVars(
				css.VarDecl{Name: "--bg", Value: "#f8fafc"},
				css.VarDecl{Name: "--surface", Value: "#ffffff"},
				css.VarDecl{Name: "--surface-alt", Value: "#f1f5f9"},
				css.VarDecl{Name: "--border", Value: "#cbd5e1"},
				css.VarDecl{Name: "--fg", Value: "#0f172a"},
				css.VarDecl{Name: "--muted", Value: "#475569"},
				css.VarDecl{Name: "--accent", Value: "#2563eb"},
				css.VarDecl{Name: "--accent-hover", Value: "#1d4ed8"},
				css.VarDecl{Name: "--success", Value: "#16a34a"},
				css.VarDecl{Name: "--success-bg", Value: "#dcfce7"},
				css.VarDecl{Name: "--success-fg", Value: "#166534"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#fee2e2"},
				css.VarDecl{Name: "--danger-fg", Value: "#991b1b"},
				css.VarDecl{Name: "--warning-bg", Value: "#fef3c7"},
				css.VarDecl{Name: "--warning-fg", Value: "#92400e"},
				css.VarDecl{Name: "--warning-border", Value: "#f59e0b"},
				css.VarDecl{Name: "--space-xs", Value: "0.25rem"},
				css.VarDecl{Name: "--space-sm", Value: "0.65rem"},
				css.VarDecl{Name: "--space-md", Value: "1rem"},
				css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
				css.VarDecl{Name: "--radius-sm", Value: "6px"},
				css.VarDecl{Name: "--radius-md", Value: "10px"},
			),
			css.Theme(`[data-theme="dark"]`,
				css.VarDecl{Name: "--bg", Value: "#0b1120"},
				css.VarDecl{Name: "--surface", Value: "#111827"},
				css.VarDecl{Name: "--surface-alt", Value: "#1e293b"},
				css.VarDecl{Name: "--border", Value: "#334155"},
				css.VarDecl{Name: "--fg", Value: "#f8fafc"},
				css.VarDecl{Name: "--muted", Value: "#94a3b8"},
				css.VarDecl{Name: "--accent", Value: "#3b82f6"},
				css.VarDecl{Name: "--accent-hover", Value: "#60a5fa"},
				css.VarDecl{Name: "--success", Value: "#4ade80"},
				css.VarDecl{Name: "--success-bg", Value: "#052e16"},
				css.VarDecl{Name: "--success-fg", Value: "#86efac"},
				css.VarDecl{Name: "--danger", Value: "#f87171"},
				css.VarDecl{Name: "--danger-bg", Value: "#450a0a"},
				css.VarDecl{Name: "--danger-fg", Value: "#fecaca"},
				css.VarDecl{Name: "--warning-bg", Value: "#451a03"},
				css.VarDecl{Name: "--warning-fg", Value: "#fde68a"},
				css.VarDecl{Name: "--warning-border", Value: "#d97706"},
			),
		),
	)
}

func defaultNoteSend(_ context.Context, _ pwa.QueuedMutation[Note]) pwa.MutationSendResult {
	return pwa.MutationSendResult{Status: 200}
}

func notesPage(ctx context.Context, _ *router.Context) h.Node {
	theme := storage.LocalSignal(ctx, "ex08:theme", "light")
	online := pwa.Online(ctx)
	reducedMotion := anim.MotionPreference(ctx)

	reg, _ := pwa.Register(ctx, "/sw.js")
	updateAvail := rx.Const(false)
	if reg != nil {
		updateAvail = reg.IsUpdateAvailable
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

	syncSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		pending := 0
		if mq != nil {
			pending = mq.PendingCount(t)
		}
		if !online(t) {
			pct := 40.0 - float64(pending)*8.0
			if pct < 12.0 {
				pct = 12.0
			}
			return pct
		}
		if pending == 0 {
			return 100.0
		}
		pct := 100.0 - float64(pending)*20.0
		if pct < 20.0 {
			pct = 20.0
		}
		return pct
	})

	bannerTransition := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(-8px)"},
			{"opacity": "1", "transform": "translateY(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px)"},
			{"opacity": "0", "transform": "translateY(-8px)"},
		},
		Duration: 200 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	noteFlipOpts := anim.FLIPOpts{
		Duration:  220 * time.Millisecond,
		Easing:    "cubic-bezier(0.2, 0, 0, 1)",
		PopLayout: true,
		Enter: &anim.Transition{
			Enter: []anim.Keyframe{
				{"opacity": "0", "transform": "translateY(6px)"},
				{"opacity": "1", "transform": "translateY(0px)"},
			},
			Duration: 180 * time.Millisecond,
		},
		Exit: &anim.Transition{
			Exit: []anim.Keyframe{
				{"opacity": "1", "transform": "scale(1)"},
				{"opacity": "0", "transform": "scale(0.96)"},
			},
			Duration: 160 * time.Millisecond,
		},
	}

	rx.Effect(ctx, func(effCtx context.Context, t *rx.Track) {
		if online(t) && mq != nil && mq.PendingCount(rx.Untracked()) > 0 {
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
			noteCopy := n
			app.Go(ctx, func(bg context.Context) {
				_ = SaveNoteTx(bg, db, noteCopy)
			})
		}
		notesList.Append(n)
		if mq != nil {
			_ = mq.Enqueue(ctx, n)
			if online(rx.Untracked()) {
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
		h.BindAttr("data-theme", theme.Get),
		h.Div(
			shellStyle,
			anim.Presence(updateAvail, bannerTransition, func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
				return h.Div(
					h.TestID("update-banner"),
					bannerStyle,
					h.Span(h.T("A new version of Offline Notes is ready.")),
					h.Button(
						h.TestID("apply-update"),
						h.Type("button"),
						buttonStyle,
						h.T("Update Now"),
						h.Click(func() {
							app.Go(ctx, func(ctx context.Context) {
								ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
								defer cancel()
								// The banner stays when the new version did not take over.
								if err := reg.ApplyUpdate(ctx); err == nil {
									reloadPage()
								}
							})
						}),
					),
				)
			}),
			anim.Presence(
				func(t *rx.Track) bool { return !online(t) },
				bannerTransition,
				func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
					return h.Div(
						h.TestID("offline-banner"),
						bannerStyle,
						h.Span(h.T("You are offline — notes are persisted locally in IndexedDB and queued for replay.")),
					)
				},
			),
			anim.Presence(
				func(t *rx.Track) bool { return mq != nil && mq.DeadLetterCount(t) > 0 },
				bannerTransition,
				func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
					return h.Div(
						h.TestID("conflict-banner"),
						dangerBannerStyle,
						h.Span(h.T("Sync conflicts require attention in the mutation queue.")),
					)
				},
			),
			h.Header(
				headerRowStyle,
				h.H1(titleStyle, h.T("Offline-First Notes")),
				h.Div(
					headerActionsStyle,
					h.Span(
						monoBadgeStyle,
						h.Text(func(t *rx.Track) string {
							if reducedMotion(t) {
								return "motion: reduced"
							}
							return "motion: full"
						}),
					),
					h.IfElse(
						func(t *rx.Track) bool { return online(t) },
						func(_ context.Context) h.Node {
							return h.Span(h.TestID("net-status"), badgeOnlineStyle, h.T("Online"))
						},
						func(_ context.Context) h.Node {
							return h.Span(h.TestID("net-status"), badgeOfflineStyle, h.T("Offline"))
						},
					),
					h.Button(
						h.TestID("theme-toggle"),
						h.Type("button"),
						buttonStyle,
						h.Text(func(t *rx.Track) string {
							if theme.Get(t) == "dark" {
								return "Theme: Dark"
							}
							return "Theme: Light"
						}),
						h.Click(func() {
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
			h.Div(
				syncPanelStyle,
				h.P(
					mutedTextStyle,
					h.TestID("queue-stats"),
					h.T("Pending sync: "),
					h.TextInt(func(t *rx.Track) int {
						if mq == nil {
							return 0
						}
						return mq.PendingCount(t)
					}),
					h.T(" | Dead letters: "),
					h.TextInt(func(t *rx.Track) int {
						if mq == nil {
							return 0
						}
						return mq.DeadLetterCount(t)
					}),
				),
				h.Div(
					meterTrackStyle,
					h.Div(
						meterFillStyle,
						css.When(
							func(t *rx.Track) bool { return !online(t) },
							css.Bg("var(--warning-border)"),
						),
						css.BindPercent("--sync-progress", syncSpring.Get),
					),
				),
			),
			h.Form(
				formStyle,
				h.Submit(func() { saveNote() }),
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
					h.T("Save Note"),
				),
			),
			h.Section(
				notesListStyle,
				h.TestID("notes-list"),
				anim.ForFLIP(notesList, noteFlipOpts, func(_ context.Context, item rx.Read[Note], _ rx.Read[int]) h.Node {
					return h.Article(
						cardStyle,
						h.H2(h.Text(func(t *rx.Track) string { return item.Get(t).Title })),
						h.P(mutedTextStyle, h.Text(func(t *rx.Track) string { return item.Get(t).Body })),
					)
				}),
			),
		),
	)
}
