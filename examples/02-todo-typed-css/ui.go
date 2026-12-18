// Package todo implements Example 02: Todo List with Typed CSS, demonstrating
// GoWebFrameWerks keyed lists, O(1) selectors, memos, controlled form bindings,
// accessible IDs, and layered typed CSS without raw classes or inline styles.
package todo

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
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
		css.Padding(css.Px(24)),
		css.Bg("#f8fafc"),
		css.Color("#0f172a"),
		css.FontSans(),
	)

	cardStyle = css.Style(
		css.MaxWidth(css.Px(560)),
		css.MarginAuto(),
		css.Padding(css.Px(24)),
		css.Bg("#ffffff"),
		css.Border("1px solid #e2e8f0"),
		css.Radius(css.Px(12)),
		css.Shadow("0 4px 16px rgba(15, 23, 42, 0.06)"),
	)

	headerStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.MarginY(css.Px(4)),
	)

	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("#0f172a"),
	)

	statsTextStyle = css.Style(
		css.FontSizeSM(),
		css.Color("#475569"),
	)

	progressTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(8)),
		css.Bg("#e2e8f0"),
		css.RadiusFull(),
		css.Overflow("hidden"),
		css.MarginY(css.Px(14)),
	)

	progressFillStyle = css.Style(
		css.HeightFull(),
		css.Width(css.Length("var(--todo-progress, 0%)")),
		css.Bg("#2563eb"),
		css.RadiusFull(),
		css.Transition("width 200ms ease"),
	)

	formStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Px(8)),
		css.MarginY(css.Px(12)),
	)

	inputStyle = css.Style(
		css.Flex1(),
		css.PaddingX(css.Px(12)),
		css.PaddingY(css.Px(8)),
		css.Border("1px solid #cbd5e1"),
		css.Radius(css.Px(8)),
		css.FontSizeSM(),
		css.Focus(
			css.Outline("none"),
			css.BorderColor("#2563eb"),
		),
	)

	addBtnStyle = css.Style(
		css.PaddingX(css.Px(16)),
		css.PaddingY(css.Px(8)),
		css.Bg("#2563eb"),
		css.Color("#ffffff"),
		css.Border("1px solid #2563eb"),
		css.Radius(css.Px(8)),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.Bg("#1d4ed8")),
	)

	filterBarStyle = css.Style(
		css.DisplayFlex(),
		css.Gap(css.Px(8)),
		css.MarginY(css.Px(12)),
	)

	filterTabStyle = css.Style(
		css.PaddingX(css.Px(12)),
		css.PaddingY(css.Px(6)),
		css.Bg("#f1f5f9"),
		css.Color("#334155"),
		css.Border("1px solid #cbd5e1"),
		css.RadiusFull(),
		css.FontSizeSM(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Hover(css.Bg("#e2e8f0")),
	)

	listStyle = css.Style(
		css.ListStyle("none"),
		css.Padding(css.Px(0)),
		css.Margin(css.Px(0)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Px(8)),
	)

	rowStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Px(12)),
		css.Padding(css.Px(10)),
		css.Border("1px solid #e2e8f0"),
		css.Radius(css.Px(8)),
		css.Bg("#ffffff"),
	)

	rowLabelStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Px(10)),
		css.Flex1(),
		css.CursorPointer(),
	)

	rowTextStyle = css.Style(
		css.FontSizeSM(),
		css.Color("#0f172a"),
	)

	deleteBtnStyle = css.Style(
		css.PaddingX(css.Px(10)),
		css.PaddingY(css.Px(4)),
		css.Bg("transparent"),
		css.Color("#dc2626"),
		css.Border("1px solid #fecaca"),
		css.Radius(css.Px(6)),
		css.FontSizeXS(),
		css.CursorPointer(),
		css.Hover(css.Bg("#fef2f2")),
	)

	footerStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.MarginY(css.Px(14)),
		css.FontSizeXS(),
		css.Color("#64748b"),
	)

	clearBtnStyle = css.Style(
		css.PaddingX(css.Px(10)),
		css.PaddingY(css.Px(4)),
		css.Bg("transparent"),
		css.Color("#475569"),
		css.Border("1px solid #cbd5e1"),
		css.Radius(css.Px(6)),
		css.FontSizeXS(),
		css.CursorPointer(),
		css.Hover(css.Bg("#f1f5f9")),
	)

	srOnlyLabelStyle = css.Style(css.SROnly())
)

// TodoView renders the complete Todo List UI backed by store.
func TodoView(ctx context.Context, store *TodoStore) h.Node {
	inputID := a11y.UseID(ctx, "todo-input")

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
			h.Ul(
				listStyle,
				h.TestID("todo-list"),
				h.For(store.Items, func(_ context.Context, item rx.Read[TodoItem], _ rx.Read[int]) h.Node {
					return h.If(
						func(t *rx.Track) bool {
							return store.MatchesFilter(t, item.Get(t))
						},
						func(rowCtx context.Context) h.Node {
							return renderTodoRow(rowCtx, store, item)
						},
					)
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
			css.Bg("#2563eb"),
			css.Color("#ffffff"),
			css.BorderColor("#2563eb"),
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
			css.Bg("#f8fafc"),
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
					css.Color("#94a3b8"),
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
		css.Reset(css.BoxSizing("border-box"), css.Margin(css.Px(0))),
	))
}
