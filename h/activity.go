package h

import (
	"context"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type activityVisibleKey struct{}

type alwaysTrueRead struct{}

func (alwaysTrueRead) Get(_ *rx.Track) bool { return true }
func (alwaysTrueRead) Peek() bool           { return true }

type activityVisibleRead struct {
	parent  rx.Read[bool]
	visible rx.Getter[bool]
}

func (a activityVisibleRead) Get(t *rx.Track) bool {
	if a.parent != nil && !a.parent.Get(t) {
		return false
	}
	if a.visible == nil {
		return true
	}
	return a.visible(t)
}

func (a activityVisibleRead) Peek() bool {
	if a.parent != nil && !a.parent.Peek() {
		return false
	}
	if a.visible == nil {
		return true
	}
	return a.visible(rx.Untracked())
}

// ActivityVisible returns a reactive boolean indicating whether the enclosing
// h.Activity or h.ActivityLazy subtree is currently visible. If the renderer
// propagates an ancestor Activity's context.Context into a nested Activity,
// visibility composes with the ancestor so hiding the outer activity reports
// false to descendants. Outside any activity, it returns rx.Const(true).
func ActivityVisible(ctx context.Context) rx.Getter[bool] {
	if ctx == nil {
		return alwaysTrueRead{}.Get
	}
	if r, ok := ctx.Value(activityVisibleKey{}).(rx.Read[bool]); ok && r != nil {
		return r.Get
	}
	return alwaysTrueRead{}.Get
}

func withActivityVisible(ctx context.Context, visible rx.Getter[bool]) context.Context {
	parent, _ := ctx.Value(activityVisibleKey{}).(rx.Read[bool])
	if visible == nil {
		if parent != nil {
			return ctx
		}
		return context.WithValue(ctx, activityVisibleKey{}, alwaysTrueRead{})
	}
	return context.WithValue(ctx, activityVisibleKey{}, activityVisibleRead{
		parent:  parent,
		visible: visible,
	})
}

func notGetter(fn rx.Getter[bool]) rx.Getter[bool] {
	if fn == nil {
		return nil
	}
	return func(t *rx.Track) bool {
		return !fn(t)
	}
}

func ariaBusyGetter(pending rx.Getter[bool]) rx.Getter[string] {
	if pending == nil {
		return nil
	}
	return func(t *rx.Track) string {
		if pending(t) {
			return "true"
		}
		return ""
	}
}

func buildActivity(visible rx.Getter[bool], render func(ctx context.Context) Node, lazy bool, extra []Item) Node {
	if render == nil {
		return None()
	}

	var activated atomic.Bool
	cond := &view.CondNode{
		When: func(tok view.TrackToken) bool {
			if !lazy {
				return true
			}
			if activated.Load() {
				return true
			}
			if visible == nil || visible(toTrack(tok)) {
				activated.Store(true)
				return true
			}
			return false
		},
		Then: func(mountCtx context.Context) Node {
			return render(withActivityVisible(mountCtx, visible))
		},
	}

	items := make([]Item, 0, len(extra)+3)
	items = append(items, extra...)
	if visible != nil {
		hidden := notGetter(visible)
		items = append(items,
			BindBoolAttr("hidden", hidden),
			BindBoolAttr("inert", hidden),
		)
	}
	items = append(items, cond)
	return Div(items...)
}

// Activity mounts render(childCtx) once and keeps its reactive Owner, local
// signals, and DOM state alive when visible(t) becomes false. When hidden, the
// wrapper toggles the HTML hidden and inert boolean attributes (Strict CSP safe,
// no inline styles) and updates ActivityVisible(childCtx) to false.
func Activity(visible rx.Getter[bool], render func(ctx context.Context) Node, extra ...Item) Node {
	return buildActivity(visible, render, false, extra)
}

// ActivityLazy behaves like Activity but defers mounting render(childCtx) until
// the first time visible(t) evaluates to true. Once mounted, the subtree stays
// alive across subsequent hide and show transitions.
func ActivityLazy(visible rx.Getter[bool], render func(ctx context.Context) Node, extra ...Item) Node {
	return buildActivity(visible, render, true, extra)
}

// DisabledWhile disables an element and sets aria-busy="true" while pending(t)
// is true, clearing aria-busy otherwise.
func DisabledWhile(pending rx.Getter[bool]) Item {
	if pending == nil {
		return nil
	}
	return Group(
		BindBoolAttr("disabled", pending),
		BindAttr("aria-busy", ariaBusyGetter(pending)),
	)
}

// FormSubmit attaches a preventDefault submit handler that ignores duplicate
// submissions while pending(rx.Untracked()) is true, and reactively sets
// aria-busy="true" while pending(t) is true.
func FormSubmit(pending rx.Getter[bool], onSubmit func()) Item {
	submitHandler := Submit(func() {
		if pending != nil && pending(rx.Untracked()) {
			return
		}
		if onSubmit != nil {
			onSubmit()
		}
	})
	if pending == nil {
		return submitHandler
	}
	return Group(
		submitHandler,
		BindAttr("aria-busy", ariaBusyGetter(pending)),
	)
}
