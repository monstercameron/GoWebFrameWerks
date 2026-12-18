// Package todo implements Example 02: Todo List with Typed CSS, demonstrating
// GoWebFrameWerks keyed lists, O(1) selectors, memos, controlled form bindings,
// accessible IDs, layered typed CSS design tokens, and WAAPI FLIP/Presence animations.
package todo

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Filter selects which todo items are visible in the list.
type Filter uint8

const (
	// FilterAll shows every todo item.
	FilterAll Filter = iota
	// FilterActive shows only incomplete todo items.
	FilterActive
	// FilterCompleted shows only completed todo items.
	FilterCompleted
)

// String returns the human-readable label for f.
func (f Filter) String() string {
	switch f {
	case FilterActive:
		return "Active"
	case FilterCompleted:
		return "Completed"
	default:
		return "All"
	}
}

// TodoItem represents a single task in the todo list.
type TodoItem struct {
	ID        int
	Title     string
	Completed bool
}

// TodoStore holds reactive state and derived metrics for the todo application.
type TodoStore struct {
	nextID         atomic.Int64
	Items          *rx.KeyedList[int, TodoItem]
	Filter         *rx.Signal[Filter]
	FilterSelector *rx.Selector[Filter]
	Draft          *rx.Signal[string]
	TotalCount     *rx.Memo[int]
	RemainingCount *rx.Memo[int]
	CompletedCount *rx.Memo[int]
	ProgressPct    *rx.Memo[float64]
}

// NewTodoStore creates a TodoStore bound to ctx's reactive Owner with seeded
// initial items and derived memos.
func NewTodoStore(ctx context.Context) *TodoStore {
	if ctx == nil {
		ctx = context.Background()
	}

	initial := []TodoItem{
		{ID: 1, Title: "Learn typed css.Style", Completed: true},
		{ID: 2, Title: "Build reactive Todo", Completed: false},
	}

	items := rx.NewKeyedList(initial, func(it TodoItem) int { return it.ID })
	filter := rx.New(FilterAll)
	filterSel := rx.NewSelector(ctx, filter.Get)
	draft := rx.New("")

	total := rx.NewMemo(ctx, func(t *rx.Track) int {
		return items.Len(t)
	})

	remaining := rx.NewMemo(ctx, func(t *rx.Track) int {
		all := items.All(t)
		count := 0
		for _, it := range all {
			if !it.Completed {
				count++
			}
		}
		return count
	})

	completed := rx.NewMemo(ctx, func(t *rx.Track) int {
		return total.Get(t) - remaining.Get(t)
	})

	progress := rx.NewMemo(ctx, func(t *rx.Track) float64 {
		tot := total.Get(t)
		if tot == 0 {
			return 0
		}
		done := completed.Get(t)
		return float64(done) * 100 / float64(tot)
	})

	s := &TodoStore{
		Items:          items,
		Filter:         filter,
		FilterSelector: filterSel,
		Draft:          draft,
		TotalCount:     total,
		RemainingCount: remaining,
		CompletedCount: completed,
		ProgressPct:    progress,
	}
	s.nextID.Store(2)
	return s
}

// Add trims title and appends a new incomplete TodoItem if non-empty.
func (s *TodoStore) Add(title string) bool {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return false
	}
	id := int(s.nextID.Add(1))
	s.Items.Append(TodoItem{
		ID:        id,
		Title:     trimmed,
		Completed: false,
	})
	s.Draft.Set("")
	return true
}

// AddFromDraft adds a new todo using the current Draft signal value.
func (s *TodoStore) AddFromDraft() bool {
	return s.Add(s.Draft.Peek())
}

// Toggle flips the Completed state of the item with id.
func (s *TodoStore) Toggle(id int) bool {
	return s.Items.UpdateKey(id, func(it *TodoItem) {
		it.Completed = !it.Completed
	})
}

// SetCompleted sets the Completed state of the item with id.
func (s *TodoStore) SetCompleted(id int, completed bool) bool {
	return s.Items.UpdateKey(id, func(it *TodoItem) {
		it.Completed = completed
	})
}

// Remove deletes the item with id from the list.
func (s *TodoStore) Remove(id int) bool {
	_, ok := s.Items.RemoveKey(id)
	return ok
}

// SetFilter updates the active list filter.
func (s *TodoStore) SetFilter(f Filter) {
	s.Filter.Set(f)
}

// ClearCompleted removes all completed items from the list.
func (s *TodoStore) ClearCompleted() {
	all := s.Items.PeekAll()
	active := make([]TodoItem, 0, len(all))
	for _, it := range all {
		if !it.Completed {
			active = append(active, it)
		}
	}
	s.Items.SetAll(active)
}

// MatchesFilter reports whether item is visible under the current active filter,
// subscribing t to O(1) FilterSelector transitions.
func (s *TodoStore) MatchesFilter(t *rx.Track, item TodoItem) bool {
	if s.FilterSelector.Is(t, FilterAll) {
		return true
	}
	if s.FilterSelector.Is(t, FilterActive) {
		return !item.Completed
	}
	if s.FilterSelector.Is(t, FilterCompleted) {
		return item.Completed
	}
	return true
}

var (
	pageStyle = css.Style(
		css.MinHeightScreen(),
		css.Padding(css.Var("--space-lg")),
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.FontSans(),
	)

	cardStyle = css.Style(
		css.MaxWidth(css.Px(560)),
		css.MarginAuto(),
		css.Padding(css.Var("--space-lg")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-lg")),
		css.Shadow("0 4px 16px rgba(15, 23, 42, 0.06)"),
	)

	headerStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.MarginY(css.Var("--space-xs")),
	)

	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("var(--fg)"),
	)

	statsTextStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
	)

	progressTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(8)),
		css.Bg("var(--border)"),
		css.RadiusFull(),
		css.Overflow("hidden"),
		css.MarginY(css.Var("--space-md")),
	)

	progressFillStyle = css.Style(
		css.HeightFull(),
		css.Width(css.Var("--todo-progress")),
		css.Bg("var(--accent)"),
		css.RadiusFull(),
		css.Transition("width 200ms ease"),
	)

	formStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Var("--space-sm")),
		css.MarginY(css.Var("--space-md")),
	)

	inputStyle = css.Style(
		css.Flex1(),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Bg("var(--surface)"),
		css.Color("var(--fg)"),
		css.Border("1px solid var(--border-strong)"),
		css.Radius(css.Var("--radius-md")),
		css.FontSizeSM(),
		css.Focus(
			css.Outline("none"),
			css.BorderColor("var(--accent)"),
		),
	)

	addBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Bg("var(--accent)"),
		css.Color("var(--accent-fg)"),
		css.Border("1px solid var(--accent)"),
		css.Radius(css.Var("--radius-md")),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--accent-hover)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--accent-hover)")),
	)

	filterBarStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Var("--space-sm")),
		css.MarginY(css.Var("--space-md")),
	)

	filterTabStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.Bg("var(--surface-subtle)"),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border-strong)"),
		css.RadiusFull(),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--border)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--accent)")),
	)

	bannerStyle = css.Style(
		css.Padding(css.Var("--space-md")),
		css.MarginY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-md")),
		css.Bg("var(--success-bg)"),
		css.Color("var(--success)"),
		css.Border("1px solid var(--success-border)"),
		css.FontSizeSM(),
		css.FontMedium(),
	)

	listStyle = css.Style(
		css.ListStyle("none"),
		css.Padding(css.Zero),
		css.Margin(css.Zero),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
	)

	rowStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Var("--space-md")),
		css.Padding(css.Var("--space-sm")),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-md")),
		css.Bg("var(--surface)"),
	)

	rowLabelStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
		css.Flex1(),
		css.CursorPointer(),
	)

	rowTextStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--fg)"),
	)

	deleteBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Bg("transparent"),
		css.Color("var(--danger)"),
		css.Border("1px solid var(--danger-border)"),
		css.Radius(css.Var("--radius-sm")),
		css.FontSizeXS(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--danger-bg)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--danger)")),
	)

	footerStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.MarginY(css.Var("--space-md")),
		css.FontSizeXS(),
		css.Color("var(--muted)"),
	)

	clearBtnStyle = css.Style(
		css.PaddingX(css.Var("--space-sm")),
		css.PaddingY(css.Var("--space-xs")),
		css.Bg("transparent"),
		css.Color("var(--muted)"),
		css.Border("1px solid var(--border-strong)"),
		css.Radius(css.Var("--radius-sm")),
		css.FontSizeXS(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--surface-subtle)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--accent)")),
	)

	srOnlyLabelStyle = css.Style(css.SROnly())
)

// TodoView renders the complete Todo List UI backed by store.
func TodoView(ctx context.Context, store *TodoStore) h.Node {
	inputID := a11y.UseID(ctx, "todo-input")

	visibleItems := rx.NewKeyedList(filterTodoItems(store.Items.PeekAll(), store.Filter.Peek()), func(it TodoItem) int {
		return it.ID
	})
	rx.Watch(ctx, func(t *rx.Track) {
		all := store.Items.All(t)
		filtered := make([]TodoItem, 0, len(all))
		for _, it := range all {
			if store.MatchesFilter(t, it) {
				filtered = append(filtered, it)
			}
		}
		visibleItems.SetAll(filtered)
	})

	flipOpts := anim.FLIPOpts{
		Duration: 220 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
		Enter: &anim.Transition{
			Enter: []anim.Keyframe{
				{"opacity": "0", "transform": "translateY(-6px)"},
				{"opacity": "1", "transform": "translateY(0px)"},
			},
			Duration: 180 * time.Millisecond,
			Easing:   "cubic-bezier(0.2, 0, 0, 1)",
		},
	}

	bannerTransition := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(-6px)"},
			{"opacity": "1", "transform": "translateY(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px)"},
			{"opacity": "0", "transform": "translateY(-6px)"},
		},
		Duration: 200 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	return h.Main(
		pageStyle,
		head.Title("Todo List | Typed CSS"),
		h.Section(
			cardStyle,
			h.Header(
				headerStyle,
				h.H1(titleStyle, h.Text("Todo List")),
				h.Span(
					statsTextStyle,
					h.TestID("remaining-count"),
					h.BindText(func(t *rx.Track) string {
						rem := store.RemainingCount.Get(t)
						if rem == 1 {
							return "1 item left"
						}
						return strconv.Itoa(rem) + " items left"
					}),
				),
			),
			h.Div(
				progressTrackStyle,
				h.Div(
					progressFillStyle,
					h.TestID("progress-fill"),
					h.Role("progressbar"),
					h.Aria("label", "Todo completion progress"),
					h.Aria("valuemin", "0"),
					h.Aria("valuemax", "100"),
					h.BindAttr("aria-valuenow", func(t *rx.Track) string {
						return strconv.Itoa(int(store.ProgressPct.Get(t)))
					}),
					css.When(
						func(t *rx.Track) bool { return store.TotalCount.Get(t) > 0 && store.RemainingCount.Get(t) == 0 },
						css.Bg("var(--success)"),
					),
					css.BindPercent("--todo-progress", store.ProgressPct.Get),
				),
			),
			h.Form(
				formStyle,
				h.TestID("todo-form"),
				h.OnSubmit(func(_ h.Event) {
					store.AddFromDraft()
				}),
				h.Label(
					srOnlyLabelStyle,
					h.HtmlFor(inputID),
					h.Text("New todo"),
				),
				h.Input(
					inputStyle,
					h.ID(inputID),
					h.Type("text"),
					h.Placeholder("What needs to be done?"),
					h.BindValue(store.Draft),
				),
				h.Button(
					addBtnStyle,
					h.Type("submit"),
					h.Text("Add"),
				),
			),
			h.Div(
				filterBarStyle,
				h.Role("tablist"),
				h.Aria("label", "Todo filters"),
				filterTabButton(store, FilterAll),
				filterTabButton(store, FilterActive),
				filterTabButton(store, FilterCompleted),
			),
			anim.Presence(
				func(t *rx.Track) bool {
					return store.TotalCount.Get(t) == 0 || store.RemainingCount.Get(t) == 0
				},
				bannerTransition,
				func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
					return h.Div(
						bannerStyle,
						h.Role("status"),
						h.TestID("todo-banner"),
						css.When(
							func(t *rx.Track) bool { return store.TotalCount.Get(t) == 0 },
							css.Bg("var(--surface-subtle)"),
							css.Color("var(--muted)"),
							css.BorderColor("var(--border-strong)"),
						),
						h.BindText(func(t *rx.Track) string {
							if store.TotalCount.Get(t) == 0 {
								return "No tasks yet. Add your first todo above."
							}
							return "All tasks completed! Great work."
						}),
					)
				},
			),
			h.Ul(
				listStyle,
				h.TestID("todo-list"),
				anim.ForFLIP(visibleItems, flipOpts, func(rowCtx context.Context, item rx.Read[TodoItem], _ rx.Read[int]) h.Node {
					return renderTodoRow(rowCtx, store, item)
				}),
			),
			h.Footer(
				footerStyle,
				h.Span(
					h.TestID("total-count"),
					h.BindText(func(t *rx.Track) string {
						return strconv.Itoa(store.TotalCount.Get(t)) + " total"
					}),
				),
				h.If(
					func(t *rx.Track) bool { return store.CompletedCount.Get(t) > 0 },
					func(_ context.Context) h.Node {
						return h.Button(
							clearBtnStyle,
							h.Type("button"),
							h.OnClick(func(_ h.Event) {
								store.ClearCompleted()
							}),
							h.Text("Clear completed"),
						)
					},
				),
			),
		),
	)
}

func filterTodoItems(all []TodoItem, f Filter) []TodoItem {
	out := make([]TodoItem, 0, len(all))
	for _, it := range all {
		switch f {
		case FilterActive:
			if !it.Completed {
				out = append(out, it)
			}
		case FilterCompleted:
			if it.Completed {
				out = append(out, it)
			}
		default:
			out = append(out, it)
		}
	}
	return out
}

func filterTabButton(store *TodoStore, f Filter) h.Node {
	label := f.String()
	return h.Button(
		filterTabStyle,
		h.Type("button"),
		h.Role("tab"),
		h.TestID("filter-"+strings.ToLower(label)),
		h.BindAttr("aria-selected", func(t *rx.Track) string {
			if store.FilterSelector.Is(t, f) {
				return "true"
			}
			return "false"
		}),
		css.When(
			func(t *rx.Track) bool { return store.FilterSelector.Is(t, f) },
			css.Bg("var(--accent)"),
			css.Color("var(--accent-fg)"),
			css.BorderColor("var(--accent)"),
		),
		h.OnClick(func(_ h.Event) {
			store.SetFilter(f)
		}),
		h.Text(label),
	)
}

func renderTodoRow(rowCtx context.Context, store *TodoStore, item rx.Read[TodoItem]) h.Node {
	initial := item.Peek()
	id := initial.ID
	checkID := a11y.UseID(rowCtx, "todo-check")

	checked := rx.New(initial.Completed)
	rx.Watch(rowCtx, func(t *rx.Track) {
		checked.Set(item.Get(t).Completed)
	})

	return h.Li(
		rowStyle,
		h.TestID("todo-item-"+strconv.Itoa(id)),
		css.When(
			func(t *rx.Track) bool { return item.Get(t).Completed },
			css.Bg("var(--surface-subtle)"),
		),
		h.Label(
			rowLabelStyle,
			h.HtmlFor(checkID),
			h.Input(
				h.ID(checkID),
				h.Type("checkbox"),
				h.BindChecked(checked),
				h.OnChange(func(ev h.Event) {
					store.SetCompleted(id, ev.Checked())
				}),
			),
			h.Span(
				rowTextStyle,
				css.When(
					func(t *rx.Track) bool { return item.Get(t).Completed },
					css.TextDecoration("line-through"),
					css.Color("var(--muted)"),
				),
				h.BindText(func(t *rx.Track) string {
					return item.Get(t).Title
				}),
			),
		),
		h.Button(
			deleteBtnStyle,
			h.Type("button"),
			h.Aria("label", "Delete "+initial.Title),
			h.TestID("delete-"+strconv.Itoa(id)),
			h.OnClick(func(_ h.Event) {
				store.Remove(id)
			}),
			h.Text("Delete"),
		),
	)
}

// NewApp constructs the Todo List GoWebFrameWerks application.
func NewApp() *app.App {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		store := NewTodoStore(ctx)
		return TodoView(ctx, store)
	})
	return app.New(mux, app.WithGlobalCSS(
		css.Reset(css.BoxSizing("border-box"), css.Margin(css.Zero)),
		css.RootVars(
			css.VarDecl{Name: "--bg", Value: "#f8fafc"},
			css.VarDecl{Name: "--surface", Value: "#ffffff"},
			css.VarDecl{Name: "--surface-subtle", Value: "#f1f5f9"},
			css.VarDecl{Name: "--border", Value: "#e2e8f0"},
			css.VarDecl{Name: "--border-strong", Value: "#cbd5e1"},
			css.VarDecl{Name: "--fg", Value: "#0f172a"},
			css.VarDecl{Name: "--muted", Value: "#475569"},
			css.VarDecl{Name: "--accent", Value: "#2563eb"},
			css.VarDecl{Name: "--accent-hover", Value: "#1d4ed8"},
			css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
			css.VarDecl{Name: "--danger", Value: "#dc2626"},
			css.VarDecl{Name: "--danger-bg", Value: "#fef2f2"},
			css.VarDecl{Name: "--danger-border", Value: "#fecaca"},
			css.VarDecl{Name: "--success", Value: "#059669"},
			css.VarDecl{Name: "--success-bg", Value: "#ecfdf5"},
			css.VarDecl{Name: "--success-border", Value: "#a7f3d0"},
			css.VarDecl{Name: "--space-xs", Value: "0.25rem"},
			css.VarDecl{Name: "--space-sm", Value: "0.5rem"},
			css.VarDecl{Name: "--space-md", Value: "0.875rem"},
			css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
			css.VarDecl{Name: "--radius-sm", Value: "6px"},
			css.VarDecl{Name: "--radius-md", Value: "8px"},
			css.VarDecl{Name: "--radius-lg", Value: "12px"},
		),
		css.Theme(`[data-theme="dark"]`,
			css.VarDecl{Name: "--bg", Value: "#0f172a"},
			css.VarDecl{Name: "--surface", Value: "#1e293b"},
			css.VarDecl{Name: "--surface-subtle", Value: "#334155"},
			css.VarDecl{Name: "--border", Value: "#334155"},
			css.VarDecl{Name: "--border-strong", Value: "#475569"},
			css.VarDecl{Name: "--fg", Value: "#f8fafc"},
			css.VarDecl{Name: "--muted", Value: "#94a3b8"},
			css.VarDecl{Name: "--accent", Value: "#3b82f6"},
			css.VarDecl{Name: "--accent-hover", Value: "#60a5fa"},
			css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
			css.VarDecl{Name: "--danger", Value: "#f87171"},
			css.VarDecl{Name: "--danger-bg", Value: "#450a0a"},
			css.VarDecl{Name: "--danger-border", Value: "#7f1d1d"},
			css.VarDecl{Name: "--success", Value: "#34d399"},
			css.VarDecl{Name: "--success-bg", Value: "#064e3b"},
			css.VarDecl{Name: "--success-border", Value: "#065f46"},
		),
	))
}
