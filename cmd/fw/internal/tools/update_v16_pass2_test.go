package tools

import (
	"strings"
	"testing"
)

const updateV16Pass2Header = `package main

import (
	"context"
	"net/http"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

var _ = context.Background
var _ = http.StatusOK
var _ = time.Second

`

func TestUpdateV16Pass2Rewrites(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
		gone []string
	}{
		{
			name: "binders and ForValues",
			body: `func f(s *rx.Signal[string], b *rx.Signal[bool], n *rx.Signal[int], x *rx.Signal[float64], items []string) {
	_ = h.BindValueTo(s)
	_ = h.BindCheckedTo(b)
	_ = h.BindSelectTo(s)
	_ = h.BindIntValueTo(n)
	_ = h.BindFloatValueTo(x)
	_ = h.BindValueToWith(nil, nil)
	_ = h.Each(items, nil)
}`,
			want: []string{"h.BindValue(s)", "h.BindChecked(b)", "h.BindSelect(s)", "h.BindIntValue(n)", "h.BindFloatValue(x)", "h.BindValueFnWith(nil, nil)", "h.ForValues(items, nil)"},
			gone: []string{"BindValueTo", "BindCheckedTo", "BindSelectTo", "BindIntValueTo", "BindFloatValueTo", "h.Each"},
		},
		{
			name: "route signals become tracked reads",
			body: `func f(ctx context.Context, t *rx.Track) {
	rc := router.From(ctx)
	_ = rc.PathValueSignal("id").Get(t)
	_ = rc.QuerySignal("sort").Get(rx.Untracked())
	_ = rc.QueryAllSignal("tag").Get(t)
	_ = rc.PathValueSignal("id").Peek()
	_ = rc.QuerySignal("q").Peek()
	_ = rc.QuerySignal("q")(t)
}`,
			want: []string{`rc.PathValue(t, "id")`, `rc.Query(rx.Untracked(), "sort")`, `rc.QueryAll(t, "tag")`, `rc.PeekPathValue("id")`, `rc.PeekQuery("q")`, `rc.Query(t, "q")`},
			gone: []string{"Signal("},
		},
		{
			name: "route signal used as a value becomes rx.At",
			body: `type page struct{ rc *router.Context }

func (p *page) f() {
	idSig := p.rc.PathValueSignal("id")
	_ = h.Text(p.rc.QuerySignal("sort").Get)
	_, _ = idSig, h.Text
}`,
			want: []string{`rx.At(p.rc.PathValue, "id")`, `h.Text(rx.At(p.rc.Query, "sort"))`},
			gone: []string{"QuerySignal", "PathValueSignal"},
		},
		{
			name: "variables holding a route handle follow it",
			body: `func f(ctx context.Context, t *rx.Track) {
	rc := router.From(ctx)
	idSig := rc.PathValueSignal("id")
	_ = idSig.Get(t)
	_ = h.Text(idSig.Get)
}`,
			want: []string{`idSig := rx.At(rc.PathValue, "id")`, "_ = idSig(t)", "h.Text(idSig)"},
			gone: []string{"idSig.Get"},
		},
		{
			name: "untracked route reads on a router context",
			body: `func f(ctx context.Context, rc2 *router.Context) {
	rc := router.From(ctx)
	_ = rc.PathValue("id")
	_ = rc.Query("sort")
	_ = router.From(ctx).Query("q")
	_ = rc2.PathValue("id")
}`,
			want: []string{`rc.PeekPathValue("id")`, `rc.PeekQuery("sort")`, `router.From(ctx).PeekQuery("q")`, `rc2.PeekPathValue("id")`},
			gone: []string{`rc.PathValue("id")`, `rc.Query("sort")`},
		},
		{
			name: "params and key methods",
			body: `func f(ctx context.Context, route *router.Route, l *rx.KeyedList[int, string], bag *rx.Bag, t *rx.Track) {
	_ = route.ParamsSignal(ctx)
	_ = route.ParamsResultSignal(ctx)
	_, _ = l.GetKey(t, 1)
	_, _ = l.PeekKey(1)
	_ = bag.GetRaw("k")
}`,
			want: []string{"route.BindParams(ctx)", "route.BindParamsResult(ctx)", "l.Get(t, 1)", "l.Peek(1)", `bag.Raw("k")`},
			gone: []string{"ParamsSignal", "ParamsResultSignal", "GetKey", "PeekKey", "GetRaw"},
		},
		{
			name: "is prefix and show names",
			body: `func f(pool *parallel.Pool, lazy *i18n.Lazy, cm *a11y.ContextMenu, grid *virtual.DataGrid, ts *virtual.TableSort) {
	_ = pool.FallbackActive()
	_ = pool.UsingWebWorkers()
	_ = lazy.RouteLoaded("/a", "en")
	cm.OpenAt(1, 2)
	_ = grid.HeaderCellAttrs("id")
	_ = grid.StickyHeaderAttrs()
	_ = ts.HeaderAttrs("id")
}`,
			want: []string{"pool.IsFallbackActive()", "pool.IsUsingWebWorkers()", `lazy.IsRouteLoaded("/a", "en")`, "cm.ShowAt(1, 2)", `grid.HeaderCell("id")`, "grid.StickyHeader()", `ts.Header("id")`},
			gone: []string{".FallbackActive()", ".UsingWebWorkers()", ".RouteLoaded", "OpenAt", "HeaderCellAttrs", "StickyHeaderAttrs", "HeaderAttrs"},
		},
		{
			name: "spread of a11y attrs",
			body: `func f(dialog *a11y.Dialog, tabs *a11y.Tabs, items []h.Item, idx int) {
	items = append(items, dialog.TriggerAttrs()...)
	items = append(items, tabs.TabAttrs(idx)...)
	_ = h.Button(dialog.DialogAttrs()...)
	_ = append([]h.Item{nil}, dialog.TitleAttrs()...)
	_ = append(items, tabs.ListAttrs()...)
}`,
			want: []string{"append(items, dialog.Trigger())", "append(items, tabs.Tab(idx))", "h.Button(dialog.Dialog())", "dialog.Title())", "tabs.List())"},
			gone: []string{"Attrs", "..."},
		},
		{
			name: "handles become tracked reads",
			body: `func f(pq *rpc.PagedQuery[int, int], form *validate.Form, grid *virtual.DataGrid, dp *a11y.DatePicker, t *rx.Track) {
	_ = pq.Pages().Get(t)
	_ = form.FieldError("name").Get(t)
	_ = form.FieldValue("name")(t)
	_ = form.FieldTouched("name").Get(t)
	_ = grid.VisibleRows().Get(t)
	_ = grid.ColumnWidth("id").Get(t)
	_ = dp.MonthGrid()(t)
	_ = dp.ViewMonth().Get(t)
}`,
			want: []string{"pq.Pages(t)", `form.FieldError(t, "name")`, `form.FieldValue(t, "name")`, `form.IsFieldTouched(t, "name")`, "grid.VisibleRows(t)", `grid.ColumnWidth(t, "id")`, "dp.MonthGrid(t)", "dp.ViewMonth(t)"},
			gone: []string{".Get(t)", ")(t)"},
		},
		{
			name: "open handle splits into read and signal",
			body: `func f(d *a11y.Dialog, t *rx.Track) {
	_ = d.Open().Get(t)
	d.Open().Set(true)
	_ = d.Open().Peek()
	_ = h.If(d.Open().Get, nil)
}`,
			want: []string{"d.IsOpen(t)", "d.OpenSignal().Set(true)", "d.OpenSignal().Peek()", "h.If(d.IsOpen, nil)"},
			gone: []string{"Open()"},
		},
		{
			name: "reordered constructors",
			body: `func f(ctx context.Context, src *rx.Signal[string], grid []int) {
	_ = rx.AutoSave(ctx, src, func(string) error { return nil }, time.Second)
	_ = rpc.NewOptimisticAction(func(context.Context, int) (int, error) { return 0, nil }, rpc.OptimisticConfig[int, int]{})
	_ = rpc.NewPagedQueryFunc(func(ctx context.Context, p int) (int, error) { return 0, nil }, 0, func(int) (int, bool) { return 0, false })
	_ = rpc.NewRecordWireCodecWithLimit(func(w int, v int) {}, func(r int) (int, error) { return 0, nil }, 1<<20)
	_ = app.NewProxyMiddleware(func(r *http.Request) int { return 0 }, http.NotFoundHandler())
	_ = virtual.NewDataGrid(ctx, grid, func(i int) int { return i }, []int{1})
}`,
			want: []string{
				"rx.AutoSave(ctx, src, time.Second, func(string) error",
				"rpc.NewOptimisticAction(rpc.OptimisticConfig[int, int]{}, func(",
				"rpc.NewPagedQueryFunc(0, func(ctx context.Context, p int)",
				"rpc.NewRecordWireCodecWithLimit(1<<20, func(w int, v int) {}, func(r int)",
				"app.NewProxyMiddleware(http.NotFoundHandler(), func(r *http.Request)",
				"virtual.NewDataGrid(ctx, grid, []int{1}, func(i int) int",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, got, _ := updateV16Run(t, updateV16Pass2Header+tc.body+"\n", false)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("rewritten file lacks %q:\n%s", w, got)
				}
			}
			for _, g := range tc.gone {
				if strings.Contains(strings.TrimPrefix(got, updateV16Pass2Header), g) {
					t.Errorf("rewritten file still has %q:\n%s", g, got)
				}
			}
			if edits, _ := updateV16Count(res, updateV16Rule); edits == 0 {
				t.Fatalf("no %s edits reported", updateV16Rule)
			}
			res2, got2, _ := updateV16Run(t, got, false)
			if edits2, _ := updateV16Count(res2, updateV16Rule); edits2 != 0 || got2 != got {
				t.Errorf("second run not idempotent: %d edits\n%s", edits2, got2)
			}
		})
	}
}

func TestUpdateV16Pass2NetHTTPAndForeignReceiversAreUntouched(t *testing.T) {
	body := `func f(r *http.Request, req *http.Request, other *struct{ PathValue func(string) string }, ctx context.Context) {
	_ = r.PathValue("id")
	_ = req.PathValue("id")
	_ = r.URL.Query()
	_ = other.PathValue("id")
}

func g(rc *http.Request) { _ = rc.PathValue("id") }
`
	res, got, _ := updateV16Run(t, updateV16Pass2Header+body, false)
	if edits, _ := updateV16Count(res, updateV16Rule); edits != 0 {
		t.Fatalf("got %d edits, want 0: %+v", edits, res.Edits)
	}
	if !strings.Contains(got, `r.PathValue("id")`) || !strings.Contains(got, `rc.PathValue("id")`) {
		t.Fatalf("net/http calls were rewritten:\n%s", got)
	}
	for _, h := range res.Hints {
		if strings.Contains(h.Symbol, "PathValue") && (h.Line == 0 || strings.Contains(h.Message, "r.PathValue") || strings.Contains(h.Message, "req.PathValue")) {
			t.Errorf("net/http receiver reported: %+v", h)
		}
	}

	// A file that does not import the router is never touched.
	src := "package main\n\nimport \"net/http\"\n\nfunc f(rc *http.Request) { _ = rc.PathValue(\"id\") }\n"
	_, got, _ = updateV16Run(t, src, false)
	if got != src {
		t.Fatalf("file without router import changed:\n%s", got)
	}
}

func TestUpdateV16Pass2UnknownRouterReceiverIsReported(t *testing.T) {
	body := `func f() { _ = getThing().PathValue("id") }
`
	res, got, _ := updateV16Run(t, updateV16Pass2Header+body, false)
	if edits, hints := updateV16Count(res, updateV16Rule); edits != 0 || hints != 1 {
		t.Fatalf("got %d edits, %d hints, want 0 and 1", edits, hints)
	}
	if !strings.Contains(got, `getThing().PathValue("id")`) {
		t.Fatalf("call was rewritten:\n%s", got)
	}
}

func TestUpdateV16Pass2NewOrderIsLeftAlone(t *testing.T) {
	body := `func f(ctx context.Context, src *rx.Signal[string], grid []int, save func(string) error) {
	_ = rx.AutoSave(ctx, src, time.Second, save)
	_ = rx.AutoSave(ctx, src, 500*time.Millisecond, func(string) error { return nil })
	_ = rpc.NewOptimisticAction(rpc.OptimisticConfig[int, int]{}, nil)
	_ = rpc.NewRecordWireCodecWithLimit(1024, nil, nil)
	_ = virtual.NewDataGrid(ctx, grid, []int{1}, func(i int) int { return i })
}
`
	res, got, _ := updateV16Run(t, updateV16Pass2Header+body, false)
	if edits, _ := updateV16Count(res, updateV16Rule); edits != 0 {
		t.Fatalf("got %d edits, want 0: %+v", edits, res.Edits)
	}
	if !strings.Contains(got, "rx.AutoSave(ctx, src, time.Second, save)") {
		t.Fatalf("new order was swapped:\n%s", got)
	}
}

func TestUpdateV16Pass2AmbiguousCallsAreReported(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string // suggestion that must be reported
	}{
		{"reorder not decidable", "_ = rpc.NewPagedQueryFunc(a, b, c)", "NewPagedQueryFunc"},
		{"resource peek", "_ = res.Peek()", "res.PeekData()"},
		{"async memo get", "_ = asyncMemo.Get(t)", "asyncMemo.Result(t)"},
		{"list set", "list.Set(1, v)", "list.SetAt(1, v)"},
		{"selected", "_ = grid.Selected()", "grid.Selected(t)"},
		{"active", "_ = tabs.Active()", "tabs.ActiveIndex(t)"},
		{"touched", "_ = field.Touched()", "field.IsTouched(t)"},
		{"error on a field", "_ = field.Error()", "field.Err(t)"},
		{"loaded", "_ = lazy.Loaded(loc)", "lazy.IsLoaded(loc)"},
		{"form handle attrs", "_ = formHandle.Attrs()", "formHandle.Form()"},
		{"optimistic base", "_ = rx.Optimistic(ctx, sig, nil)", "rx.Optimistic(ctx, sig.Get, ...)"},
		{"dblclick options", "_ = h.DblClick(fn, opt)", "h.OnDblClick"},
		{"open as a value", "_ = h.If(cm.Open(), nil)", "cm.IsOpen(t)"},
		{"get on a query handle without rx", "_ = h.Text(rc.QuerySignal(k).Get)", "rx.At(x.Query, k)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := updateV16Pass2Header + "func f() {\n\t" + tc.body + "\n}\n"
			if tc.name == "get on a query handle without rx" {
				src = "package main\n\nimport \"github.com/monstercameron/GoWebFrameWerks/router\"\nimport \"github.com/monstercameron/GoWebFrameWerks/h\"\n\nvar _ = router.From\n\nfunc f() {\n\t" + tc.body + "\n}\n"
			}
			res, got, _ := updateV16Run(t, src, false)
			if got != src {
				t.Fatalf("report-only run changed the file:\n%s", got)
			}
			for _, h := range res.Hints {
				if h.Rule == updateV16Rule && (h.Replacement == tc.want || h.Symbol == tc.want) {
					return
				}
			}
			t.Fatalf("no hint suggesting %q: %+v", tc.want, res.Hints)
		})
	}
}

func TestUpdateV16Pass2CRLFIsPreserved(t *testing.T) {
	src := strings.ReplaceAll(updateV16Pass2Header+"func f(s *rx.Signal[string]) { _ = h.BindValueTo(s) }\n", "\n", "\r\n")
	_, got, _ := updateV16Run(t, src, false)
	if !strings.Contains(got, "h.BindValue(s)") {
		t.Fatalf("not rewritten:\n%s", got)
	}
	if strings.Count(got, "\n") != strings.Count(got, "\r\n") {
		t.Fatalf("mixed line endings after rewrite:\n%q", got)
	}
}

func TestUpdateV16Pass2DryRunWritesNothing(t *testing.T) {
	src := updateV16Pass2Header + "func f(d *a11y.Dialog, items []h.Item) { items = append(items, d.TriggerAttrs()...) }\n"
	res, got, _ := updateV16Run(t, src, true)
	if got != src {
		t.Fatalf("dry-run modified the file:\n%s", got)
	}
	if edits, _ := updateV16Count(res, updateV16Rule); edits != 1 {
		t.Fatalf("got %d edits, want 1", edits)
	}
	for _, e := range res.Edits {
		if e.Applied {
			t.Errorf("dry-run edit marked applied: %+v", e)
		}
	}
}
