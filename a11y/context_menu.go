package a11y

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Point represents viewport coordinates (in CSS pixels) used to position
// pointer-anchored overlays such as ContextMenu.
type Point struct {
	X float64
	Y float64
}

// ContextMenuOptions configures a headless WAI-ARIA ContextMenu controller
// built on top of Menu.
type ContextMenuOptions struct {
	Items []MenuItem
	// TriggerID overrides the generated trigger element id. Set it when the
	// application already gives the trigger an id; aria-labelledby follows it.
	TriggerID    string
	Loop         *bool // default true
	OnSelect     func(idx int, item MenuItem)
	OnOpenChange func(open bool)
}

// ContextMenu manages a right-click (contextmenu) and keyboard (Shift+F10 /
// ContextMenu key) popup menu built on a11y.Menu, tracking pointer coordinates
// and restoring focus to the trigger surface when closed.
type ContextMenu struct {
	ctx      context.Context
	menu     *Menu
	position *rx.Signal[Point]
}

// NewContextMenu creates a new headless ContextMenu controller backed by Menu.
func NewContextMenu(ctx context.Context, opts ContextMenuOptions) *ContextMenu {
	menu := NewMenu(ctx, MenuOptions{
		TriggerID:    opts.TriggerID,
		Items:        opts.Items,
		Loop:         opts.Loop,
		OnSelect:     opts.OnSelect,
		OnOpenChange: opts.OnOpenChange,
	})
	return &ContextMenu{
		ctx:      ctx,
		menu:     menu,
		position: rx.New(Point{}),
	}
}

// Menu returns the underlying Menu controller.
func (cm *ContextMenu) Menu() *Menu { return cm.menu }

// ID returns the deterministic popup menu element ID.
func (cm *ContextMenu) ID() string { return cm.menu.ID() }

// TriggerID returns the deterministic trigger surface element ID.
func (cm *ContextMenu) TriggerID() string { return cm.menu.TriggerID() }

// ItemID returns the deterministic element ID for menuitem idx.
func (cm *ContextMenu) ItemID(idx int) string { return cm.menu.ItemID(idx) }

// openGetter returns a reactive getter reporting whether the context menu is open.
func (cm *ContextMenu) openGetter() rx.Getter[bool] {
	return cm.menu.open.Get
}

// Position returns the popup anchor coordinates.
func (cm *ContextMenu) Position(t *rx.Track) Point {
	return cm.position.Get(t)
}

// ActiveIndex returns the currently active menuitem index.
func (cm *ContextMenu) ActiveIndex(t *rx.Track) int {
	return cm.menu.activeIndex.Get(t)
}

// ShowAt records viewport coordinates (x, y), opens the context menu, and
// focuses the first enabled menu item after commit.
func (cm *ContextMenu) ShowAt(x, y float64) {
	cm.position.Set(Point{X: x, Y: y})
	cm.menu.openAt(cm.menu.firstEnabled())
}

// Close closes the context menu and restores focus to the trigger element when
// the menu was open.
func (cm *ContextMenu) Close() {
	if !cm.menu.open.Peek() {
		return
	}
	cm.menu.Close()
	cm.menu.focusTrigger()
}

// Select activates enabled menuitem idx, closes the menu, restores trigger
// focus, and invokes item/menu callbacks.
func (cm *ContextMenu) Select(idx int) {
	cm.menu.Select(idx)
}

func (cm *ContextMenu) openAtTriggerRect() {
	var x, y float64
	if cm.menu.triggerRef != nil {
		rect := cm.menu.triggerRef.BoundingRect()
		x = rect.Left
		y = rect.Bottom
	}
	cm.ShowAt(x, y)
}

// HandleTriggerKey processes keyboard shortcuts on the context menu trigger
// (Shift+F10, ContextMenu key, and Escape when open) and reports whether the
// key was handled.
func (cm *ContextMenu) HandleTriggerKey(key string, shift bool) bool {
	switch {
	case key == "F10" && shift:
		cm.openAtTriggerRect()
		return true
	case key == "ContextMenu" && !shift:
		cm.openAtTriggerRect()
		return true
	case key == "Escape" && !shift && cm.menu.open.Peek():
		cm.Close()
		return true
	default:
		return false
	}
}

// Trigger returns a single composable h.Item wiring WAI-ARIA attributes,
// trigger ElRef binding, right-click contextmenu interception, and Shift+F10 /
// ContextMenu keyboard invocation onto the trigger surface.
func (cm *ContextMenu) Trigger() h.Item {
	return h.Group(
		h.ID(cm.menu.triggerID),
		h.Ref(cm.menu.triggerRef),
		h.Aria("haspopup", "menu"),
		h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(cm.menu.open.Get(t))
		}),
		h.Aria("controls", cm.menu.menuID),
		h.OnContextMenu(func(e h.Event) {
			if e.DefaultPrevented() {
				return
			}
			e.PreventDefault()
			cm.ShowAt(e.ClientX(), e.ClientY())
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) {
				return
			}
			if cm.HandleTriggerKey(e.Key(), e.ShiftKey()) {
				e.PreventDefault()
			}
		}),
	)
}

// List returns a single composable h.Item wiring WAI-ARIA menu role,
// keyboard navigation, Escape focus restoration, and outside-click dismissal
// onto the popup menu container.
func (cm *ContextMenu) List() h.Item {
	return h.Group(
		h.ID(cm.menu.menuID),
		h.Role("menu"),
		h.Aria("labelledby", cm.menu.triggerID),
		// Why: the capture flag runs before the document-level listener below, so
		// an inside press is recorded first. Delegated stopPropagation does not
		// stop other listeners on the document, which is why it is not relied on.
		h.On("mousedown", func(e h.Event) {
			if e.Button() == 0 && cm.menu.open.Peek() {
				cm.menu.insideMouseDown.Store(true)
			}
		}, h.Capture()),
		h.On("mousedown", func(e h.Event) {
			e.StopPropagation()
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() || hasKeyModifier(e) {
				return
			}
			if cm.menu.HandleMenuKey(e.Key()) {
				e.PreventDefault()
			}
		}),
		h.OnDocument("mousedown", func(e h.Event) {
			if e.Button() != 0 {
				return
			}
			if cm.menu.insideMouseDown.Swap(false) {
				return
			}
			// The pointer moved focus to whatever was clicked, so dismiss without
			// restoring focus to the trigger, which would steal it back.
			if cm.menu.open.Peek() {
				cm.menu.Close()
			}
		}),
	)
}

// Item returns a single composable h.Item wiring WAI-ARIA menuitem
// attributes, roving tabindex, and pointer handlers for menuitem idx.
func (cm *ContextMenu) Item(idx int) h.Item {
	if idx < 0 || idx >= len(cm.menu.items) {
		return nil
	}
	return h.Group(cm.menu.Item(idx))
}
