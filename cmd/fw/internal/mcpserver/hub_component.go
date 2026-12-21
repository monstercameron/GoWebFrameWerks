package mcpserver

import "context"

// ComponentNode is one component in the tree returned by fw_component_tree.
type ComponentNode struct {
	OwnerID uint64 `json:"ownerId"`
	Name    string `json:"name"`
	// Kind is root, page, layout, for-row, if, else, unless, switch, suspense,
	// boundary, portal, await or named.
	Kind string `json:"kind"`
	// Source is "pkg/file.go:line" of the component function.
	Source string `json:"source,omitempty"`
	// Key is the h.For row key; nil for a component that is not a list row.
	Key        *string `json:"key,omitempty"`
	Route      string  `json:"route,omitempty"`
	ChildCount int     `json:"childCount"`
	// Elements is the number of root DOM elements tagged data-fw-owner for this component.
	Elements int `json:"elements,omitempty"`
	// Match is set only when a filter was given; it is false for an ancestor kept to show the path to a match.
	Match    *bool           `json:"match,omitempty"`
	Children []ComponentNode `json:"children,omitempty"`
}

// ComponentFilter narrows fw_component_tree.
type ComponentFilter struct {
	// Name is a case-insensitive substring, or a glob when it contains * or ?.
	Name string `json:"name,omitempty"`
	// Route matches the route pattern of the page a component renders under, same syntax as Name.
	Route string `json:"route,omitempty"`
	Kind  string `json:"kind,omitempty"`
	// Key matches h.For row keys exactly.
	Key   string `json:"key,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// ComponentTree is the fw_component_tree payload.
type ComponentTree struct {
	SessionID  string          `json:"sessionId,omitempty"`
	Route      string          `json:"route"`
	Total      int             `json:"total"`
	Matched    int             `json:"matched"`
	Truncated  bool            `json:"truncated,omitempty"`
	Components []ComponentNode `json:"components"`
	Timestamp  string          `json:"timestamp,omitempty"`
}

// ComponentRef selects one component for fw_component and fw_highlight. Set one of
// OwnerID, Ref, Selector, or Name (with Key to pick one list row).
type ComponentRef struct {
	OwnerID      uint64 `json:"ownerId,omitempty"`
	Ref          string `json:"ref,omitempty"`
	Selector     string `json:"selector,omitempty"`
	Name         string `json:"name,omitempty"`
	Key          string `json:"key,omitempty"`
	MaxHTMLBytes int    `json:"maxHtmlBytes,omitempty"`
}

// ComponentRead is a signal or derived value a component reads, read without tracking.
type ComponentRead struct {
	Key      string `json:"key,omitempty"`
	Ref      string `json:"ref"`
	Kind     string `json:"kind"`
	Value    any    `json:"value,omitempty"`
	HasValue bool   `json:"hasValue"`
}

// ComponentEffect is a reactive computation a component owns.
type ComponentEffect struct {
	Name           string  `json:"name"`
	Kind           string  `json:"kind"`
	Runs           int     `json:"runs"`
	LastRunAgoMs   float64 `json:"lastRunAgoMs,omitempty"`
	LastDurationMs float64 `json:"lastDurationMs"`
}

// ComponentSource locates the component function.
type ComponentSource struct {
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
}

// Rect is a rectangle in CSS pixels.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// ComponentBox is the union bounding box of a component's root elements.
type ComponentBox struct {
	Rect
	PageX      float64 `json:"pageX"`
	PageY      float64 `json:"pageY"`
	Viewport   Size    `json:"viewport"`
	InViewport bool    `json:"inViewport"`
	Rects      []Rect  `json:"rects,omitempty"`
}

// Size is a width and height in CSS pixels.
type Size struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// ComponentDetail is the fw_component payload.
type ComponentDetail struct {
	SessionID     string            `json:"sessionId,omitempty"`
	Found         bool              `json:"found"`
	Error         string            `json:"error,omitempty"`
	Candidates    []ComponentNode   `json:"candidates,omitempty"`
	OwnerID       uint64            `json:"ownerId,omitempty"`
	ParentID      uint64            `json:"parentId,omitempty"`
	Name          string            `json:"name,omitempty"`
	Kind          string            `json:"kind,omitempty"`
	Key           *string           `json:"key,omitempty"`
	PageRoute     string            `json:"pageRoute,omitempty"`
	Source        ComponentSource   `json:"source"`
	ChildCount    int               `json:"childCount"`
	Reads         []ComponentRead   `json:"reads"`
	Effects       []ComponentEffect `json:"effects"`
	RootElements  int               `json:"rootElements"`
	HTML          string            `json:"html"`
	HTMLTruncated bool              `json:"htmlTruncated,omitempty"`
	Redactions    int               `json:"redactions,omitempty"`
	BoundingBox   *ComponentBox     `json:"boundingBox"`
	Causal        []CausalEvent     `json:"causal"`
	// Screenshot is a base64 PNG cropped to BoundingBox; set only when the hub implements ComponentScreenshotHub.
	Screenshot string `json:"screenshot,omitempty"`
	// Accessibility is Chrome's accessibility subtree for the component; set only when the hub implements ComponentA11yHub.
	Accessibility any `json:"accessibility,omitempty"`
	// Unavailable names each requested capture the session cannot provide and why,
	// for example {"screenshot":"requires managed session"}.
	Unavailable map[string]string `json:"unavailable,omitempty"`
	Route       string            `json:"route,omitempty"`
	Timestamp   string            `json:"timestamp,omitempty"`
}

// HighlightRequest is the fw_highlight input: a ComponentRef plus display options.
type HighlightRequest struct {
	ComponentRef
	// DurationMs keeps the outline for this long (default 3000, 0 until cleared).
	DurationMs *int   `json:"durationMs,omitempty"`
	Label      string `json:"label,omitempty"`
	// Scroll scrolls the component into view first (default true).
	Scroll *bool `json:"scroll,omitempty"`
	// Clear removes the current outline instead of drawing one.
	Clear bool `json:"clear,omitempty"`
}

// HighlightResult is the fw_highlight payload.
type HighlightResult struct {
	SessionID    string          `json:"sessionId,omitempty"`
	Highlighted  bool            `json:"highlighted"`
	Cleared      bool            `json:"cleared,omitempty"`
	Error        string          `json:"error,omitempty"`
	Candidates   []ComponentNode `json:"candidates,omitempty"`
	OwnerID      uint64          `json:"ownerId,omitempty"`
	Name         string          `json:"name,omitempty"`
	Rects        []Rect          `json:"rects,omitempty"`
	DurationMs   int             `json:"durationMs,omitempty"`
	RootElements int             `json:"rootElements,omitempty"`
}

// AgentComponentHub is the optional RuntimeHub capability behind fw_component_tree,
// fw_component and fw_highlight. It needs only the page's dev client, no browser protocol.
type AgentComponentHub interface {
	ComponentTree(ctx context.Context, sessionID string, filter ComponentFilter) (ComponentTree, error)
	Component(ctx context.Context, sessionID string, ref ComponentRef) (ComponentDetail, error)
	Highlight(ctx context.Context, sessionID string, req HighlightRequest) (HighlightResult, error)
}

// ComponentScreenshotHub is the extension point through which a hub that owns a
// managed browser session (Chrome DevTools Protocol, issue 136) supplies the
// cropped screenshot of fw_component. A hub that lacks it leaves the screenshot out.
type ComponentScreenshotHub interface {
	// ComponentScreenshot returns a base64 PNG of clip, in page CSS pixels, from the session.
	ComponentScreenshot(ctx context.Context, sessionID string, clip ComponentBox) (string, error)
}

// ComponentA11yHub is the extension point through which a hub that owns a managed
// browser session supplies Chrome's accessibility subtree (issue 139) for the
// element carrying data-fw-owner="ownerID".
type ComponentA11yHub interface {
	ComponentAccessibility(ctx context.Context, sessionID string, ownerID uint64) (any, error)
}
