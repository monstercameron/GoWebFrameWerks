package a11y

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// DrawerSide specifies the viewport edge from which a Drawer slides in.
type DrawerSide uint8

const (
	// DrawerLeft anchors the drawer to the left edge (sidenav).
	DrawerLeft DrawerSide = iota
	// DrawerRight anchors the drawer to the right edge (inspector/panel).
	DrawerRight
	// DrawerBottom anchors the drawer to the bottom edge (bottom sheet).
	DrawerBottom
)

// String returns the canonical drawer side identifier.
func (s DrawerSide) String() string {
	switch s {
	case DrawerLeft:
		return "left"
	case DrawerRight:
		return "right"
	case DrawerBottom:
		return "bottom"
	default:
		return "left"
	}
}

// DrawerOptions configures a headless Drawer (sidenav or bottom sheet) built on
// top of Dialog for focus trapping, background inert, scroll locking, and Escape.
type DrawerOptions struct {
	Side            DrawerSide
	InitialOpen     bool
	CloseOnBackdrop bool
	CloseOnEscape   *bool
	Title           string
	BackdropAttrs   []h.Item
	PanelAttrs      []h.Item
	OnOpenChange    func(open bool)
	// Also names elements outside the drawer that the keyboard can reach while
	// it is open; see FocusTrapOpts.Also.
	Also []*h.ElRef
}

// Drawer wraps Dialog with edge placement metadata covering left/right sidenav
// drawers and bottom sheets.
type Drawer struct {
	dialog       *Dialog
	side         DrawerSide
	defaultTitle string
}

// NewDrawer creates a new headless Drawer controller backed by NewDialog.
func NewDrawer(ctx context.Context, opts DrawerOptions) *Drawer {
	panelAttrs := make([]h.Item, 0, len(opts.PanelAttrs)+1)
	panelAttrs = append(panelAttrs, h.Data("fw-drawer-side", opts.Side.String()))
	panelAttrs = append(panelAttrs, opts.PanelAttrs...)
	dlg := NewDialog(ctx, DialogOptions{
		InitialOpen:     opts.InitialOpen,
		CloseOnBackdrop: opts.CloseOnBackdrop,
		CloseOnEscape:   opts.CloseOnEscape,
		AnnounceTitle:   opts.Title,
		BackdropAttrs:   opts.BackdropAttrs,
		PanelAttrs:      panelAttrs,
		OnOpenChange:    opts.OnOpenChange,
		Also:            opts.Also,
	})
	return &Drawer{
		dialog:       dlg,
		side:         opts.Side,
		defaultTitle: opts.Title,
	}
}

// ID returns the deterministic drawer surface element ID.
func (dr *Drawer) ID() string { return dr.dialog.ID() }

// TitleID returns the deterministic drawer title element ID.
func (dr *Drawer) TitleID() string { return dr.dialog.TitleID() }

// DescID returns the deterministic drawer description element ID.
func (dr *Drawer) DescID() string { return dr.dialog.DescID() }

// Side returns the configured drawer edge.
func (dr *Drawer) Side() DrawerSide { return dr.side }

// OpenSignal returns the reactive open-state signal.
func (dr *Drawer) OpenSignal() *rx.Signal[bool] { return dr.dialog.OpenSignal() }

// Show opens the drawer.
func (dr *Drawer) Show() { dr.dialog.Show() }

// Close closes the drawer.
func (dr *Drawer) Close() { dr.dialog.Close() }

// Toggle toggles the drawer open state.
func (dr *Drawer) Toggle() { dr.dialog.Toggle() }

// HandleKeyDown delegates keyboard handling (Escape) to the underlying Dialog.
func (dr *Drawer) HandleKeyDown(key string) bool { return dr.dialog.HandleKeyDown(key) }

// Trigger returns trigger attributes and click handler as a single h.Item.
func (dr *Drawer) Trigger() h.Item { return dr.dialog.Trigger() }

// Backdrop returns backdrop attributes and click handler as a single h.Item.
func (dr *Drawer) Backdrop() h.Item { return dr.dialog.Backdrop() }

// Panel renders the conditionally mounted drawer backdrop and surface. When
// title is empty, DrawerOptions.Title is used if configured.
func (dr *Drawer) Panel(title string, body func(ctx context.Context) h.Node, attrs ...h.Item) h.Node {
	if title == "" {
		title = dr.defaultTitle
	}
	return dr.dialog.Panel(title, body, attrs...)
}
