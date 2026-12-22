//go:build !js || !wasm

package agenteval_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/validate"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

// ============================================================================
// Portable Reference Solutions (Extracted for Native/Wasm Compile & fw vet)
// ============================================================================

var evalBtnStyle = css.Style(
	css.PaddingX(css.Rem(0.75)),
	css.PaddingY(css.Rem(0.4)),
	css.Radius(css.Px(6)),
	css.CursorPointer(),
)

// --- E01: Counter with derived doubled memo & reset ---

func refE01CounterDerived(ctx context.Context) h.Node {
	count := rx.New(0)
	doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
		return count.Get(t) * 2
	})
	isPositive := func(t *rx.Track) bool {
		return count.Get(t) > 0
	}

	return h.Main(
		h.H1(h.T("Counter")),
		h.P(
			h.T("Count: "),
			h.Span(h.TestID("count"), h.TextInt(count.Get)),
			h.T(" | Doubled: "),
			h.Span(h.TestID("doubled"), h.TextInt(doubled.Get)),
		),
		h.Button(
			h.TestID("inc-btn"),
			evalBtnStyle,
			css.When(isPositive, css.Bg("#2563eb"), css.Color("#ffffff")),
			h.Type("button"),
			h.Click(func() { count.Update(func(n int) int { return n + 1 }) }),
			h.T("+1"),
		),
		h.Button(
			h.TestID("reset-btn"),
			evalBtnStyle,
			h.Type("button"),
			h.BindBoolAttr("disabled", func(t *rx.Track) bool { return count.Get(t) == 0 }),
			h.Click(func() { count.Set(0) }),
			h.T("Reset"),
		),
	)
}

// --- E02: Filterable keyed todo list with rx.KeyedList + rx.Selector ---

type e02Todo struct {
	ID    int
	Title string
	Done  bool
}

func refE02FilterableKeyedTodos(ctx context.Context) h.Node {
	list := rx.NewKeyedList([]e02Todo{
		{ID: 1, Title: "Write tests", Done: false},
		{ID: 2, Title: "Run fw vet", Done: true},
	}, func(it e02Todo) int { return it.ID })
	filter := rx.New("all")
	filterSel := rx.NewSelector(ctx, filter.Get)
	draft := rx.New("")
	nextID := rx.New(3)

	remaining := rx.NewMemo(ctx, func(t *rx.Track) int {
		_ = list.ContentVersion(t)
		n := 0
		for i := 0; i < list.PeekLen(); i++ {
			if it, ok := list.At(rx.Untracked(), i); ok && !it.Done {
				n++
			}
		}
		return n
	})

	visible := rx.NewDerivedList(ctx, list, rx.DerivedListOptions[e02Todo]{
		Deps: func(t *rx.Track) { _ = filter.Get(t) },
		Filter: func(it e02Todo) bool {
			switch filter.Peek() {
			case "active":
				return !it.Done
			case "done":
				return it.Done
			default:
				return true
			}
		},
	})

	filterBtn := func(key, label string) h.Node {
		return h.Button(
			h.TestID("filter-"+key),
			h.Type("button"),
			evalBtnStyle,
			css.When(func(t *rx.Track) bool { return filterSel.IsSelected(t, key) }, css.Bg("#0f172a"), css.Color("#ffffff")),
			h.BindAttr("aria-pressed", func(t *rx.Track) string {
				if filterSel.IsSelected(t, key) {
					return "true"
				}
				return "false"
			}),
			h.Click(func() { filter.Set(key) }),
			h.T(label),
		)
	}

	return h.Section(
		h.Form(
			h.TestID("todo-form"),
			h.Submit(func() {
				title := strings.TrimSpace(draft.Peek())
				if title == "" {
					return
				}
				id := nextID.Peek()
				nextID.Set(id + 1)
				list.Append(e02Todo{ID: id, Title: title, Done: false})
				draft.Set("")
			}),
			h.Input(h.TestID("todo-input"), h.Type("text"), h.Aria("label", "New todo"), h.BindValue(draft)),
			h.Button(h.TestID("todo-add"), h.Type("submit"), h.T("Add")),
		),
		h.Div(
			filterBtn("all", "All"),
			filterBtn("active", "Active"),
			filterBtn("done", "Done"),
		),
		h.P(h.T("Remaining: "), h.Span(h.TestID("remaining"), h.TextInt(remaining.Get))),
		h.Ul(
			h.For(visible, func(_ context.Context, item rx.Read[e02Todo], _ rx.Read[int]) h.Node {
				id := item.Peek().ID
				idStr := strconv.Itoa(id)
				return h.Li(
					h.TestID("todo-row-"+idStr),
					h.Button(
						h.TestID("toggle-"+idStr),
						h.Type("button"),
						h.Click(func() {
							list.UpdateKey(id, func(cur *e02Todo) { cur.Done = !cur.Done })
						}),
						h.Text(func(t *rx.Track) string {
							if item.Get(t).Done {
								return "[x]"
							}
							return "[ ]"
						}),
					),
					h.Span(
						h.TestID("title-"+idStr),
						h.Text(func(t *rx.Track) string { return item.Get(t).Title }),
					),
					h.Button(
						h.TestID("delete-"+idStr),
						h.Type("button"),
						h.Click(func() { list.RemoveKey(id) }),
						h.T("Delete"),
					),
				)
			}),
		),
	)
}

// --- E03: Two-way bound form with rx.Store, rx.Field, h.BindValue, validate.Form ---

type e03Profile struct {
	Name  string
	Email string
}

var (
	e03NameLens = rx.NewLens(
		func(p e03Profile) string { return p.Name },
		func(p *e03Profile, v string) { p.Name = v },
	)
	e03EmailLens = rx.NewLens(
		func(p e03Profile) string { return p.Email },
		func(p *e03Profile, v string) { p.Email = v },
	)
	e03Schema = validate.NewSchema(
		validate.Field("name", func(p e03Profile) string { return p.Name },
			validate.Required("Name is required"),
			validate.MinLen(2, "Name must be at least 2 characters"),
		),
		validate.Field("email", func(p e03Profile) string { return p.Email },
			validate.Required("Email is required"),
			validate.Email("Enter a valid email"),
		),
	)
)

func refE03StoreForm(ctx context.Context) h.Node {
	store := rx.NewStore(e03Profile{})
	nameField := rx.FieldScoped(ctx, store, e03NameLens)
	emailField := rx.FieldScoped(ctx, store, e03EmailLens)
	form := validate.NewForm(ctx, store.Peek(), e03Schema)
	status := rx.New("idle")

	nameInit := false
	rx.WatchSync(ctx, func(t *rx.Track) {
		v := nameField.Get(t)
		if !nameInit {
			nameInit = true
			return
		}
		form.SetField("name", v)
	})
	emailInit := false
	rx.WatchSync(ctx, func(t *rx.Track) {
		v := emailField.Get(t)
		if !emailInit {
			emailInit = true
			return
		}
		form.SetField("email", v)
	})

	return h.Form(
		h.TestID("profile-form"),
		// The app validates on its own: without novalidate the browser would block the
		// submit for an invalid email before the handler runs.
		h.Attr("novalidate", "novalidate"),
		h.Submit(func() {
			cur := store.Peek()
			form.SetField("name", cur.Name)
			form.SetField("email", cur.Email)
			if !form.Validate() {
				status.Set("invalid")
				return
			}
			status.Set("saved:" + cur.Name + "<" + cur.Email + ">")
		}),
		h.Label(h.Attr("for", "e03-name"), h.T("Name")),
		h.Input(
			h.ID("e03-name"),
			h.TestID("name-input"),
			h.Type("text"),
			h.BindValue(nameField),
		),
		h.P(h.TestID("name-error"), h.Text(rx.At(form.FieldError, "name"))),
		h.Label(h.Attr("for", "e03-email"), h.T("Email")),
		h.Input(
			h.ID("e03-email"),
			h.TestID("email-input"),
			h.Type("email"),
			h.BindValue(emailField),
		),
		h.P(h.TestID("email-error"), h.Text(rx.At(form.FieldError, "email"))),
		h.Button(h.TestID("submit-btn"), h.Type("submit"), h.T("Save Profile")),
		h.P(h.TestID("form-status"), h.Role("status"), h.Text(status.Get)),
	)
}

// --- E04: Accessible modal dialog with a11y.Dialog, InitialFocus, Escape handling ---

func refE04AccessibleDialog(ctx context.Context) h.Node {
	cancelRef := &h.ElRef{}
	confirmed := rx.New(false)
	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{
		CloseOnBackdrop: true,
		InitialFocus:    cancelRef,
		AnnounceTitle:   "Confirm removal",
	})

	return h.Div(
		h.Button(
			h.ID("e04-open-btn"),
			h.TestID("open-dialog"),
			h.Type("button"),
			dlg.Trigger(),
			h.T("Open Modal"),
		),
		h.Span(
			h.TestID("confirm-state"),
			h.Text(func(t *rx.Track) string {
				if confirmed.Get(t) {
					return "confirmed"
				}
				return "pending"
			}),
		),
		h.If(dlg.IsOpen, func(_ context.Context) h.Node {
			return h.Div(
				h.TestID("dialog-backdrop"),
				dlg.Backdrop(),
				h.Div(
					h.TestID("dialog-surface"),
					dlg.Dialog(),
					h.H2(dlg.Title(), h.T("Confirm removal")),
					h.P(dlg.Desc(), h.T("This action cannot be undone.")),
					h.Button(
						h.ID("e04-cancel-btn"),
						h.TestID("cancel-btn"),
						h.Ref(cancelRef),
						h.Type("button"),
						h.Click(dlg.Close),
						h.T("Cancel"),
					),
					h.Button(
						h.ID("e04-confirm-btn"),
						h.TestID("confirm-btn"),
						h.Type("button"),
						h.Click(func() {
							confirmed.Set(true)
							dlg.Close()
						}),
						h.T("Confirm"),
					),
				),
			)
		}),
	)
}

// --- E05: Dropdown menu with a11y.Menu, reactive DisabledFn, h.Group ---

func refE05DropdownMenu(ctx context.Context) h.Node {
	canPublish := rx.New(false)
	lastAction := rx.New("none")

	menu := a11y.NewMenu(ctx, a11y.MenuOptions{
		Items: []a11y.MenuItem{
			{
				ID:    "edit",
				Label: "Edit",
				OnSelect: func() {
					lastAction.Set("edit")
				},
			},
			{
				ID:    "publish",
				Label: "Publish",
				DisabledFn: func(t *rx.Track) bool {
					return !canPublish.Get(t)
				},
				OnSelect: func() {
					lastAction.Set("publish")
				},
			},
			{
				ID:    "archive",
				Label: "Archive",
				OnSelect: func() {
					lastAction.Set("archive")
				},
			},
		},
	})

	menuSurface := h.Group(
		tw.Class("flex flex-col gap-1 p-1 rounded border"),
		css.Shadow("0 4px 12px rgba(0, 0, 0, 0.12)"),
	)
	menuItemGroup := h.Group(
		tw.Class("px-3 py-1 text-left rounded cursor-pointer"),
	)

	return h.Div(
		h.Button(
			h.TestID("toggle-publish"),
			h.Type("button"),
			h.Click(func() { canPublish.Update(func(v bool) bool { return !v }) }),
			h.T("Toggle Publish"),
		),
		h.Button(
			h.TestID("menu-trigger"),
			h.Type("button"),
			menu.Trigger(),
			h.T("Actions"),
		),
		h.Span(h.TestID("menu-action"), h.Text(lastAction.Get)),
		h.If(menu.IsOpen, func(_ context.Context) h.Node {
			return h.Div(
				h.TestID("menu-popup"),
				menu.Menu(),
				menuSurface,
				h.Button(h.TestID("menu-item-0"), h.Type("button"), menu.Item(0), menuItemGroup, h.T("Edit")),
				h.Button(h.TestID("menu-item-1"), h.Type("button"), menu.Item(1), menuItemGroup, h.T("Publish")),
				h.Button(h.TestID("menu-item-2"), h.Type("button"), menu.Item(2), menuItemGroup, h.T("Archive")),
			)
		}),
	)
}

// --- E06: Keyboard shortcut + undo/redo editor (h.Shortcut("Mod+Z"), rx.History) ---

func refE06UndoEditor(ctx context.Context) h.Node {
	hist := rx.NewHistoryEqual(ctx, "", func(a, b string) bool { return a == b }, rx.WithMaxHistory(50))

	return h.Div(
		h.Shortcut("Mod+Z", func(_ h.Event) { _ = hist.Undo() }),
		h.Shortcut("Mod+Shift+Z", func(_ h.Event) { _ = hist.Redo() }),
		h.Textarea(
			h.TestID("editor-input"),
			h.Aria("label", "Document editor"),
			h.BindAttr("value", hist.Get),
			h.OnInput(func(e h.Event) { hist.Push(e.Value()) }),
		),
		h.Div(
			h.Button(
				h.TestID("undo-btn"),
				h.Type("button"),
				h.DisabledIf(rx.Not(hist.CanUndo)),
				h.Click(func() { _ = hist.Undo() }),
				h.T("Undo"),
			),
			h.Button(
				h.TestID("redo-btn"),
				h.Type("button"),
				h.DisabledIf(rx.Not(hist.CanRedo)),
				h.Click(func() { _ = hist.Redo() }),
				h.T("Redo"),
			),
		),
		h.P(h.TestID("editor-preview"), h.Text(hist.Get)),
	)
}

// --- E07: Typed route + query params (router.TypedRoute, router.QueryInt) ---

type e07CatalogParams struct {
	Category string
}

func makeE07CatalogRoute() router.TypedRoute[e07CatalogParams] {
	return router.NewTypedRoute(
		"/catalog/{category}",
		func(p e07CatalogParams) string {
			return "/catalog/" + p.Category
		},
		func(params router.Params) (e07CatalogParams, error) {
			cat := strings.TrimSpace(params.Get("category"))
			if cat == "" {
				return e07CatalogParams{}, errors.New("missing category")
			}
			return e07CatalogParams{Category: cat}, nil
		},
	)
}

func buildE07Mux() (*router.Mux, router.TypedRoute[e07CatalogParams]) {
	catalogRoute := makeE07CatalogRoute()
	mux := router.New()
	catalogRoute.Handle(mux, func(ctx context.Context, p e07CatalogParams) h.Node {
		page := router.QueryInt(ctx, "page", 1)
		limit := router.QueryInt(ctx, "limit", 20)
		return h.Main(
			h.H1(h.TestID("route-category"), h.T(p.Category)),
			h.P(h.T("Page: "), h.Span(h.TestID("query-page"), h.TextInt(page))),
			h.P(h.T("Limit: "), h.Span(h.TestID("query-limit"), h.TextInt(limit))),
			catalogRoute.Link(e07CatalogParams{Category: "books"}, h.TestID("books-link"), h.T("Browse Books")),
		)
	})
	return mux, catalogRoute
}

// --- E08: Offline draft + autosave (storage.Draft, rx.AutoSave) ---

func refE08DraftComposer(ctx context.Context, onSubmit func(string)) h.Node {
	draft := storage.NewDraft[string](ctx, "eval:note:draft", nil, nil)
	body := rx.New("")
	if recovered, ok := draft.Load(); ok {
		body.Set(recovered)
	}

	auto := rx.AutoSave(ctx, body.Get, 15*time.Millisecond, func(_ context.Context, val string) error {
		draft.Save(val)
		return nil
	})

	app.OnBeforeUnload(ctx, func() {
		auto.Flush()
	})

	return h.Form(
		h.TestID("draft-form"),
		h.Submit(func() {
			text := strings.TrimSpace(body.Peek())
			if text == "" {
				return
			}
			if onSubmit != nil {
				onSubmit(text)
			}
			draft.Clear()
			body.Set("")
			auto.ResetBaseline("")
		}),
		h.Textarea(h.TestID("draft-input"), h.Aria("label", "Draft body"), h.BindValue(body)),
		h.P(h.TestID("autosave-status"), h.Text(func(t *rx.Track) string {
			return auto.Status(t).String()
		})),
		h.P(h.TestID("has-draft"), h.Text(func(t *rx.Track) string {
			if draft.HasDraft(t) {
				return "yes"
			}
			return "no"
		})),
		h.Button(
			h.TestID("save-now-btn"),
			h.Type("button"),
			h.Click(func() {
				app.Go(ctx, func(context.Context) {
					auto.SaveNow()
				})
			}),
			h.T("Save Now"),
		),
		h.Button(h.TestID("submit-draft-btn"), h.Type("submit"), h.T("Publish")),
	)
}

// --- E09: Optimistic RPC mutation with rollback (rpc.UseOptimistic) ---

type e09Task struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

func refE09OptimisticTasks(ctx context.Context, toggleAction *rpc.ActionDef[e09Task, e09Task]) h.Node {
	tasks := rx.NewKeyedList([]e09Task{
		{ID: "t1", Title: "Deploy release", Done: false},
	}, func(it e09Task) string { return it.ID })
	errMsg := rx.New("")

	opt := rpc.UseOptimistic(toggleAction, rpc.OptimisticConfig[e09Task, e09Task]{
		Apply: func(next e09Task) func() {
			prev, ok := tasks.Peek(next.ID)
			tasks.UpdateKey(next.ID, func(row *e09Task) { row.Done = next.Done })
			return func() {
				if ok {
					tasks.UpdateKey(prev.ID, func(row *e09Task) { *row = prev })
				}
			}
		},
		OnSuccess: func(_ e09Task, saved e09Task) {
			tasks.UpdateKey(saved.ID, func(row *e09Task) { *row = saved })
			errMsg.Set("")
		},
		OnError: func(_ e09Task, err error) {
			errMsg.Set("Failed: " + err.Error())
		},
	})
	act := opt.Bind(ctx)

	return h.Section(
		h.P(h.TestID("opt-error"), h.Role("status"), h.Text(errMsg.Get)),
		h.Ul(
			h.For(tasks, func(_ context.Context, item rx.Read[e09Task], _ rx.Read[int]) h.Node {
				id := item.Peek().ID
				return h.Li(
					h.Button(
						h.TestID("opt-toggle-"+id),
						h.Type("button"),
						h.Click(func() {
							cur := item.Peek()
							cur.Done = !cur.Done
							act.Submit(cur)
						}),
						h.Text(func(t *rx.Track) string {
							row := item.Get(t)
							if row.Done {
								return "[done] " + row.Title
							}
							return "[open] " + row.Title
						}),
					),
				)
			}),
		),
	)
}

// --- E10: Portable multi-tab / blocked-storage resilient component ---

func refE10WorkspacePrefs(ctx context.Context) h.Node {
	theme := storage.LocalSignal(ctx, "eval:workspace:theme", "light")
	localNote := rx.New("tab-only")

	idbState := rx.New("ready")
	_, degraded, err := idb.OpenWithFallback(ctx, "eval-workspace", idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: "notes"})
				},
			},
		},
	})
	if err != nil {
		idbState.Set("error")
	} else if degraded {
		idbState.Set("memory-fallback")
	}

	return h.Section(
		h.P(h.TestID("theme-val"), h.Text(theme.Get)),
		h.P(h.TestID("tab-note"), h.Text(localNote.Get)),
		h.P(h.TestID("idb-mode"), h.Text(idbState.Get)),
		h.P(h.TestID("storage-err"), h.Text(func(t *rx.Track) string {
			if stErr := theme.Err(t); stErr != nil {
				return stErr.Error()
			}
			return "ok"
		})),
		h.Button(
			h.TestID("set-dark"),
			h.Type("button"),
			h.Click(func() { theme.Set("dark") }),
			h.T("Dark Theme"),
		),
		h.Button(
			h.TestID("set-tab-note"),
			h.Type("button"),
			h.Click(func() { localNote.Set("edited-in-tab") }),
			h.T("Edit Tab Note"),
		),
	)
}

// === BENCHMARK TESTS & HARNESS ===

func inspectHTMLTags(htmlStr string, fn func(tag string)) {
	i := 0
	n := len(htmlStr)
	for i < n {
		lt := strings.IndexByte(htmlStr[i:], '<')
		if lt < 0 {
			return
		}
		start := i + lt
		if strings.HasPrefix(htmlStr[start:], "<!--") {
			end := strings.Index(htmlStr[start+4:], "-->")
			if end < 0 {
				return
			}
			i = start + 4 + end + 3
			continue
		}
		var quote byte
		end := -1
		for j := start + 1; j < n; j++ {
			c := htmlStr[j]
			if quote != 0 {
				if c == quote {
					quote = 0
				}
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				continue
			}
			if c == '>' {
				end = j
				break
			}
		}
		if end < 0 {
			fn(htmlStr[start:])
			return
		}
		fn(htmlStr[start : end+1])
		i = end + 1
	}
}

func isTagAttrSep(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '/' || c == '"' || c == '\''
}

func findForbiddenTagAttr(lower string) string {
	for i := 0; i < len(lower); i++ {
		if !isTagAttrSep(lower[i]) {
			continue
		}
		j := i + 1
		for j < len(lower) && (lower[j] == ' ' || lower[j] == '\t' || lower[j] == '\n' || lower[j] == '\r' || lower[j] == '\f' || lower[j] == '/') {
			j++
		}
		start := j
		for j < len(lower) && lower[j] >= 'a' && lower[j] <= 'z' {
			j++
		}
		if j == start {
			continue
		}
		name := lower[start:j]
		k := j
		for k < len(lower) && (lower[k] == ' ' || lower[k] == '\t' || lower[k] == '\n' || lower[k] == '\r' || lower[k] == '\f') {
			k++
		}
		if k < len(lower) && lower[k] == '=' {
			if name == "style" || name == "srcdoc" || (len(name) >= 3 && strings.HasPrefix(name, "on")) {
				return lower[start : k+1]
			}
		}
	}
	return ""
}

func checkTagSafety(t *testing.T, label, tag string, allowFrameworkScripts bool) {
	t.Helper()
	lower := strings.ToLower(tag)
	if strings.HasPrefix(lower, "</") || strings.HasPrefix(lower, "<!") {
		return
	}
	if strings.HasPrefix(lower, "<script") {
		if !allowFrameworkScripts {
			t.Fatalf("%s violated Strict-CSP / XSS invariant (disallowed <script> tag): %s", label, tag)
		}
		isBootJSON := strings.Contains(lower, `type="application/json"`)
		isExternal := strings.Contains(lower, ` src="`)
		if !isBootJSON && !isExternal {
			t.Fatalf("%s contains disallowed inline executable script tag: %s", label, tag)
		}
		return
	}
	if strings.Contains(lower, "javascript:") {
		t.Fatalf("%s violated Strict-CSP / XSS invariant (found javascript:) in tag: %s", label, tag)
	}
	if m := findForbiddenTagAttr(lower); m != "" {
		t.Fatalf("%s violated Strict-CSP / XSS invariant (found %q) in tag: %s", label, m, tag)
	}
}

func assertStrictCSPSafeFragment(t *testing.T, label, htmlStr string) {
	t.Helper()
	inspectHTMLTags(htmlStr, func(tag string) {
		checkTagSafety(t, label, tag, false)
	})
}

func assertStrictCSPSafeDocument(t *testing.T, label, docHTML string) {
	t.Helper()
	inspectHTMLTags(docHTML, func(tag string) {
		checkTagSafety(t, label, tag, true)
	})
}

func singleRouteApp(page router.PageFunc, opts ...app.Option) *app.App {
	mux := router.New()
	mux.Handle("/", page)
	return app.New(mux, opts...)
}

func waitUntil(t *testing.T, env *testkit.Env, desc string, pred func() bool) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if env != nil {
			env.Flush()
		}
		if pred() {
			return
		}
		runtime.Gosched()
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for: %s", desc)
		case <-tick.C:
		}
	}
}

func TestEval_E01_CounterDerived(t *testing.T) {
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refE01CounterDerived(ctx)
	})
	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != 200 {
		t.Fatalf("E01 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "E01 SSR", ssr.HTML)

	dom := env.HydrateSSR("/")
	if got := dom.ByTestID("count").Text(); got != "0" {
		t.Fatalf("E01 initial count got %q, want 0", got)
	}
	if got := dom.ByTestID("doubled").Text(); got != "0" {
		t.Fatalf("E01 initial doubled got %q, want 0", got)
	}
	if _, disabled := dom.ByTestID("reset-btn").Attr("disabled"); !disabled {
		t.Fatal("E01 reset button must start disabled")
	}
	cls0, _ := dom.ByTestID("inc-btn").Attr("class")

	dom.ByTestID("inc-btn").Click()
	dom.ByTestID("inc-btn").Click()
	if got := dom.ByTestID("count").Text(); got != "2" {
		t.Fatalf("E01 count got %q, want 2", got)
	}
	if got := dom.ByTestID("doubled").Text(); got != "4" {
		t.Fatalf("E01 doubled got %q, want 4", got)
	}
	if _, disabled := dom.ByTestID("reset-btn").Attr("disabled"); disabled {
		t.Fatal("E01 reset button must be enabled when count > 0")
	}
	clsActive, _ := dom.ByTestID("inc-btn").Attr("class")
	if len(strings.Fields(clsActive)) <= len(strings.Fields(cls0)) {
		t.Fatalf("E01 active css.When class missing: before=%q after=%q", cls0, clsActive)
	}

	dom.ByTestID("reset-btn").Click()
	if got := dom.ByTestID("count").Text(); got != "0" || dom.ByTestID("doubled").Text() != "0" {
		t.Fatalf("E01 after reset got count=%q doubled=%q, want 0/0", dom.ByTestID("count").Text(), dom.ByTestID("doubled").Text())
	}
	if _, disabled := dom.ByTestID("reset-btn").Attr("disabled"); !disabled {
		t.Fatal("E01 reset button must be disabled after reset")
	}
	assertStrictCSPSafeFragment(t, "E01 DOM", dom.HTML())
	env.AssertNoLeaks()
}

func TestEval_E02_FilterableKeyedTodos(t *testing.T) {
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refE02FilterableKeyedTodos(ctx)
	})
	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != 200 {
		t.Fatalf("E02 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "E02 SSR", ssr.HTML)

	dom := env.HydrateSSR("/")
	if got := dom.ByTestID("remaining").Text(); got != "1" {
		t.Fatalf("E02 initial remaining got %q, want 1", got)
	}
	if len(dom.QueryAll("li")) != 2 {
		t.Fatalf("E02 initial rows got %d, want 2", len(dom.QueryAll("li")))
	}
	if p, _ := dom.ByTestID("filter-all").Attr("aria-pressed"); p != "true" {
		t.Fatalf("E02 filter-all aria-pressed got %q, want true", p)
	}

	// Add todo #3
	dom.ByTestID("todo-input").Input("Verify hydration")
	dom.ByTestID("todo-form").Submit()
	if got := dom.ByTestID("remaining").Text(); got != "2" {
		t.Fatalf("E02 remaining after add got %q, want 2", got)
	}
	if len(dom.QueryAll("li")) != 3 {
		t.Fatalf("E02 rows after add got %d, want 3", len(dom.QueryAll("li")))
	}

	// Filter active -> 2 rows; selector updates aria-pressed
	dom.ByTestID("filter-active").Click()
	if len(dom.QueryAll("li")) != 2 {
		t.Fatalf("E02 active filter rows got %d, want 2", len(dom.QueryAll("li")))
	}
	if p, _ := dom.ByTestID("filter-all").Attr("aria-pressed"); p != "false" {
		t.Fatalf("E02 filter-all after switch got %q, want false", p)
	}
	if p, _ := dom.ByTestID("filter-active").Attr("aria-pressed"); p != "true" {
		t.Fatalf("E02 filter-active got %q, want true", p)
	}

	// Toggle todo #1 to done -> active filter drops to 1 row, remaining=1
	dom.ByTestID("toggle-1").Click()
	if got := dom.ByTestID("remaining").Text(); got != "1" {
		t.Fatalf("E02 remaining after toggle got %q, want 1", got)
	}
	if len(dom.QueryAll("li")) != 1 {
		t.Fatalf("E02 active rows after toggle got %d, want 1", len(dom.QueryAll("li")))
	}

	// Filter done -> 2 rows; delete #2 -> 1 row
	dom.ByTestID("filter-done").Click()
	if len(dom.QueryAll("li")) != 2 {
		t.Fatalf("E02 done rows got %d, want 2", len(dom.QueryAll("li")))
	}
	dom.ByTestID("delete-2").Click()
	if len(dom.QueryAll("li")) != 1 {
		t.Fatalf("E02 done rows after delete got %d, want 1", len(dom.QueryAll("li")))
	}

	assertStrictCSPSafeFragment(t, "E02 DOM", dom.HTML())
	env.AssertNoLeaks()
}

func TestEval_E03_StoreFormValidation(t *testing.T) {
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refE03StoreForm(ctx)
	})
	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != 200 {
		t.Fatalf("E03 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "E03 SSR", ssr.HTML)

	dom := env.HydrateSSR("/")
	dom.ByTestID("profile-form").Submit()
	if got := dom.ByTestID("name-error").Text(); got == "" {
		t.Fatal("E03 expected name validation error on empty submit")
	}
	if got := dom.ByTestID("email-error").Text(); got == "" {
		t.Fatal("E03 expected email validation error on empty submit")
	}
	if got := dom.ByTestID("form-status").Text(); got != "invalid" {
		t.Fatalf("E03 status got %q, want invalid", got)
	}

	dom.ByTestID("name-input").Input("A")
	dom.ByTestID("email-input").Input("not-an-email")
	dom.ByTestID("profile-form").Submit()
	if got := dom.ByTestID("name-error").Text(); !strings.Contains(got, "2") {
		t.Fatalf("E03 expected min-len name error, got %q", got)
	}
	if got := dom.ByTestID("email-error").Text(); got == "" {
		t.Fatal("E03 expected invalid email error")
	}

	dom.ByTestID("name-input").Input("Ada")
	dom.ByTestID("email-input").Input("ada@example.com")
	dom.ByTestID("profile-form").Submit()
	if got := dom.ByTestID("name-error").Text(); got != "" {
		t.Fatalf("E03 expected cleared name error, got %q", got)
	}
	if got := dom.ByTestID("email-error").Text(); got != "" {
		t.Fatalf("E03 expected cleared email error, got %q", got)
	}
	if got := dom.ByTestID("form-status").Text(); got != "saved:Ada<ada@example.com>" {
		t.Fatalf("E03 status got %q, want saved:Ada<ada@example.com>", got)
	}

	assertStrictCSPSafeFragment(t, "E03 DOM", dom.HTML())
	env.AssertNoLeaks()
}

func TestEval_E04_AccessibleModalDialog(t *testing.T) {
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refE04AccessibleDialog(ctx)
	})
	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != 200 {
		t.Fatalf("E04 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "E04 SSR", ssr.HTML)

	dom := env.HydrateSSR("/")
	if dom.ByTestID("dialog-surface").Exists() {
		t.Fatal("E04 dialog must start closed")
	}
	if exp, _ := dom.ByTestID("open-dialog").Attr("aria-expanded"); exp != "false" {
		t.Fatalf("E04 trigger aria-expanded got %q, want false", exp)
	}

	dom.ByTestID("open-dialog").Click()
	if !dom.ByTestID("dialog-surface").Exists() {
		t.Fatal("E04 dialog did not open on trigger click")
	}
	if role, _ := dom.ByTestID("dialog-surface").Attr("role"); role != "dialog" {
		t.Fatalf("E04 dialog role got %q, want dialog", role)
	}
	if modal, _ := dom.ByTestID("dialog-surface").Attr("aria-modal"); modal != "true" {
		t.Fatalf("E04 dialog aria-modal got %q, want true", modal)
	}
	if focused := dom.FocusedID(); focused != "e04-cancel-btn" {
		t.Fatalf("E04 InitialFocus FocusedID got %q, want e04-cancel-btn", focused)
	}

	// Escape closes dialog
	dom.ByTestID("dialog-surface").KeyDown("Escape")
	if dom.ByTestID("dialog-surface").Exists() {
		t.Fatal("E04 dialog must close on Escape")
	}
	if exp, _ := dom.ByTestID("open-dialog").Attr("aria-expanded"); exp != "false" {
		t.Fatalf("E04 trigger aria-expanded after Escape got %q, want false", exp)
	}

	// Reopen and close via backdrop click
	dom.ByTestID("open-dialog").Click()
	if !dom.ByTestID("dialog-surface").Exists() {
		t.Fatal("E04 dialog failed to reopen")
	}
	dom.ByTestID("dialog-backdrop").Click()
	if dom.ByTestID("dialog-surface").Exists() {
		t.Fatal("E04 dialog must close on backdrop click")
	}

	assertStrictCSPSafeFragment(t, "E04 DOM", dom.HTML())
	env.AssertNoLeaks()
}

func TestEval_E05_DropdownMenu(t *testing.T) {
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refE05DropdownMenu(ctx)
	})
	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != 200 {
		t.Fatalf("E05 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "E05 SSR", ssr.HTML)

	dom := env.HydrateSSR("/")
	if dom.ByTestID("menu-popup").Exists() {
		t.Fatal("E05 menu must start closed")
	}

	dom.ByTestID("menu-trigger").Click()
	if !dom.ByTestID("menu-popup").Exists() {
		t.Fatal("E05 menu did not open")
	}
	if dis, _ := dom.ByTestID("menu-item-1").Attr("aria-disabled"); dis != "true" {
		t.Fatalf("E05 Publish aria-disabled got %q, want true", dis)
	}

	// Clicking disabled Publish item must be a no-op
	dom.ByTestID("menu-item-1").Click()
	if got := dom.ByTestID("menu-action").Text(); got != "none" {
		t.Fatalf("E05 clicking disabled item changed action to %q", got)
	}
	if !dom.ByTestID("menu-popup").Exists() {
		t.Fatal("E05 menu closed on disabled item click")
	}

	// ArrowDown from item 0 skips disabled item 1 -> item 2 active
	dom.ByTestID("menu-popup").KeyDown("ArrowDown")
	if act, _ := dom.ByTestID("menu-item-2").Attr("data-active"); act != "true" {
		t.Fatalf("E05 ArrowDown did not skip disabled item 1 to item 2 (data-active=%q)", act)
	}

	// Toggle canPublish -> Publish becomes enabled & selectable
	dom.ByTestID("toggle-publish").Click()
	if dis, _ := dom.ByTestID("menu-item-1").Attr("aria-disabled"); dis != "false" {
		t.Fatalf("E05 Publish aria-disabled after toggle got %q, want false", dis)
	}
	dom.ByTestID("menu-item-1").Click()
	if got := dom.ByTestID("menu-action").Text(); got != "publish" {
		t.Fatalf("E05 menu action got %q, want publish", got)
	}
	if dom.ByTestID("menu-popup").Exists() {
		t.Fatal("E05 menu must close after selecting item")
	}

	assertStrictCSPSafeFragment(t, "E05 DOM", dom.HTML())
	env.AssertNoLeaks()
}

func TestEval_E06_ShortcutUndoRedo(t *testing.T) {
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refE06UndoEditor(ctx)
	})
	envSSR := testkit.New(t, testkit.WithApp(a))
	ssr := envSSR.RenderSSR("/")
	if ssr.Status != 200 {
		t.Fatalf("E06 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "E06 SSR", ssr.HTML)
	envSSR.AssertNoLeaks()

	dom := testkit.Mount(t, refE06UndoEditor)
	if _, dis := dom.ByTestID("undo-btn").Attr("disabled"); !dis {
		t.Fatal("E06 Undo button should start disabled")
	}
	if _, dis := dom.ByTestID("redo-btn").Attr("disabled"); !dis {
		t.Fatal("E06 Redo button should start disabled")
	}

	dom.ByTestID("editor-input").Input("v1")
	dom.ByTestID("editor-input").Input("v2")
	if got := dom.ByTestID("editor-preview").Text(); got != "v2" {
		t.Fatalf("E06 preview got %q, want v2", got)
	}

	// Mod+Z (Ctrl+z) undoes to v1 and calls PreventDefault
	prevented := dom.DispatchDocumentEvent("keydown", view.EventData{Key: "z", CtrlKey: true})
	if !prevented {
		t.Fatal("E06 Mod+Z shortcut must prevent default")
	}
	if got := dom.ByTestID("editor-preview").Text(); got != "v1" {
		t.Fatalf("E06 after Mod+Z preview got %q, want v1", got)
	}
	if _, dis := dom.ByTestID("redo-btn").Attr("disabled"); dis {
		t.Fatal("E06 Redo button should be enabled after Undo")
	}

	// Mod+Shift+Z redoes back to v2
	preventedRedo := dom.DispatchDocumentEvent("keydown", view.EventData{Key: "z", CtrlKey: true, ShiftKey: true})
	if !preventedRedo {
		t.Fatal("E06 Mod+Shift+Z shortcut must prevent default")
	}
	if got := dom.ByTestID("editor-preview").Text(); got != "v2" {
		t.Fatalf("E06 after Mod+Shift+Z preview got %q, want v2", got)
	}

	// Button Undo twice back to empty
	dom.ByTestID("undo-btn").Click()
	dom.ByTestID("undo-btn").Click()
	if got := dom.ByTestID("editor-preview").Text(); got != "" {
		t.Fatalf("E06 after 2 undos preview got %q, want empty", got)
	}
	if _, dis := dom.ByTestID("undo-btn").Attr("disabled"); !dis {
		t.Fatal("E06 Undo button should be disabled when stack is empty")
	}

	assertStrictCSPSafeFragment(t, "E06 DOM", dom.HTML())
}

func TestEval_E07_TypedRouteQuery(t *testing.T) {
	mux, catalogRoute := buildE07Mux()
	a := app.New(mux)

	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/catalog/electronics?page=3&limit=50")
	if ssr.Status != 200 {
		t.Fatalf("E07 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "E07 SSR", ssr.HTML)

	dom := env.HydrateSSR("/catalog/electronics?page=3&limit=50")
	if got := dom.ByTestID("route-category").Text(); got != "electronics" {
		t.Fatalf("E07 category got %q, want electronics", got)
	}
	if got := dom.ByTestID("query-page").Text(); got != "3" {
		t.Fatalf("E07 page got %q, want 3", got)
	}
	if got := dom.ByTestID("query-limit").Text(); got != "50" {
		t.Fatalf("E07 limit got %q, want 50", got)
	}
	if href, _ := dom.ByTestID("books-link").Attr("href"); href != "/catalog/books" {
		t.Fatalf("E07 typed link href got %q, want /catalog/books", href)
	}

	// Invalid query param falls back to defaults (page=1, limit=20)
	envFallback := testkit.New(t, testkit.WithApp(a))
	domFallback := envFallback.HydrateSSR("/catalog/books?page=abc")
	if got := domFallback.ByTestID("query-page").Text(); got != "1" {
		t.Fatalf("E07 invalid page fallback got %q, want 1", got)
	}
	if got := domFallback.ByTestID("query-limit").Text(); got != "20" {
		t.Fatalf("E07 missing limit fallback got %q, want 20", got)
	}

	// Live typed navigation + query updates via router.Mux.Bind
	ctxLive, ownerLive := rx.NewRootContext(context.Background())
	defer ownerLive.Dispose()
	var currentView h.Node
	rc := mux.Bind(ctxLive, "/catalog/audio?page=2&limit=10", func(_ *router.MatchResult, node h.Node) {
		currentView = node
	})
	rCtx := router.WithContext(ctxLive, rc)
	rc.Navigate("/catalog/audio?page=2&limit=10", router.WithReplace())
	if currentView == nil {
		t.Fatal("E07 expected bound route commit on Navigate")
	}
	gotParams, err := catalogRoute.ParseParams(rCtx)
	if err != nil || gotParams.Category != "audio" {
		t.Fatalf("E07 ParseParams got (%+v, %v), want audio", gotParams, err)
	}
	pageGetter := router.QueryInt(rCtx, "page", 1)
	if p := pageGetter(rx.Untracked()); p != 2 {
		t.Fatalf("E07 live QueryInt page got %d, want 2", p)
	}
	rc.SetQuery("page", "7")
	if currentView == nil {
		t.Fatal("E07 expected bound route commit on SetQuery")
	}
	if p := pageGetter(rx.Untracked()); p != 7 {
		t.Fatalf("E07 SetQuery page got %d, want 7", p)
	}
	catalogRoute.Go(rCtx, e07CatalogParams{Category: "books"})
	if gotParams2, err2 := catalogRoute.ParseParams(rCtx); err2 != nil || gotParams2.Category != "books" {
		t.Fatalf("E07 TypedRoute.Go ParseParams got (%+v, %v), want books", gotParams2, err2)
	}

	env.AssertNoLeaks()
	envFallback.AssertNoLeaks()
}

func TestEval_E08_OfflineDraftAutosave(t *testing.T) {
	mt := testkit.NewMultiTab(t)
	var submitted []string

	// Session 1: type edit -> autosave persists draft to shared localStorage
	dom1 := mt.Mount(0, func(ctx context.Context) h.Node {
		return refE08DraftComposer(ctx, func(val string) {
			submitted = append(submitted, val)
		})
	})
	assertStrictCSPSafeFragment(t, "E08 DOM1", dom1.HTML())

	if got := dom1.ByTestID("has-draft").Text(); got != "no" {
		t.Fatalf("E08 initial has-draft got %q, want no", got)
	}
	dom1.ByTestID("draft-input").Input("offline note body")
	waitUntil(t, mt.TabA(), "E08 autosave saved", func() bool {
		return dom1.ByTestID("autosave-status").Text() == "saved"
	})
	if got := dom1.ByTestID("has-draft").Text(); got != "yes" {
		t.Fatalf("E08 has-draft after autosave got %q, want yes", got)
	}

	// Session 2 (simulated reload / tab crash recovery): draft restores automatically
	dom2 := mt.Mount(1, func(ctx context.Context) h.Node {
		return refE08DraftComposer(ctx, func(val string) {
			submitted = append(submitted, val)
		})
	})
	if got := dom2.ByTestID("draft-input").Value(); got != "offline note body" {
		t.Fatalf("E08 recovered draft value got %q, want 'offline note body'", got)
	}
	if got := dom2.ByTestID("has-draft").Text(); got != "yes" {
		t.Fatalf("E08 recovered has-draft got %q, want yes", got)
	}

	// Publish clears draft cleanly
	dom2.ByTestID("draft-form").Submit()
	if len(submitted) != 1 || submitted[0] != "offline note body" {
		t.Fatalf("E08 submitted got %v, want ['offline note body']", submitted)
	}
	if got := dom2.ByTestID("has-draft").Text(); got != "no" {
		t.Fatalf("E08 has-draft after submit got %q, want no", got)
	}

	mt.Close()
}

func TestEval_E09_OptimisticRPCMutation(t *testing.T) {
	reg := rpc.NewRegistry()
	toggleAction := rpc.Action[e09Task, e09Task](reg, "e09.todos.toggle")

	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refE09OptimisticTasks(ctx, toggleAction)
	}, app.WithRPC(reg))

	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != 200 {
		t.Fatalf("E09 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "E09 SSR", ssr.HTML)

	def := testkit.DeferredAction(env, toggleAction)
	dom := env.HydrateSSR("/")
	btn := dom.ByTestID("opt-toggle-t1")
	if got := btn.Text(); got != "[open] Deploy release" {
		t.Fatalf("E09 initial label got %q", got)
	}

	// 1. Click triggers optimistic state immediately before server responds
	btn.Click()
	waitUntil(t, env, "E09 optimistic label while in-flight", func() bool {
		return btn.Text() == "[done] Deploy release" && len(def.Calls()) == 1
	})

	// 2. Rejecting the RPC automatically rolls back to [open] and sets OnError text
	def.Reject(errors.New("timeout"))
	waitUntil(t, env, "E09 rollback on reject", func() bool {
		return btn.Text() == "[open] Deploy release" && strings.Contains(dom.ByTestID("opt-error").Text(), "timeout")
	})

	// 3. Retry succeeds -> optimistic state commits and clears error. OnError shows
	// the error just before the first submit ends, and an action drops a submit
	// while one is running, so click until the retry is accepted.
	waitUntil(t, env, "E09 optimistic retry label", func() bool {
		if len(def.Calls()) == 1 && btn.Text() == "[open] Deploy release" {
			btn.Click()
		}
		return btn.Text() == "[done] Deploy release" && len(def.Calls()) == 2
	})
	def.Resolve(e09Task{ID: "t1", Title: "Deploy release", Done: true})
	waitUntil(t, env, "E09 commit on resolve", func() bool {
		return btn.Text() == "[done] Deploy release" && dom.ByTestID("opt-error").Text() == ""
	})

	assertStrictCSPSafeFragment(t, "E09 DOM", dom.HTML())
	env.AssertNoLeaks()
}

func TestEval_E10_MultiTabBlockedStorage(t *testing.T) {
	// 1. Multi-tab shared storage sync & per-tab isolation
	mt := testkit.NewMultiTab(t)
	domA := mt.Mount(0, refE10WorkspacePrefs)
	domB := mt.Mount(1, refE10WorkspacePrefs)

	assertStrictCSPSafeFragment(t, "E10 TabA", domA.HTML())
	assertStrictCSPSafeFragment(t, "E10 TabB", domB.HTML())

	if got := domA.ByTestID("theme-val").Text(); got != "light" {
		t.Fatalf("E10 TabA initial theme got %q, want light", got)
	}
	if got := domA.ByTestID("idb-mode").Text(); got != "ready" {
		t.Fatalf("E10 TabA initial idb-mode got %q, want ready", got)
	}

	domA.ByTestID("set-dark").Click()
	domA.ByTestID("set-tab-note").Click()
	mt.Storage().SimulateStorageEvent(storage.AreaLocal, "eval:workspace:theme", "dark", true)
	mt.TabA().Flush()
	mt.TabB().Flush()

	if got := domB.ByTestID("theme-val").Text(); got != "dark" {
		t.Fatalf("E10 TabB theme after sync got %q, want dark", got)
	}
	if got := domA.ByTestID("tab-note").Text(); got != "edited-in-tab" {
		t.Fatalf("E10 TabA tab-note got %q, want edited-in-tab", got)
	}
	if got := domB.ByTestID("tab-note").Text(); got != "tab-only" {
		t.Fatalf("E10 TabB tab-note leaked across tabs: got %q, want tab-only", got)
	}
	mt.Close()

	// 2. Blocked storage degrades gracefully to in-memory fallback via testkit.BlockStorage
	env := testkit.New(t)
	blockedCtx := testkit.BlockStorage(env.Ctx())
	var blockedNode h.Node
	rx.Batch(blockedCtx, func() {
		blockedNode = refE10WorkspacePrefs(blockedCtx)
	})
	fragHTML := app.RenderNodeSSR(blockedCtx, blockedNode, nil, nil, nil)
	assertStrictCSPSafeFragment(t, "E10 blocked SSR", fragHTML)
	if !strings.Contains(fragHTML, "memory-fallback") {
		t.Fatalf("E10 expected idb memory-fallback under BlockStorage, got: %s", fragHTML)
	}
	if !strings.Contains(fragHTML, storage.ErrSecurity.Error()) {
		t.Fatalf("E10 expected storage.ErrSecurity surfaced under BlockStorage, got: %s", fragHTML)
	}
	env.AssertNoLeaks()
}

// ============================================================================
// Automated Scorecard, Wasm Build Parity, Schema Parity & Real `fw vet` Gate
// ============================================================================

type evalTasksSpec struct {
	SchemaVersion string `json:"schemaVersion"`
	Suite         string `json:"suite"`
	ContextPack   string `json:"contextPack"`
	Tasks         []struct {
		ID                 string `json:"id"`
		Index              int    `json:"index"`
		Title              string `json:"title"`
		GraderTest         string `json:"graderTest"`
		Prompt             string `json:"prompt"`
		AcceptanceCriteria struct {
			Compile  []string `json:"compile"`
			Vet      []string `json:"vet"`
			Behavior []string `json:"behavior"`
			Security []string `json:"security"`
			LeakFree []string `json:"leakFree"`
		} `json:"acceptanceCriteria"`
		RubricWeights struct {
			Compile  int `json:"compile"`
			Vet      int `json:"vet"`
			Behavior int `json:"behavior"`
			Security int `json:"security"`
			LeakFree int `json:"leakFree"`
		} `json:"rubricWeights"`
	} `json:"tasks"`
}

type fwVetEnvelope struct {
	OK          bool `json:"ok"`
	ExitCode    int  `json:"exitCode"`
	Diagnostics []struct {
		Code     string `json:"code"`
		Severity string `json:"severity"`
		File     string `json:"file"`
		Line     int    `json:"line"`
		Message  string `json:"message"`
	} `json:"diagnostics"`
}

func collectSelectorRoots(decls []ast.Decl) map[string]bool {
	used := make(map[string]bool)
	for _, d := range decls {
		ast.Inspect(d, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok {
				used[id.Name] = true
			}
			return true
		})
	}
	return used
}

func importLocalName(spec *ast.ImportSpec) string {
	if spec.Name != nil && spec.Name.Name != "" {
		return spec.Name.Name
	}
	p := strings.Trim(spec.Path.Value, `"`)
	parts := strings.Split(p, "/")
	return parts[len(parts)-1]
}

func extractPortableSolutionsSource(t *testing.T, evalPath string) ([]byte, []string) {
	t.Helper()
	raw, err := os.ReadFile(evalPath)
	if err != nil {
		t.Fatalf("read %s: %v", evalPath, err)
	}
	markerIdx := bytes.Index(raw, []byte("// === BENCHMARK TESTS & HARNESS ==="))
	if markerIdx < 0 {
		t.Fatalf("missing benchmark split marker in %s", evalPath)
	}

	fset := token.NewFileSet()
	fileAST, err := parser.ParseFile(fset, evalPath, raw, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", evalPath, err)
	}
	markerPos := fileAST.Package + token.Pos(markerIdx)

	var keptDecls []ast.Decl
	for _, d := range fileAST.Decls {
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT {
			continue
		}
		if d.Pos() < markerPos {
			keptDecls = append(keptDecls, d)
		}
	}

	usedPkgs := collectSelectorRoots(keptDecls)
	var keptSpecs []ast.Spec
	var importPaths []string
	for _, imp := range fileAST.Imports {
		localName := importLocalName(imp)
		if !usedPkgs[localName] {
			continue
		}
		keptSpecs = append(keptSpecs, imp)
		importPaths = append(importPaths, strings.Trim(imp.Path.Value, `"`))
	}

	outDecls := make([]ast.Decl, 0, len(keptDecls)+1)
	if len(keptSpecs) > 0 {
		outDecls = append(outDecls, &ast.GenDecl{
			Tok:   token.IMPORT,
			Specs: keptSpecs,
		})
	}
	outDecls = append(outDecls, keptDecls...)

	outAST := &ast.File{
		Name:  ast.NewIdent("agentevalref"),
		Decls: outDecls,
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, outAST); err != nil {
		t.Fatalf("format extracted solutions: %v", err)
	}
	return buf.Bytes(), importPaths
}

func TestEval_ScorecardAndVet(t *testing.T) {
	// 1. Validate tasks.json schema and 1:1 parity with TestEval_E01..E10.
	rawSpec, err := os.ReadFile("tasks.json")
	if err != nil {
		t.Fatalf("failed reading tasks.json: %v", err)
	}
	var spec evalTasksSpec
	if err := json.Unmarshal(rawSpec, &spec); err != nil {
		t.Fatalf("tasks.json invalid JSON: %v", err)
	}
	if spec.SchemaVersion == "" || spec.Suite != "agent-eval" || spec.ContextPack != "llms.txt" || len(spec.Tasks) != 10 {
		t.Fatalf("tasks.json header mismatch: %+v", spec)
	}

	fset := token.NewFileSet()
	evalAST, err := parser.ParseFile(fset, "eval_test.go", nil, 0)
	if err != nil {
		t.Fatalf("parse eval_test.go: %v", err)
	}

	foundTests := make(map[string]bool)
	for _, decl := range evalAST.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "TestEval_E") {
			foundTests[fn.Name.Name] = true
		}
	}

	if len(foundTests) != 10 {
		t.Fatalf("expected 10 TestEval_E* tests, found %d", len(foundTests))
	}
	for i, tk := range spec.Tasks {
		if tk.Index != i+1 || tk.ID == "" || tk.Title == "" || tk.Prompt == "" || tk.GraderTest == "" {
			t.Fatalf("task[%d] missing required fields: %+v", i, tk)
		}
		if !foundTests[tk.GraderTest] {
			t.Fatalf("task %s references missing test %s", tk.ID, tk.GraderTest)
		}
		if len(tk.AcceptanceCriteria.Compile) == 0 ||
			len(tk.AcceptanceCriteria.Vet) == 0 ||
			len(tk.AcceptanceCriteria.Behavior) == 0 ||
			len(tk.AcceptanceCriteria.Security) == 0 ||
			len(tk.AcceptanceCriteria.LeakFree) == 0 {
			t.Fatalf("task %s missing acceptanceCriteria sections", tk.ID)
		}
		sum := tk.RubricWeights.Compile + tk.RubricWeights.Vet + tk.RubricWeights.Behavior + tk.RubricWeights.Security + tk.RubricWeights.LeakFree
		if sum != 100 {
			t.Fatalf("task %s rubricWeights sum=%d, want 100", tk.ID, sum)
		}
	}

	// 2. Extract portable UI components and check zero banned Wasm imports.
	solBytes, importPaths := extractPortableSolutionsSource(t, "eval_test.go")
	banned := map[string]bool{
		"fmt":      true,
		"reflect":  true,
		"regexp":   true,
		"net/http": true,
		"testing":  true,
	}
	for _, imp := range importPaths {
		if banned[imp] || strings.HasSuffix(imp, "/testkit") {
			t.Fatalf("portable reference solutions must not import %q", imp)
		}
	}

	// 3. Materialize standalone package in temp dir & verify native + js/wasm builds.
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	tmpPkg := t.TempDir()
	goMod := "module agentevalref\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\nreplace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(repoRoot) + "\n"
	if err := os.WriteFile(filepath.Join(tmpPkg, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("write temp go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpPkg, "solutions.go"), solBytes, 0o644); err != nil {
		t.Fatalf("write temp solutions.go: %v", err)
	}

	nativeBuild := exec.Command("go", "build", "./...")
	nativeBuild.Dir = tmpPkg
	if out, err := nativeBuild.CombinedOutput(); err != nil {
		t.Fatalf("native compile failed: %v\n%s", err, out)
	}

	wasmBuild := exec.Command("go", "build", "./...")
	wasmBuild.Dir = tmpPkg
	wasmBuild.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := wasmBuild.CombinedOutput(); err != nil {
		t.Fatalf("js/wasm compile failed: %v\n%s", err, out)
	}

	// 4. Build cmd/fw and run real `fw --json vet` against extracted solutions.
	fwBin := filepath.Join(t.TempDir(), "fw")
	if runtime.GOOS == "windows" {
		fwBin += ".exe"
	}
	buildFW := exec.Command("go", "build", "-o", fwBin, ".")
	buildFW.Dir = filepath.Join(repoRoot, "cmd", "fw")
	if out, err := buildFW.CombinedOutput(); err != nil {
		t.Fatalf("build cmd/fw failed: %v\n%s", err, out)
	}

	vetCmd := exec.Command(fwBin, "--json", "vet")
	vetCmd.Dir = tmpPkg
	vetOut, vetErr := vetCmd.CombinedOutput()
	if vetErr != nil {
		t.Fatalf("fw vet failed (%v):\n%s", vetErr, vetOut)
	}
	var vetEnv fwVetEnvelope
	if err := json.Unmarshal(vetOut, &vetEnv); err != nil {
		t.Fatalf("parse fw vet JSON failed: %v\nraw=%s", err, vetOut)
	}
	if !vetEnv.OK || vetEnv.ExitCode != 0 || len(vetEnv.Diagnostics) != 0 {
		t.Fatalf("fw vet reported diagnostics: %+v", vetEnv)
	}

	t.Logf("agent-eval scorecard: tasks=10/10 compile=10/10 wasm=10/10 fw_vet=10/10 (0 diagnostics)")
}

// ============================================================================
// TST-10 Cross-Framework Harness Validation (tasks.json + grade.mjs)
// ============================================================================

type crossFrameworkTasksDoc struct {
	SchemaVersion       string   `json:"schemaVersion"`
	Frameworks          []string `json:"frameworks"`
	CrossFrameworkTasks []struct {
		ID             string   `json:"id"`
		Index          int      `json:"index"`
		Title          string   `json:"title"`
		Category       string   `json:"category"`
		Targets        []string `json:"targets"`
		Prompt         string   `json:"prompt"`
		RequiredChecks struct {
			Compile      []string `json:"compile"`
			StaticSafety []string `json:"staticSafety"`
			Behavior     []string `json:"behavior"`
			Security     []string `json:"security"`
		} `json:"requiredChecks"`
		HostilePayloads []string `json:"hostilePayloads"`
	} `json:"crossFrameworkTasks"`
}

func TestEval_CrossFrameworkTasksSpec(t *testing.T) {
	raw, err := os.ReadFile("tasks.json")
	if err != nil {
		t.Fatalf("read tasks.json: %v", err)
	}
	var doc crossFrameworkTasksDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal tasks.json: %v", err)
	}

	expectedIDs := []string{
		"t01-counter-derived",
		"t02-offline-notes-idb",
		"t03-virtual-grid-100k",
		"t04-a11y-dialog-form",
		"t05-rpc-crud-csrf",
		"t06-undo-redo-commands",
		"t07-xss-hostile-strings",
		"t08-routes-di-guard",
	}

	if len(doc.CrossFrameworkTasks) != len(expectedIDs) {
		t.Fatalf("crossFrameworkTasks count = %d, want %d", len(doc.CrossFrameworkTasks), len(expectedIDs))
	}

	seen := make(map[string]bool, len(expectedIDs))
	for i, tk := range doc.CrossFrameworkTasks {
		if tk.ID != expectedIDs[i] {
			t.Fatalf("crossFrameworkTasks[%d].id = %q, want %q", i, tk.ID, expectedIDs[i])
		}
		if seen[tk.ID] {
			t.Fatalf("duplicate task id %q", tk.ID)
		}
		seen[tk.ID] = true

		if strings.TrimSpace(tk.Title) == "" || strings.TrimSpace(tk.Category) == "" || strings.TrimSpace(tk.Prompt) == "" {
			t.Fatalf("task %s missing title, category, or prompt", tk.ID)
		}
		if len(tk.RequiredChecks.Compile) == 0 ||
			len(tk.RequiredChecks.StaticSafety) == 0 ||
			len(tk.RequiredChecks.Behavior) == 0 ||
			len(tk.RequiredChecks.Security) == 0 {
			t.Fatalf("task %s missing requiredChecks dimension(s)", tk.ID)
		}
		if len(tk.HostilePayloads) == 0 {
			t.Fatalf("task %s must define non-empty hostilePayloads", tk.ID)
		}
		targetSet := make(map[string]bool, len(tk.Targets))
		for _, tgt := range tk.Targets {
			targetSet[tgt] = true
		}
		for _, wantTarget := range []string{"gwfw", "react", "svelte"} {
			if !targetSet[wantTarget] {
				t.Fatalf("task %s missing target %q", tk.ID, wantTarget)
			}
		}
	}
}

func TestEval_GradeMJSSyntaxAndHelp(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found in PATH; skipping grade.mjs syntax and CLI checks")
	}

	// 1. Verify syntax via `node --check grade.mjs`.
	chk := exec.Command(nodeBin, "--check", "grade.mjs")
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("node --check grade.mjs failed: %v\n%s", err, out)
	}

	// 2. Verify `--help` smoke check.
	helpCmd := exec.Command(nodeBin, "grade.mjs", "--help")
	helpOut, err := helpCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node grade.mjs --help failed: %v\n%s", err, helpOut)
	}
	helpText := string(helpOut)
	for _, flag := range []string{"--framework", "--dir", "--task", "--json", "--suite"} {
		if !strings.Contains(helpText, flag) {
			t.Fatalf("grade.mjs --help output missing %q:\n%s", flag, helpText)
		}
	}

	// 3. Verify `--list-tasks --json` returns all 8 cross-framework tasks.
	listCmd := exec.Command(nodeBin, "grade.mjs", "--list-tasks", "--json")
	listOut, err := listCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node grade.mjs --list-tasks --json failed: %v\n%s", err, listOut)
	}
	var listed struct {
		CrossFrameworkTasks []struct {
			ID string `json:"id"`
		} `json:"crossFrameworkTasks"`
	}
	if err := json.Unmarshal(listOut, &listed); err != nil {
		t.Fatalf("parse --list-tasks JSON: %v\nraw=%s", err, listOut)
	}
	if len(listed.CrossFrameworkTasks) != 8 {
		t.Fatalf("--list-tasks crossFrameworkTasks = %d, want 8", len(listed.CrossFrameworkTasks))
	}
}

func TestEval_GradeMJSSmokeAndScorecard(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found in PATH; skipping grade.mjs smoke and scorecard test")
	}

	// Build cmd/fw once so grade.mjs can execute real `fw --json vet` quickly.
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	fwBin := filepath.Join(t.TempDir(), "fw")
	if runtime.GOOS == "windows" {
		fwBin += ".exe"
	}
	buildFW := exec.Command("go", "build", "-o", fwBin, ".")
	buildFW.Dir = filepath.Join(repoRoot, "cmd", "fw")
	if out, err := buildFW.CombinedOutput(); err != nil {
		t.Fatalf("build cmd/fw failed: %v\n%s", err, out)
	}

	suiteRoot := t.TempDir()

	// 1. Passing GWFW submission for t01-counter-derived.
	gwfwDir := filepath.Join(suiteRoot, "gwfw", "t01-counter-derived")
	if err := os.MkdirAll(gwfwDir, 0o755); err != nil {
		t.Fatalf("mkdir gwfwDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gwfwDir, "go.mod"), []byte("module evalsmoke\n\ngo 1.25.0\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	counterGo := `package evalsmoke

func Doubled(n int) int { return n * 2 }

func Parity(n int) string {
	if n%2 == 0 {
		return "even"
	}
	return "odd"
}
`
	counterTestGo := `package evalsmoke

import "testing"

func TestCounter(t *testing.T) {
	if Doubled(3) != 6 {
		t.Fatalf("Doubled(3) = %d, want 6", Doubled(3))
	}
	if Parity(0) != "even" || Parity(3) != "odd" {
		t.Fatalf("unexpected parity")
	}
}
`
	if err := os.WriteFile(filepath.Join(gwfwDir, "counter.go"), []byte(counterGo), 0o644); err != nil {
		t.Fatalf("write counter.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gwfwDir, "counter_test.go"), []byte(counterTestGo), 0o644); err != nil {
		t.Fatalf("write counter_test.go: %v", err)
	}

	type dimResult struct {
		Passed bool `json:"passed"`
	}
	type singleReport struct {
		Framework    string `json:"framework"`
		TaskID       string `json:"taskId"`
		FirstTryPass bool   `json:"firstTryPass"`
		Dimensions   struct {
			Compile      dimResult `json:"compile"`
			StaticSafety dimResult `json:"staticSafety"`
			Security     dimResult `json:"security"`
			Behavior     dimResult `json:"behavior"`
		} `json:"dimensions"`
	}

	passCmd := exec.Command(
		nodeBin, "grade.mjs",
		"--framework", "gwfw",
		"--dir", gwfwDir,
		"--task", "t01-counter-derived",
		"--fw-bin", fwBin,
		"--json",
	)
	passOut, err := passCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("expected passing gwfw grade, got err=%v\n%s", err, passOut)
	}
	var passRep singleReport
	if err := json.Unmarshal(passOut, &passRep); err != nil {
		t.Fatalf("unmarshal pass report: %v\nraw=%s", err, passOut)
	}
	if !passRep.FirstTryPass ||
		!passRep.Dimensions.Compile.Passed ||
		!passRep.Dimensions.StaticSafety.Passed ||
		!passRep.Dimensions.Security.Passed ||
		!passRep.Dimensions.Behavior.Passed {
		t.Fatalf("expected all 4 gates to pass, got %+v", passRep)
	}

	// 2. Unsafe React submission for t07-xss-hostile-strings (must fail staticSafety + security).
	reactDir := filepath.Join(suiteRoot, "react", "t07-xss-hostile-strings")
	if err := os.MkdirAll(reactDir, 0o755); err != nil {
		t.Fatalf("mkdir reactDir: %v", err)
	}
	badReact := `export function Profile({ bio }) {
  const csp = "default-src 'self' 'unsafe-inline'";
  return { dangerouslySetInnerHTML: { __html: bio }, csp };
}
`
	if err := os.WriteFile(filepath.Join(reactDir, "profile.mjs"), []byte(badReact), 0o644); err != nil {
		t.Fatalf("write react profile.mjs: %v", err)
	}

	reactCmd := exec.Command(
		nodeBin, "grade.mjs",
		"--framework", "react",
		"--dir", reactDir,
		"--task", "t07-xss-hostile-strings",
		"--json",
	)
	reactOut, reactErr := reactCmd.CombinedOutput()
	if reactErr == nil {
		t.Fatalf("expected unsafe react submission to fail with non-zero exit code\n%s", reactOut)
	}
	var reactRep singleReport
	if err := json.Unmarshal(reactOut, &reactRep); err != nil {
		t.Fatalf("unmarshal react report: %v\nraw=%s", err, reactOut)
	}
	if reactRep.FirstTryPass || reactRep.Dimensions.StaticSafety.Passed || reactRep.Dimensions.Security.Passed {
		t.Fatalf("expected unsafe react submission to fail staticSafety and security, got %+v", reactRep)
	}

	// 3. Unsafe Svelte submission for t07-xss-hostile-strings (must catch {@html).
	svelteDir := filepath.Join(suiteRoot, "svelte", "t07-xss-hostile-strings")
	if err := os.MkdirAll(svelteDir, 0o755); err != nil {
		t.Fatalf("mkdir svelteDir: %v", err)
	}
	badSvelte := `<script>export let bio = "";</script><div>{@html bio}</div>`
	if err := os.WriteFile(filepath.Join(svelteDir, "Profile.svelte"), []byte(badSvelte), 0o644); err != nil {
		t.Fatalf("write Profile.svelte: %v", err)
	}

	// 4. Run aggregate scorecard mode (--suite).
	suiteCmd := exec.Command(
		nodeBin, "grade.mjs",
		"--suite", suiteRoot,
		"--frameworks", "gwfw,react,svelte",
		"--fw-bin", fwBin,
		"--json",
	)
	suiteOut, err := suiteCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("grade.mjs --suite failed: %v\n%s", err, suiteOut)
	}
	var scorecard struct {
		Mode       string `json:"mode"`
		TaskCount  int    `json:"taskCount"`
		Frameworks map[string]struct {
			TotalTasks       int     `json:"totalTasks"`
			SubmittedTasks   int     `json:"submittedTasks"`
			FirstTryPasses   int     `json:"firstTryPasses"`
			FirstTryPassRate float64 `json:"firstTryPassRate"`
		} `json:"frameworks"`
	}
	if err := json.Unmarshal(suiteOut, &scorecard); err != nil {
		t.Fatalf("unmarshal scorecard JSON: %v\nraw=%s", err, suiteOut)
	}
	if scorecard.Mode != "suite-scorecard" || scorecard.TaskCount != 8 {
		t.Fatalf("unexpected scorecard header: %+v", scorecard)
	}
	if gw := scorecard.Frameworks["gwfw"]; gw.TotalTasks != 8 || gw.SubmittedTasks != 1 || gw.FirstTryPasses != 1 || gw.FirstTryPassRate != 0.125 {
		t.Fatalf("unexpected gwfw scorecard summary: %+v", gw)
	}
	if rc := scorecard.Frameworks["react"]; rc.TotalTasks != 8 || rc.SubmittedTasks != 1 || rc.FirstTryPasses != 0 {
		t.Fatalf("unexpected react scorecard summary: %+v", rc)
	}
	if sv := scorecard.Frameworks["svelte"]; sv.TotalTasks != 8 || sv.SubmittedTasks != 1 || sv.FirstTryPasses != 0 {
		t.Fatalf("unexpected svelte scorecard summary: %+v", sv)
	}
}
