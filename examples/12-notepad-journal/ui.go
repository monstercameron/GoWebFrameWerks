package notepad

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	uiFont = "'MS Sans Serif', 'Tahoma', 'Segoe UI', sans-serif"
	pgFont = "'Lucida Console', 'Consolas', 'Courier New', monospace"
)

// Classic Windows 95 bevel and surface styles composed once at package init.
var (
	win95WindowFrame = css.Style(
		css.Bg("#c0c0c0"),
		css.Color("#000000"),
		css.Border("2px solid"),
		css.BorderColor("#ffffff #000000 #000000 #ffffff"),
		css.Shadow("inset 1px 1px 0 #dfdfdf, inset -1px -1px 0 #808080, 2px 2px 0 rgba(0, 0, 0, 0.35)"),
		css.FontFamily(uiFont),
		css.BoxSizing("border-box"),
	)

	win95Raised = css.Style(
		css.Bg("#c0c0c0"),
		css.Border("2px solid"),
		css.BorderColor("#ffffff #808080 #808080 #ffffff"),
		css.Shadow("inset 1px 1px 0 #dfdfdf, inset -1px -1px 0 #000000"),
	)

	win95Sunken = css.Style(
		css.Border("2px solid"),
		css.BorderColor("#808080 #ffffff #ffffff #808080"),
		css.Shadow("inset 1px 1px 0 #000000, inset -1px -1px 0 #dfdfdf"),
	)

	win95StatusCell = css.Style(
		css.Border("1px solid"),
		css.BorderColor("#808080 #ffffff #ffffff #808080"),
		css.Bg("#c0c0c0"),
		css.Color("#000000"),
		css.PaddingX(css.Px(6)),
		css.PaddingY(css.Px(2)),
		css.FontSize(css.Px(11)),
		css.WhiteSpace("nowrap"),
	)

	win95Btn = css.Style(
		css.Bg("#c0c0c0"),
		css.Color("#000000"),
		css.Border("2px solid"),
		css.BorderColor("#ffffff #808080 #808080 #ffffff"),
		css.Shadow("inset -1px -1px 0 #000000"),
		css.FontFamily(uiFont),
		css.CursorPointer(),
		css.UserSelect("none"),
		css.Active(
			css.BorderColor("#808080 #ffffff #ffffff #808080"),
			css.Shadow("inset 1px 1px 0 #000000"),
		),
		css.FocusVisible(
			css.Outline("1px dotted #000000"),
		),
	)

	win95MenuTrigger = css.Style(
		css.Bg("transparent"),
		css.Color("#000000"),
		css.Border("1px solid transparent"),
		css.FontFamily(uiFont),
		css.FontSize(css.Px(12)),
		css.CursorPointer(),
		css.UserSelect("none"),
		css.Hover(
			css.BorderColor("#ffffff #808080 #808080 #ffffff"),
		),
		css.FocusVisible(
			css.Outline("1px dotted #000000"),
		),
	)

	win95MenuItem = css.Style(
		css.WidthFull(),
		css.Bg("transparent"),
		css.Color("#000000"),
		css.Border("none"),
		css.FontFamily(uiFont),
		css.FontSize(css.Px(12)),
		css.TextAlign("left"),
		css.CursorPointer(),
		css.UserSelect("none"),
		css.FocusVisible(
			css.Outline("1px dotted #ffffff"),
		),
	)

	win95ListRow = css.Style(
		css.WidthFull(),
		css.Bg("transparent"),
		css.Color("#000000"),
		css.Border("none"),
		css.FontFamily(uiFont),
		css.TextAlign("left"),
		css.CursorPointer(),
		css.Hover(
			css.Bg("#e5e5e5"),
		),
		css.FocusVisible(
			css.Outline("1px dotted #000000"),
		),
	)

	win95EditorTextarea = css.Style(
		css.WidthFull(),
		css.HeightFull(),
		css.Bg("#ffffff"),
		css.Color("#000000"),
		css.FontFamily(pgFont),
		css.FontSize(css.Var("--fs")),
		css.LineHeight("1.5"),
		css.Outline("none"),
		css.BoxSizing("border-box"),
		css.WhiteSpace("pre-wrap"),
		css.Overflow("auto"),
	)

	win95TitleInput = css.Style(
		css.WidthFull(),
		css.Bg("#ffffff"),
		css.Color("#000000"),
		css.FontFamily(uiFont),
		css.FontSize(css.Px(12)),
		css.Outline("none"),
		css.BoxSizing("border-box"),
	)

	win95Divider = css.Style(
		css.WidthFull(),
		css.Height(css.Px(2)),
		css.Bg("#ffffff"),
		css.Border("1px solid"),
		css.BorderColor("#808080 transparent transparent transparent"),
	)
)

// NewApp constructs a standalone runnable GoWebFrameWerks App hosting the
// Classic Windows 95 Notepad Journal on "/".
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		return Notepad(ctx)
	})
	return app.New(
		mux,
		app.WithBuildHash("ex12-notepad-v1"),
		app.WithGlobalCSS(
			css.Reset(
				css.BoxSizing("border-box"),
				css.Margin(css.Px(0)),
				css.Padding(css.Px(0)),
			),
		),
	)
}

// Notepad renders the full-viewport standalone Classic Windows 95 Notepad Journal,
// binding the browser tab title via head.BindTitle.
func Notepad(ctx context.Context) h.Node {
	return renderNotepad(ctx, false)
}

// Embedded renders the Classic Windows 95 Notepad Journal inside a self-contained
// rounded desktop frame suitable for embedding in documentation or the showcase site.
// Clicking the titlebar Maximize button toggles full-viewport overlay mode.
func Embedded(ctx context.Context) h.Node {
	return renderNotepad(ctx, true)
}

func renderNotepad(ctx context.Context, embedded bool) h.Node {
	j := newJournal(ctx)
	maximized := rx.New(false)

	has := func(t *rx.Track) bool { return j.ready.Get(t) && j.activeID.Get(t) != "" }
	noEntry := rx.Not(has)
	notReady := rx.Not(j.ready.Get)

	deleteTargetID := rx.New("")
	deleteTargetTitle := rx.New("")

	// Headless WAI-ARIA Dialogs (single-item composable helpers: d.Dialog(), d.Backdrop(), d.Title(), d.Desc()).
	deleteDlg := a11y.NewDialog(ctx, a11y.DialogOptions{
		CloseOnBackdrop: true,
		AnnounceTitle:   "Confirm delete entry",
		OnOpenChange: func(open bool) {
			if !open {
				deleteTargetID.Set("")
				deleteTargetTitle.Set("")
			}
		},
	})
	requestDelete := func() {
		if !j.ready.Peek() {
			return
		}
		id := j.activeID.Peek()
		if id == "" {
			return
		}
		deleteTargetID.Set(id)
		deleteTargetTitle.Set(displayTitle(j.title.Peek()))
		deleteDlg.Show()
	}
	aboutDlg := a11y.NewDialog(ctx, a11y.DialogOptions{
		CloseOnBackdrop: true,
		AnnounceTitle:   "About Classic Notepad Journal",
	})

	// Headless WAI-ARIA Menus coordinated by a11y.Menubar with automatic DOM focus,
	// Escape handling, and reactive DisabledFn.
	fileMenu := a11y.NewMenu(ctx, a11y.MenuOptions{
		Items: []a11y.MenuItem{
			{ID: "notepad-file-new", Label: "New Entry", DisabledFn: notReady, OnSelect: j.newEntry},
			{ID: "notepad-file-save", Label: "Save", DisabledFn: noEntry, OnSelect: j.saveActive},
			{ID: "notepad-file-delete", Label: "Delete...", DisabledFn: noEntry, OnSelect: requestDelete},
		},
	})
	formatMenu := a11y.NewMenu(ctx, a11y.MenuOptions{
		Items: []a11y.MenuItem{
			{ID: "notepad-format-wrap", Label: "Word Wrap", CheckedFn: j.wordWrap.Get, OnSelect: j.toggleWordWrap},
			{ID: "notepad-format-larger", Label: "Larger Text", OnSelect: j.largerText},
			{ID: "notepad-format-smaller", Label: "Smaller Text", OnSelect: j.smallerText},
			{ID: "notepad-format-reset", Label: "Reset Text Size", OnSelect: j.resetTextSize},
		},
	})
	viewMenu := a11y.NewMenu(ctx, a11y.MenuOptions{
		Items: []a11y.MenuItem{
			{ID: "notepad-view-status", Label: "Status Bar", CheckedFn: j.showStatus.Get, OnSelect: j.toggleStatusBar},
		},
	})
	helpMenu := a11y.NewMenu(ctx, a11y.MenuOptions{
		Items: []a11y.MenuItem{
			{ID: "notepad-help-about", Label: "About Journal", OnSelect: aboutDlg.Show},
		},
	})

	menubar := a11y.NewMenubar(ctx, a11y.MenubarOptions{
		Label: "Journal menu bar",
		Menus: []*a11y.Menu{fileMenu, formatMenu, viewMenu, helpMenu},
	})

	// O(1) reactive selection highlight across the entry list.
	sel := rx.NewSelector(ctx, j.activeID.Get)

	windowTitle := func(t *rx.Track) string {
		if !has(t) {
			return "Journal - Notepad"
		}
		prefix := ""
		if j.dirty.Get(t) {
			prefix = "*"
		}
		return prefix + displayTitle(j.title.Get(t)) + " - Journal"
	}

	outerDesktop := tw.Class("min-h-screen w-full bg-[#008080] flex items-center justify-center p-2 sm:p-4")
	windowBase := tw.Class("relative w-full max-w-[960px] h-[calc(100vh_-_32px)] max-h-[760px] flex flex-col overflow-hidden")

	if embedded {
		outerDesktop = tw.Class("min-h-[600px] w-full rounded-xl bg-[#008080] flex items-center justify-center p-3 sm:p-4")
		windowBase = tw.Class("relative w-full h-[560px] flex flex-col overflow-hidden")
	}

	return h.Div(
		outerDesktop,
		h.TestID("notepad-desktop"),
		h.WhenItem(!embedded, head.BindTitle(windowTitle)),
		// Document-level cross-platform Ctrl+S / Cmd+S save shortcut regardless of focus.
		h.Shortcut("Mod+S", j.saveNow),

		// Classic Windows 95 application window.
		h.Div(
			h.TestID("notepad-window"),
			win95WindowFrame,
			windowBase,
			tw.ClassWhen(maximized.Get, "fixed inset-0 z-50 w-screen h-screen max-w-none max-h-none"),

			// Titlebar with classic Win95 navy-to-blue gradient and caption buttons.
			h.Header(
				tw.Class("flex items-center justify-between gap-2 px-1.5 py-1 text-white shrink-0"),
				css.Bg("linear-gradient(90deg, #000080, #1084d0)"),
				css.UserSelect("none"),
				h.Div(
					tw.Class("flex items-center gap-1.5 min-w-0"),
					// Miniature Win95 notepad page glyph.
					h.Span(
						h.Aria("hidden", "true"),
						tw.Class("inline-flex flex-col justify-between w-[14px] h-[16px] bg-white shrink-0"),
						css.Border("1px solid #000000"),
						css.Padding(css.Px(1)),
						h.Span(tw.Class("block w-full h-[3px] bg-[#008080]")),
						h.Span(tw.Class("block w-full h-[1px] bg-[#808080]")),
						h.Span(tw.Class("block w-full h-[1px] bg-[#808080]")),
					),
					h.Span(
						h.TestID("window-title"),
						tw.Class("text-[12px] font-bold truncate"),
						h.BindText(windowTitle),
					),
				),
				h.Div(
					tw.Class("flex items-center gap-1 shrink-0"),
					h.Button(
						h.Type("button"),
						h.TestID("titlebar-about-btn"),
						h.Aria("label", "About Journal"),
						h.Attr("title", "About Journal"),
						win95Btn,
						tw.Class("w-[18px] h-[16px] flex items-center justify-center text-[11px] font-bold"),
						css.Padding(css.Px(0)),
						css.LineHeight("1"),
						h.Click(aboutDlg.Show),
						h.T("?"),
					),
					h.Button(
						h.Type("button"),
						h.TestID("titlebar-maximize-btn"),
						h.BindAttr("aria-label", func(t *rx.Track) string {
							if maximized.Get(t) {
								return "Restore window"
							}
							return "Maximize window"
						}),
						h.BindAttr("title", func(t *rx.Track) string {
							if maximized.Get(t) {
								return "Restore"
							}
							return "Maximize"
						}),
						win95Btn,
						tw.Class("w-[18px] h-[16px] flex items-center justify-center text-[11px] font-bold"),
						css.Padding(css.Px(0)),
						css.LineHeight("1"),
						h.Click(func() { maximized.Update(func(v bool) bool { return !v }) }),
						h.BindText(func(t *rx.Track) string {
							if maximized.Get(t) {
								return "❐"
							}
							return "□"
						}),
					),
				),
			),

			// Click-outside backdrop to dismiss any open dropdown menu.
			h.If(menubar.AnyOpen, func(_ context.Context) h.Node {
				return h.Div(
					h.Aria("hidden", "true"),
					tw.Class("fixed inset-0 z-30"),
					h.Click(menubar.CloseAll),
				)
			}),

			// Menubar strip (role="menubar" contains only menus; entry count sits outside).
			h.Div(
				tw.Class("relative z-40 flex items-center justify-between gap-2 px-1 py-0.5 bg-[#c0c0c0] shrink-0"),
				css.Border("1px solid"),
				css.BorderColor("transparent transparent #808080 transparent"),
				h.Div(
					menubar.Bar(),
					tw.Class("flex items-center gap-0.5"),
					// File menu
					menuDropdown(menubar, fileMenu, 0, "File", "menu-trigger-file",
						menuRow(fileMenu, 0, "New Entry", "", notReady, nil),
						menuRow(fileMenu, 1, "Save", "Ctrl+S", noEntry, nil),
						h.Hr(win95Divider, css.Margin(css.Px(2))),
						menuRow(fileMenu, 2, "Delete...", "", noEntry, nil),
					),
					// Format menu
					menuDropdown(menubar, formatMenu, 1, "Format", "menu-trigger-format",
						menuRow(formatMenu, 0, "Word Wrap", "", nil, j.wordWrap.Get),
						h.Hr(win95Divider, css.Margin(css.Px(2))),
						menuRow(formatMenu, 1, "Larger Text", "", nil, nil),
						menuRow(formatMenu, 2, "Smaller Text", "", nil, nil),
						menuRow(formatMenu, 3, "Reset Text Size", "", nil, nil),
					),
					// View menu
					menuDropdown(menubar, viewMenu, 2, "View", "menu-trigger-view",
						menuRow(viewMenu, 0, "Status Bar", "", nil, j.showStatus.Get),
					),
					// Help menu
					menuDropdown(menubar, helpMenu, 3, "Help", "menu-trigger-help",
						menuRow(helpMenu, 0, "About Journal", "", nil, nil),
					),
				),
				h.Span(
					h.TestID("entry-count"),
					tw.Class("text-[11px] px-2 py-0.5 shrink-0"),
					css.Color("#404040"),
					css.UserSelect("none"),
					h.BindText(func(t *rx.Track) string {
						n := j.notes.Len(t)
						if n == 1 {
							return "1 entry"
						}
						return strconv.Itoa(n) + " entries"
					}),
				),
			),

			// Main split workspace: entry sidebar + title/editor pane.
			h.Main(
				tw.Class("flex-1 min-h-0 grid grid-cols-1 md:grid-cols-[230px_minmax(0,1fr)] gap-1.5 p-1.5 bg-[#c0c0c0] overflow-hidden"),

				// Entry List Sidebar.
				h.Aside(
					tw.Class("flex flex-col gap-1 min-h-0 overflow-hidden"),
					h.Div(
						tw.Class("flex items-center justify-between gap-1 shrink-0"),
						h.Span(
							tw.Class("text-[11px] font-bold"),
							css.Color("#000000"),
							css.UserSelect("none"),
							h.T("Entries"),
						),
						h.Button(
							h.Type("button"),
							h.TestID("sidebar-new-btn"),
							h.BindBoolAttr("disabled", notReady),
							win95Btn,
							tw.Class("px-2 py-0.5 text-[11px]"),
							h.Click(j.newEntry),
							h.T("+ New"),
						),
					),
					h.Nav(
						h.Aria("label", "Journal entries"),
						h.TestID("entry-list"),
						win95Sunken,
						tw.Class("flex-1 min-h-[110px] bg-white overflow-y-auto p-0.5"),
						h.IfElse(
							func(t *rx.Track) bool { return j.notes.Len(t) > 0 },
							func(_ context.Context) h.Node {
								return h.Ul(
									css.RawDecl("list-style", "none"),
									css.Margin(css.Px(0)),
									css.Padding(css.Px(0)),
									tw.Class("flex flex-col"),
									h.For(j.notes, func(_ context.Context, item rx.Read[Note], _ rx.Read[int]) h.Node {
										id := item.Peek().ID
										isSel := func(t *rx.Track) bool { return sel.Is(t, id) }
										return h.Li(
											h.Button(
												h.Type("button"),
												h.TestID("entry-item-"+id),
												h.BindAttr("aria-current", func(t *rx.Track) string {
													if isSel(t) {
														return "true"
													}
													return ""
												}),
												win95ListRow,
												tw.Class("flex flex-col gap-0.5 px-2 py-1.5"),
												css.When(isSel, css.Bg("#000080"), css.Color("#ffffff")),
												h.Click(func() { j.openNote(id) }),
												h.Span(
													tw.Class("text-[12px] font-bold truncate w-full"),
													h.BindText(func(t *rx.Track) string {
														return displayTitle(item.Get(t).Title)
													}),
												),
												h.Span(
													tw.Class("text-[10px] truncate w-full"),
													css.Color("#606060"),
													css.When(isSel, css.Color("#d0e4ff")),
													h.BindText(func(t *rx.Track) string {
														return formatTimestamp(item.Get(t).UpdatedAt)
													}),
												),
											),
										)
									}),
								)
							},
							func(_ context.Context) h.Node {
								return h.Div(
									tw.Class("p-3 text-[11px]"),
									css.Color("#808080"),
									h.T("No entries yet."),
								)
							},
						),
					),
				),

				// Right Editor Pane or Empty State.
				h.Section(
					tw.Class("flex flex-col gap-1.5 min-h-0 min-w-0 overflow-hidden"),
					h.IfElse(
						has,
						func(_ context.Context) h.Node {
							return h.Fragment(
								h.Div(
									tw.Class("flex items-center gap-1.5 shrink-0"),
									h.Label(
										h.HtmlFor("notepad-title-input"),
										tw.Class("text-[12px] shrink-0"),
										css.Color("#000000"),
										css.UserSelect("none"),
										h.T("Title:"),
									),
									h.Input(
										h.ID("notepad-title-input"),
										h.TestID("note-title"),
										h.Type("text"),
										h.Ref(j.titleRef),
										h.Placeholder("Untitled entry"),
										win95Sunken,
										win95TitleInput,
										tw.Class("flex-1 px-2 py-1"),
										h.BindValue(j.title),
										h.OnInput(func(e h.Event) { j.editTitle(e.Value()) }),
									),
								),
								h.Div(
									win95Sunken,
									tw.Class("flex-1 min-h-0 bg-white overflow-hidden"),
									h.Textarea(
										h.ID("notepad-body-textarea"),
										h.TestID("note-body"),
										h.Aria("label", "Journal entry text"),
										h.Placeholder("Start typing your journal entry... (Ctrl/Cmd+S to save)"),
										win95EditorTextarea,
										tw.Class("p-2.5"),
										css.Border("none"),
										css.BindPx("--fs", func(t *rx.Track) float64 {
											return float64(j.fontSize.Get(t))
										}),
										h.BindAttr("wrap", func(t *rx.Track) string {
											if j.wordWrap.Get(t) {
												return "soft"
											}
											return "off"
										}),
										css.When(rx.Not(j.wordWrap.Get), css.WhiteSpace("pre")),
										h.BindValue(j.body),
										h.OnInput(func(e h.Event) { j.editBody(e.Value()) }),
									),
								),
							)
						},
						func(_ context.Context) h.Node {
							return h.Div(
								h.TestID("empty-state"),
								win95Sunken,
								tw.Class("flex-1 flex flex-col items-center justify-center gap-3 bg-white p-6 text-center"),
								h.P(
									tw.Class("text-[13px]"),
									css.Color("#404040"),
									css.Margin(css.Px(0)),
									h.T("No entry open."),
								),
								h.Button(
									h.Type("button"),
									h.TestID("empty-new-btn"),
									h.BindBoolAttr("disabled", notReady),
									win95Btn,
									tw.Class("px-4 py-1.5 text-[12px]"),
									h.Click(j.newEntry),
									h.T("New Entry"),
								),
							)
						},
					),
				),
			),

			// Status Bar (toggleable via View -> Status Bar).
			h.If(j.showStatus.Get, func(_ context.Context) h.Node {
				return h.Footer(
					h.TestID("status-bar"),
					tw.Class("flex flex-wrap items-center gap-1 px-1.5 py-1 bg-[#c0c0c0] shrink-0"),
					css.Border("1px solid"),
					css.BorderColor("#808080 transparent transparent transparent"),
					h.Span(
						h.TestID("status-text"),
						h.Aria("live", "polite"),
						win95StatusCell,
						tw.Class("flex-1 min-w-[120px] truncate"),
						h.BindText(j.status.Get),
					),
					h.Span(
						h.TestID("status-created"),
						win95StatusCell,
						h.BindText(j.activeCreatedText),
					),
					h.Span(
						h.TestID("status-words"),
						win95StatusCell,
						h.BindText(func(t *rx.Track) string {
							n := len(strings.Fields(j.body.Get(t)))
							if n == 1 {
								return "1 word"
							}
							return strconv.Itoa(n) + " words"
						}),
					),
					h.Span(
						h.TestID("status-chars"),
						win95StatusCell,
						h.BindText(func(t *rx.Track) string {
							n := utf8.RuneCountInString(j.body.Get(t))
							if n == 1 {
								return "1 char"
							}
							return strconv.Itoa(n) + " chars"
						}),
					),
					h.Span(
						h.TestID("status-storage"),
						win95StatusCell,
						h.BindText(j.storageMode.Get),
					),
				)
			}),
		),

		// Delete Confirmation Dialog (headless a11y.Dialog with single-item helpers).
		h.If(deleteDlg.Open().Get, func(_ context.Context) h.Node {
			return h.Div(
				deleteDlg.Backdrop(),
				tw.Class("fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/35"),
				h.Div(
					deleteDlg.Dialog(),
					h.TestID("delete-dialog"),
					win95WindowFrame,
					tw.Class("w-full max-w-[360px] p-1"),
					h.Div(
						tw.Class("flex items-center justify-between px-2 py-1 text-white text-[12px] font-bold"),
						css.Bg("linear-gradient(90deg, #000080, #1084d0)"),
						css.UserSelect("none"),
						h.Span(deleteDlg.Title(), h.T("Confirm Delete")),
						h.Button(
							h.Type("button"),
							h.Aria("label", "Close dialog"),
							win95Btn,
							tw.Class("w-[18px] h-[16px] flex items-center justify-center text-[11px] font-bold"),
							css.Padding(css.Px(0)),
							css.LineHeight("1"),
							h.Click(deleteDlg.Close),
							h.T("×"),
						),
					),
					h.Div(
						tw.Class("p-4 flex flex-col gap-4 text-[12px]"),
						h.P(
							deleteDlg.Desc(),
							css.Margin(css.Px(0)),
							h.T("Permanently delete "),
							h.Strong(
								h.TestID("delete-target-title"),
								h.BindText(func(t *rx.Track) string {
									return displayTitle(deleteTargetTitle.Get(t))
								}),
							),
							h.T("? This cannot be undone."),
						),
						h.Div(
							tw.Class("flex justify-end gap-2"),
							h.Button(
								h.Type("button"),
								h.TestID("confirm-delete-btn"),
								win95Btn,
								tw.Class("px-4 py-1 text-[12px]"),
								h.Click(func() {
									targetID := deleteTargetID.Peek()
									deleteDlg.Close()
									if targetID != "" {
										j.deleteByID(targetID)
									}
								}),
								h.T("Delete"),
							),
							h.Button(
								h.Type("button"),
								h.TestID("cancel-delete-btn"),
								win95Btn,
								tw.Class("px-4 py-1 text-[12px]"),
								h.Click(deleteDlg.Close),
								h.T("Cancel"),
							),
						),
					),
				),
			)
		}),

		// About Journal Dialog (headless a11y.Dialog with single-item helpers).
		h.If(aboutDlg.Open().Get, func(_ context.Context) h.Node {
			return h.Div(
				aboutDlg.Backdrop(),
				tw.Class("fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/35"),
				h.Div(
					aboutDlg.Dialog(),
					h.TestID("about-dialog"),
					win95WindowFrame,
					tw.Class("w-full max-w-[380px] p-1"),
					h.Div(
						tw.Class("flex items-center justify-between px-2 py-1 text-white text-[12px] font-bold"),
						css.Bg("linear-gradient(90deg, #000080, #1084d0)"),
						css.UserSelect("none"),
						h.Span(aboutDlg.Title(), h.T("About Classic Notepad Journal")),
						h.Button(
							h.Type("button"),
							h.Aria("label", "Close dialog"),
							win95Btn,
							tw.Class("w-[18px] h-[16px] flex items-center justify-center text-[11px] font-bold"),
							css.Padding(css.Px(0)),
							css.LineHeight("1"),
							h.Click(aboutDlg.Close),
							h.T("×"),
						),
					),
					h.Div(
						tw.Class("p-4 flex flex-col gap-3 text-[12px]"),
						h.P(
							css.Margin(css.Px(0)),
							h.Strong(h.T("Classic Notepad Journal")),
						),
						h.P(
							aboutDlg.Desc(),
							css.Margin(css.Px(0)),
							h.T("Local-first Go + WebAssembly journal built with GoWebFrameWerks: IndexedDB with automatic in-memory fallback, crash-safe storage.Draft recovery, serialized WriteQueue, BroadcastChannel multi-tab sync, WAI-ARIA Menubar & Dialogs, and Ctrl/Cmd+S shortcut."),
						),
						h.Div(
							win95Sunken,
							tw.Class("bg-white px-2.5 py-2 text-[11px] flex flex-col gap-1"),
							h.Div(
								h.T("Storage mode: "),
								h.Strong(h.BindText(j.storageMode.Get)),
							),
							h.Div(
								h.T("Text size: "),
								h.Strong(h.BindText(func(t *rx.Track) string {
									return strconv.Itoa(j.fontSize.Get(t)) + "px"
								})),
							),
						),
						h.Div(
							tw.Class("flex justify-end"),
							h.Button(
								h.Type("button"),
								h.TestID("about-ok-btn"),
								win95Btn,
								tw.Class("px-5 py-1 text-[12px]"),
								h.Click(aboutDlg.Close),
								h.T("OK"),
							),
						),
					),
				),
			)
		}),
	)
}

func menuDropdown(mb *a11y.Menubar, menu *a11y.Menu, idx int, label, testID string, items ...h.Item) h.Node {
	menuChildren := make([]h.Item, 0, len(items)+3)
	menuChildren = append(menuChildren,
		menu.Menu(),
		win95Raised,
		tw.Class("absolute left-0 top-full z-40 min-w-[185px] p-0.5 flex flex-col"),
	)
	menuChildren = append(menuChildren, items...)

	return h.Div(
		tw.Class("relative"),
		h.Button(
			h.Type("button"),
			h.TestID(testID),
			menu.Trigger(),
			mb.TriggerWrap(idx),
			win95MenuTrigger,
			tw.Class("px-2 py-0.5"),
			css.When(menu.Open().Get, css.Bg("#000080"), css.Color("#ffffff"), css.BorderColor("#000080")),
			h.T(label),
		),
		h.If(menu.Open().Get, func(_ context.Context) h.Node {
			return h.Div(menuChildren...)
		}),
	)
}

func menuRow(menu *a11y.Menu, idx int, label, shortcut string, disabledFn rx.Getter[bool], checkedFn rx.Getter[bool]) h.Node {
	isActive := func(t *rx.Track) bool {
		if menu.ActiveIndex().Get(t) != idx {
			return false
		}
		if disabledFn != nil && disabledFn(t) {
			return false
		}
		return true
	}

	return h.Button(
		h.Type("button"),
		menu.Item(idx),
		h.Aria("label", label),
		h.WhenItem(shortcut != "", h.Aria("keyshortcuts", shortcut)),
		win95MenuItem,
		tw.Class("flex items-center justify-between gap-4 px-2 py-1"),
		css.When(isActive, css.Bg("#000080"), css.Color("#ffffff")),
		h.WhenItem(disabledFn != nil, css.When(disabledFn, css.Color("#808080"), css.CursorNotAllowed())),
		h.Span(
			tw.Class("flex items-center gap-1.5"),
			h.Span(
				h.Aria("hidden", "true"),
				tw.Class("inline-block w-[12px] text-center"),
				h.WhenItem(checkedFn != nil, h.BindText(func(t *rx.Track) string {
					if checkedFn(t) {
						return "✓"
					}
					return ""
				})),
			),
			h.Span(h.T(label)),
		),
		h.WhenItem(shortcut != "", h.Span(
			h.Aria("hidden", "true"),
			tw.Class("text-[11px]"),
			css.Color("#606060"),
			css.When(isActive, css.Color("#ffffff")),
			h.T(shortcut),
		)),
	)
}
