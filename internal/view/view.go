// Package view defines the sealed internal UI descriptor types shared across
// h, css, head, anim, router, and app without exposing raw class-string escape
// hatches or creating circular imports.
package view

import (
	"context"
	"time"
)

// Item is the sealed interface implemented by elements, text, typed attributes,
// typed CSS items, event handlers, refs, head directives, and control flow.
type Item interface {
	isViewItem()
}

// Node is a mountable UI node (a subset of Item).
type Node interface {
	Item
	isViewNode()
}

// TrackGetter abstracts reactive getters without creating an import cycle
// between internal/view and rx. Callers in rx/h/css pass concrete *rx.Track
// wrapped via TrackToken.
type TrackToken any

// Attr is a static attribute applied once on element creation.
type Attr struct {
	Name              string
	Value             string
	Bool              bool
	Set               bool
	BypassURLSanitize bool
}

func (Attr) isViewItem() {}

// DynamicAttr updates a single string attribute atomically.
type DynamicAttr struct {
	Name      string
	Eval      func(t TrackToken) string
	KeepEmpty bool
}

func (DynamicAttr) isViewItem() {}

// DynamicBoolAttr toggles a single boolean attribute/property atomically.
type DynamicBoolAttr struct {
	Name string
	Eval func(t TrackToken) bool
}

func (DynamicBoolAttr) isViewItem() {}

// BindValueItem implements IME-safe two-way controlled <input>/<textarea> binding.
type BindValueItem struct {
	Read  func(t TrackToken) string
	Write func(string)
	Peek  func() string
}

func (BindValueItem) isViewItem() {}

// BindCheckedItem implements two-way controlled checkbox binding.
type BindCheckedItem struct {
	Read  func(t TrackToken) bool
	Write func(bool)
	Peek  func() bool
}

func (BindCheckedItem) isViewItem() {}

// BindSelectItem implements post-option-sync <select> binding.
type BindSelectItem struct {
	Read  func(t TrackToken) string
	Write func(string)
	Peek  func() string
}

func (BindSelectItem) isViewItem() {}

// BindFilesItem attaches a file-input change listener without importing web/device in h.
type BindFilesItem struct {
	OnFiles func(rawFileList any)
}

func (BindFilesItem) isViewItem() {}

// StyleRuleEntry represents one compiled CSS rule ready for a @layer block.
type StyleRuleEntry struct {
	Hash  string // 64-bit hex hash (e.g. "fw-a1b2c3d4e5f60718")
	Layer string // e.g. "fw-base", "fw-base-state", "fw-when", "fw-when-state", "fw-disabled"
	CSS   string // Complete CSS rule text (selector + declarations)
}

// StyleItem is satisfied by static typed CSS sheets (css.Sheet).
type StyleItem interface {
	Item
	StyleClassName() string
	StyleEntries() []StyleRuleEntry
}

// StaticStyle is a concrete StyleItem embedding compiled layer entries.
type StaticStyle struct {
	ClassName string
	Entries   []StyleRuleEntry
}

func (StaticStyle) isViewItem() {}

// StyleClassName returns the generated class name for the style.
func (s StaticStyle) StyleClassName() string { return s.ClassName }

// StyleEntries returns the rule entries of the style.
func (s StaticStyle) StyleEntries() []StyleRuleEntry { return s.Entries }

// DynamicStyleItem toggles a compiled @layer fw-when class atomically.
type DynamicStyleItem struct {
	ClassName string
	Entries   []StyleRuleEntry
	When      func(t TrackToken) bool
}

func (DynamicStyleItem) isViewItem() {}

// DynamicCSSVarItem updates a single CSS custom property atomically.
// On SSR, emitted into <style data-fw-css> keyed by [data-fw="N"]{--var:val}.
type DynamicCSSVarItem struct {
	VarName string
	Eval    func(t TrackToken) string
}

func (DynamicCSSVarItem) isViewItem() {}

// ExternalClassItem is the auditable escape hatch (css.UnsafeExternalClass).
type ExternalClassItem struct {
	ClassName string
}

func (ExternalClassItem) isViewItem() {}

// EventData holds a synchronous snapshot of a browser DOM event.
type EventData struct {
	Type    string
	Value   string
	Checked bool
	// Open is the target's open state for toggle events (<details>, <dialog>).
	// It is meaningful only when HasOpen is set.
	Open bool
	// HasOpen reports that the target exposes a boolean open property, which
	// separates a closed disclosure from an event that carries no open state.
	HasOpen     bool
	Key         string
	Code        string
	Repeat      bool
	IsComposing bool
	// TargetEditable reports whether the event target is a text-entry control
	// (input, textarea, select) or lies inside a contenteditable host. Only set
	// on keyboard events by the js/wasm snapshot.
	TargetEditable bool
	CtrlKey        bool
	MetaKey        bool
	ShiftKey       bool
	AltKey         bool
	Button         int
	Buttons        int
	Detail         int
	ClientX        float64
	ClientY        float64
	PageX          float64
	PageY          float64
	ScreenX        float64
	ScreenY        float64
	OffsetX        float64
	OffsetY        float64
	MovementX      float64
	MovementY      float64
	PointerID      int
	PointerType    string
	Pressure       float64
	DeltaX         float64
	DeltaY         float64
	DeltaZ         float64
	DeltaMode      int
	TouchCount     int
	DataText       string
	// InputData and InputType are what a native-side harness set for input and
	// beforeinput events. On js/wasm h.Event reads them from RawVal on demand.
	InputData  string
	InputType  string
	FilesCount int
	// DataTypes is what a native-side harness set as dataTransfer.types, comma
	// separated. On js/wasm h.Event reads the types from RawVal on demand.
	DataTypes        string
	ScrollTop        float64
	ScrollLeft       float64
	PropertyName     string
	AnimationName    string
	DefaultPrevented bool
	PreventFn        func()
	StopFn           func()
	// DropEffectFn records h.Event.SetDropEffect in a native-side harness. On
	// js/wasm h.Event writes to RawVal instead.
	DropEffectFn func(effect string)
	RawVal       any // js.Value on js/wasm; nil on !wasm
}

// EventHandler attaches a DOM event listener with synchronous options.
type EventHandler struct {
	Event       string
	Fn          func(EventData)
	Prevent     bool
	Stop        bool
	Passive     bool
	Capture     bool
	Debounce    time.Duration
	Throttle    time.Duration
	LeadingOnly bool
}

func (EventHandler) isViewItem() {}

// GlobalEventHandler attaches a document- or window-level DOM event listener
// scoped to the enclosing element's reactive Owner lifetime.
//
// It needs no element, so it works in a fragment too. OnAttach, when set, runs
// with the mount context once the listener is attached.
type GlobalEventHandler struct {
	Target   string // "document" or "window"
	Handler  EventHandler
	OnAttach func(ctx context.Context)
}

func (GlobalEventHandler) isViewItem() {}

// ItemGroup composes multiple Item descriptors into a single Item that element
// builders flatten automatically.
type ItemGroup struct {
	Items []Item
}

func (ItemGroup) isViewItem() {}

// Rect describes an element's bounding client rectangle.
type Rect struct {
	Top, Left, Right, Bottom, Width, Height float64
}

// ScrollOpts configures ElRef.ScrollIntoView.
type ScrollOpts struct {
	Behavior string
	Block    string
	Inline   string
}

// ElementHandle is the platform-bound backing handle for h.ElRef.
type ElementHandle interface {
	Focus()
	Blur()
	ScrollIntoView(ScrollOpts)
	ShowModal()
	Close()
	Select()
	BoundingRect() Rect
	IsConnected() bool
	RawJS() (any, bool)
}

// ScrollHandle exposes metrics and position for an element's own scroll box.
// It is optional so existing ElementHandle implementations remain compatible.
type ScrollHandle interface {
	ScrollTop() float64
	ClientHeight() float64
	ScrollHeight() float64
	SetScrollTop(float64)
}

// RefBinding binds a mounted DOM element into an *ElRef target.
type RefBinding struct {
	Bind func(ElementHandle)
}

func (RefBinding) isViewItem() {}

// MountHook runs post-mount with the owning scope ctx and element handle.
type MountHook struct {
	Fn func(ctx context.Context, handle ElementHandle)
}

func (MountHook) isViewItem() {}

// Document attribute directive kinds carried by HeadDirective. They target the
// html and body elements rather than <head>.
const (
	HTMLAttrKind = "htmlAttr"
	BodyAttrKind = "bodyAttr"
)

// HeadDirective carries a <head> tag collected during SSR Pass 1 and synced on CSR.
type HeadDirective struct {
	Kind  string // "title", "titleTemplate", "bindTitle", "meta", "property", "canonical", "jsonld", HTMLAttrKind, BodyAttrKind
	Key   string
	Value string
	Eval  func(t TrackToken) string
}

func (HeadDirective) isViewItem() {}

// ElementNode describes an HTML or SVG element and its sealed items.
type ElementNode struct {
	Tag     string
	Items   []Item
	SafeTag bool
}

func (*ElementNode) isViewItem() {}
func (*ElementNode) isViewNode() {}

// TextNode describes a static text node.
type TextNode struct {
	Content string
}

func (TextNode) isViewItem() {}
func (TextNode) isViewNode() {}

// RawHTMLNode renders pre-sanitized HTML (created solely via h.RawHTML(sanitize.SafeHTML)).
type RawHTMLNode struct {
	HTML string
}

func (RawHTMLNode) isViewItem() {}
func (RawHTMLNode) isViewNode() {}

// BindTextNode binds a reactive string directly to one DOM Text node.
type BindTextNode struct {
	Eval func(t TrackToken) string
}

func (*BindTextNode) isViewItem() {}
func (*BindTextNode) isViewNode() {}

// BindIntNode binds a reactive int directly to one DOM Text node with minimal allocations.
type BindIntNode struct {
	Eval func(t TrackToken) int
}

func (*BindIntNode) isViewItem() {}
func (*BindIntNode) isViewNode() {}

// CondNode lazily mounts/unmounts branches with isolated cancellable Owners.
type CondNode struct {
	When      func(t TrackToken) bool
	Then      func(ctx context.Context) Node
	Otherwise func(ctx context.Context) Node
}

func (*CondNode) isViewItem() {}
func (*CondNode) isViewNode() {}

// SwitchNode lazily mounts the matching branch of a comparable target.
type SwitchNode struct {
	Eval func(t TrackToken) (branchIndex int, render func(ctx context.Context) Node)
	// Outlet marks a router layout outlet slot. It emits <!--$o-->/<!--/$o-->
	// markers without consuming or forking SSR scope indices so adding persistent
	// layouts never shifts scope numbering inside pages.
	Outlet bool
	// OnOutletMount, when non-nil on an Outlet SwitchNode, runs when the outlet
	// mounts or hydrates and returns a cleanup run when it unmounts.
	OnOutletMount func() func()
	// OutletBranchContext, when non-nil on an Outlet SwitchNode, adjusts the
	// mount/hydrate context for the outlet's current branch so nested layouts
	// keep persistent-layout listeners active while leaf KeepAlive pages are
	// gated by ActiveGuard.
	OutletBranchContext func(context.Context) context.Context
}

func (*SwitchNode) isViewItem() {}
func (*SwitchNode) isViewNode() {}

// ForRow describes one keyed row for reconciliation.
type ForRow struct {
	Key    string
	Render func(rowCtx context.Context) Node
}

// ForCursor is a zero-per-row-closure snapshot cursor for fast list reconciliation.
type ForCursor interface {
	Len() int
	Key(i int) string
	Render(i int, rowCtx context.Context) Node
}

// ForNode reconciles a keyed list using LIS minimal DOM moves.
type ForNode struct {
	// Rows tracks structural list order changes and returns current keys + row builders.
	Rows func(t TrackToken) []ForRow

	// RowsFast is an optional zero-closure fast path preferred by DOM reconcilers.
	RowsFast func(t TrackToken) ForCursor

	// Optional hooks used by anim.ForFLIP for 4-phase batched FLIP animations.
	BeforeReorder func()
	AfterReorder  func()
	OnRowMount    func(key string, el ElementHandle)
	OnRowExit     func(key string, el ElementHandle, done func()) bool
}

func (*ForNode) isViewItem() {}
func (*ForNode) isViewNode() {}

// AwaitNode coordinates with the nearest enclosing SuspenseNode.
type AwaitNode struct {
	// Poll checks resource readiness; returns (ready, err, node).
	Poll func(ctx context.Context, t TrackToken) (ready bool, err error, node Node)
	Key  string
}

func (*AwaitNode) isViewItem() {}
func (*AwaitNode) isViewNode() {}

// SuspenseNode renders Fallback while descendant AwaitNodes are pending.
type SuspenseNode struct {
	Fallback Node
	Child    func(ctx context.Context) Node
}

func (*SuspenseNode) isViewItem() {}
func (*SuspenseNode) isViewNode() {}

// ErrorBoundaryNode catches panics and escalated errors from its child Owner subtree.
type ErrorBoundaryNode struct {
	Fallback func(err error, reset func()) Node
	Child    func(ctx context.Context) Node
}

func (*ErrorBoundaryNode) isViewItem() {}
func (*ErrorBoundaryNode) isViewNode() {}

// PortalNode renders Child into targetSelector on CSR (and optional PortalSlot on SSR).
type PortalNode struct {
	TargetSelector string
	Child          func(ctx context.Context) Node
}

func (*PortalNode) isViewItem() {}
func (*PortalNode) isViewNode() {}

// PortalSlotNode marks an SSR-capable portal target element in DocumentFunc.
type PortalSlotNode struct {
	ID string
}

func (*PortalSlotNode) isViewItem() {}
func (*PortalSlotNode) isViewNode() {}

// FragmentNode groups multiple Items/Nodes without adding a wrapper DOM element.
type FragmentNode struct {
	Items []Item
}

func (*FragmentNode) isViewItem() {}
func (*FragmentNode) isViewNode() {}

// NoneNode renders nothing.
type NoneNode struct{}

func (NoneNode) isViewItem() {}
func (NoneNode) isViewNode() {}
