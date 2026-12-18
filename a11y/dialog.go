package a11y

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// DialogOptions configures a headless WAI-ARIA APG Dialog controller.
type DialogOptions struct {
	// InitialOpen sets whether the dialog starts open.
	InitialOpen bool
	// CloseOnEscape closes the dialog when Escape is pressed. Defaults to true.
	CloseOnEscape *bool
	// CloseOnBackdrop closes the dialog when the backdrop element is clicked.
	CloseOnBackdrop bool
	// Modal sets aria-modal="true", marks background siblings inert (with
	// aria-hidden="true"), and locks document scroll while trapped unless
	// explicitly opted out. Defaults to true.
	Modal *bool
	// DisableInertBackground opts out of marking background sibling subtrees
	// inert/aria-hidden while a modal dialog is open.
	DisableInertBackground bool
	// DisableScrollLock opts out of locking document scroll while a modal
	// dialog is open.
	DisableScrollLock bool
	// OnOpenChange is invoked whenever the dialog transitions between open and closed.
	OnOpenChange func(open bool)
	// AnnounceTitle, when non-empty, is announced via Announce(..., Polite) when opened.
	AnnounceTitle string
	// InitialFocus, when non-nil and mounted inside the dialog, receives focus
	// first when the dialog opens (e.g., the Cancel / least-destructive button).
	// Falls back to the first tabbable element or dialog container when nil or unmounted.
	InitialFocus *h.ElRef
	// BackdropAttrs specifies optional attributes applied to the backdrop
	// element rendered by Panel.
	BackdropAttrs []h.Item
	// PanelAttrs specifies optional attributes applied to the dialog surface
	// element rendered by Panel.
	PanelAttrs []h.Item
}

// Dialog manages headless WAI-ARIA APG state, IDs, attributes, keyboard
// handling, and focus trapping for a dialog widget without any CSS styling.
type Dialog struct {
	ctx                    context.Context
	id                     string
	titleID                string
	descID                 string
	open                   *rx.Signal[bool]
	closeOnEscape          bool
	closeOnBackdrop        bool
	modal                  bool
	disableInertBackground bool
	disableScrollLock      bool
	onOpenChange           func(open bool)
	announceTitle          string
	initialFocus           *h.ElRef
	backdropAttrs          []h.Item
	panelAttrs             []h.Item

	mu          sync.Mutex
	trapRelease func()
	fallbackEl  *h.ElRef
	fallbackCtx context.Context
}

// NewDialog creates a new headless Dialog controller with deterministic IDs
// derived from ctx via UseID.
func NewDialog(ctx context.Context, opts DialogOptions) *Dialog {
	id := UseID(ctx, "dialog")
	var backdropAttrs []h.Item
	if len(opts.BackdropAttrs) > 0 {
		backdropAttrs = make([]h.Item, len(opts.BackdropAttrs))
		copy(backdropAttrs, opts.BackdropAttrs)
	}
	var panelAttrs []h.Item
	if len(opts.PanelAttrs) > 0 {
		panelAttrs = make([]h.Item, len(opts.PanelAttrs))
		copy(panelAttrs, opts.PanelAttrs)
	}
	return &Dialog{
		ctx:                    ctx,
		id:                     id,
		titleID:                id + "-title",
		descID:                 id + "-desc",
		open:                   rx.New(opts.InitialOpen),
		closeOnEscape:          boolOrDefault(opts.CloseOnEscape, true),
		closeOnBackdrop:        opts.CloseOnBackdrop,
		modal:                  boolOrDefault(opts.Modal, true),
		disableInertBackground: opts.DisableInertBackground,
		disableScrollLock:      opts.DisableScrollLock,
		onOpenChange:           opts.OnOpenChange,
		announceTitle:          opts.AnnounceTitle,
		initialFocus:           opts.InitialFocus,
		backdropAttrs:          backdropAttrs,
		panelAttrs:             panelAttrs,
	}
}

// Open returns the reactive open-state signal.
func (d *Dialog) Open() *rx.Signal[bool] { return d.open }

// ID returns the deterministic dialog element ID.
func (d *Dialog) ID() string { return d.id }

// TitleID returns the deterministic dialog title element ID.
func (d *Dialog) TitleID() string { return d.titleID }

// DescID returns the deterministic dialog description element ID.
func (d *Dialog) DescID() string { return d.descID }

// Show opens the dialog.
func (d *Dialog) Show() { d.setOpen(true) }

// Close closes the dialog and releases any unmanaged focus trap.
func (d *Dialog) Close() { d.setOpen(false) }

// Toggle toggles the dialog's open state.
func (d *Dialog) Toggle() { d.setOpen(!d.open.Peek()) }

func (d *Dialog) setOpen(next bool) {
	if d.open.Peek() == next {
		return
	}
	d.open.Set(next)
	if next {
		d.armFallbackTrap()
		if d.announceTitle != "" {
			Announce(d.ctx, d.announceTitle, Polite)
		}
	} else {
		d.releaseFallbackTrap()
	}
	if d.onOpenChange != nil {
		d.onOpenChange(next)
	}
}

func (d *Dialog) trapOpts() FocusTrapOpts {
	opts := FocusTrapOpts{
		RestoreFocus:    true,
		InertBackground: d.modal && !d.disableInertBackground,
		LockScroll:      d.modal && !d.disableScrollLock,
		InitialFocus:    d.initialFocus,
	}
	if d.closeOnEscape {
		opts.OnEscape = d.Close
	}
	return opts
}

func (d *Dialog) setFallbackMount(ctx context.Context, el *h.ElRef) {
	d.mu.Lock()
	d.fallbackCtx = ctx
	d.fallbackEl = el
	d.mu.Unlock()
}

func (d *Dialog) clearFallbackMount(el *h.ElRef) {
	d.mu.Lock()
	if el == nil || d.fallbackEl == el {
		d.fallbackEl = nil
		d.fallbackCtx = nil
	}
	rel := d.trapRelease
	d.trapRelease = nil
	d.mu.Unlock()
	if rel != nil {
		rel()
	}
}

func (d *Dialog) armFallbackTrap() {
	d.mu.Lock()
	el := d.fallbackEl
	trapCtx := d.fallbackCtx
	d.mu.Unlock()
	if el == nil {
		return
	}
	if !el.IsConnected() {
		d.clearFallbackMount(el)
		return
	}
	d.setFallbackTrap(FocusTrap(trapCtx, el, d.trapOpts()))
}

func (d *Dialog) setFallbackTrap(release func()) {
	d.mu.Lock()
	prev := d.trapRelease
	d.trapRelease = release
	d.mu.Unlock()
	if prev != nil {
		prev()
	}
}

func (d *Dialog) releaseFallbackTrap() {
	d.mu.Lock()
	rel := d.trapRelease
	d.trapRelease = nil
	d.mu.Unlock()
	if rel != nil {
		rel()
	}
}

// HandleKeyDown processes a keyboard key name for the dialog and reports
// whether the key was handled.
func (d *Dialog) HandleKeyDown(key string) bool {
	if !d.open.Peek() {
		return false
	}
	if key == "Escape" && d.closeOnEscape {
		d.Close()
		return true
	}
	return false
}

// TriggerAttrs returns WAI-ARIA attributes and click handler for the trigger element.
//
// Deprecated: Use Trigger, which returns a single h.Item for inline composition.
// Retained for v1.x compatibility; scheduled for removal in v2.
func (d *Dialog) TriggerAttrs() []h.Item {
	return []h.Item{
		h.Aria("haspopup", "dialog"),
		h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(d.open.Get(t))
		}),
		h.Aria("controls", d.id),
		h.On("click", func(_ h.Event) {
			d.Toggle()
		}),
	}
}

// Trigger returns TriggerAttrs grouped into a single composable h.Item.
func (d *Dialog) Trigger() h.Item {
	return h.Items(d.TriggerAttrs()...)
}

// DialogAttrs returns WAI-ARIA attributes, keyboard handler, and focus
// trap/restore mount hook for the dialog surface element.
//
// Deprecated: Use Dialog, which returns a single h.Item for inline composition.
// Retained for v1.x compatibility; scheduled for removal in v2.
func (d *Dialog) DialogAttrs() []h.Item {
	return []h.Item{
		h.ID(d.id),
		h.Role("dialog"),
		h.Aria("modal", boolStr(d.modal)),
		h.Aria("labelledby", d.titleID),
		h.Aria("describedby", d.descID),
		h.TabIndex(-1),
		h.On("click", func(e h.Event) {
			e.StopPropagation()
		}),
		h.OnKeyDown(func(e h.Event) {
			if e.DefaultPrevented() {
				return
			}
			if d.HandleKeyDown(e.Key()) {
				e.PreventDefault()
			}
		}),
		h.OnMount(func(mountCtx context.Context, el *h.ElRef) {
			trapOpts := d.trapOpts()
			if parentOwner, ok := rx.OwnerFromContext(mountCtx); ok {
				d.clearFallbackMount(nil)
				rx.WatchSync(mountCtx, func(t *rx.Track) {
					if !d.open.Get(t) {
						return
					}
					trapOwner := parentOwner.NewChild()
					trapCtx := rx.WithOwner(mountCtx, trapOwner)
					release := FocusTrap(trapCtx, el, trapOpts)
					t.OnCleanup(func() {
						release()
						trapOwner.Dispose()
					})
				})
				return
			}
			trapCtx := mountCtx
			if trapCtx == nil {
				trapCtx = d.ctx
			}
			d.setFallbackMount(trapCtx, el)
			if owner, ok := rx.OwnerFromContext(trapCtx); ok {
				owner.OnCleanup(func() {
					d.clearFallbackMount(el)
				})
			}
			if d.open.Peek() {
				d.armFallbackTrap()
			}
		}),
	}
}

// Dialog returns DialogAttrs grouped into a single composable h.Item.
func (d *Dialog) Dialog() h.Item {
	return h.Items(d.DialogAttrs()...)
}

// TitleAttrs returns attributes linking the dialog title element via aria-labelledby.
//
// Deprecated: Use Title, which returns a single h.Item for inline composition.
// Retained for v1.x compatibility; scheduled for removal in v2.
func (d *Dialog) TitleAttrs() []h.Item {
	return []h.Item{
		h.ID(d.titleID),
	}
}

// Title returns TitleAttrs grouped into a single composable h.Item.
func (d *Dialog) Title() h.Item {
	return h.Items(d.TitleAttrs()...)
}

// DescAttrs returns attributes linking the dialog description element via aria-describedby.
//
// Deprecated: Use Desc, which returns a single h.Item for inline composition.
// Retained for v1.x compatibility; scheduled for removal in v2.
func (d *Dialog) DescAttrs() []h.Item {
	return []h.Item{
		h.ID(d.descID),
	}
}

// Desc returns DescAttrs grouped into a single composable h.Item.
func (d *Dialog) Desc() h.Item {
	return h.Items(d.DescAttrs()...)
}

// BackdropAttrs returns attributes and click-to-close handler (when enabled)
// for the dialog backdrop element.
//
// Deprecated: Use Backdrop, which returns a single h.Item for inline composition.
// Retained for v1.x compatibility; scheduled for removal in v2.
func (d *Dialog) BackdropAttrs() []h.Item {
	if !d.closeOnBackdrop {
		return nil
	}
	return []h.Item{
		h.On("click", func(_ h.Event) {
			d.Close()
		}),
	}
}

// Backdrop returns BackdropAttrs grouped into a single composable h.Item.
func (d *Dialog) Backdrop() h.Item {
	return h.Items(d.BackdropAttrs()...)
}

// Panel renders a conditionally mounted WAI-ARIA dialog backdrop and surface
// whenever the dialog is open. When title is non-empty, an <h2> carrying
// d.Title() is rendered before body(ctx). Any panelAttrs are merged after
// DialogOptions.PanelAttrs onto the dialog surface element.
func (d *Dialog) Panel(title string, body func(ctx context.Context) h.Node, panelAttrs ...h.Item) h.Node {
	backdropAttrsCopy := make([]h.Item, len(d.backdropAttrs))
	copy(backdropAttrsCopy, d.backdropAttrs)
	panelAttrsCopy := make([]h.Item, 0, len(d.panelAttrs)+len(panelAttrs))
	panelAttrsCopy = append(panelAttrsCopy, d.panelAttrs...)
	panelAttrsCopy = append(panelAttrsCopy, panelAttrs...)

	return h.If(d.open.Get, func(innerCtx context.Context) h.Node {
		dialogItems := make([]h.Item, 0, 1+len(panelAttrsCopy)+2)
		dialogItems = append(dialogItems, d.Dialog())
		dialogItems = append(dialogItems, panelAttrsCopy...)
		if title != "" {
			dialogItems = append(dialogItems, h.H2(d.Title(), h.T(title)))
		}
		if body != nil {
			if node := body(innerCtx); node != nil {
				dialogItems = append(dialogItems, node)
			}
		}
		backdropItems := make([]h.Item, 0, 1+len(backdropAttrsCopy)+1)
		backdropItems = append(backdropItems, d.Backdrop())
		backdropItems = append(backdropItems, backdropAttrsCopy...)
		backdropItems = append(backdropItems, h.Div(dialogItems...))
		return h.Div(backdropItems...)
	})
}

func boolOrDefault(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func hasKeyModifier(e h.Event) bool {
	return e.CtrlKey() || e.MetaKey() || e.AltKey()
}
