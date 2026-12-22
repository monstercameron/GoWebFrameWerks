package a11y

import (
	"context"
	"maps"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TreeNode describes a node in a headless WAI-ARIA TreeView hierarchy.
type TreeNode struct {
	ID       string
	Label    string
	Children []TreeNode
	Disabled bool
}

// TreeOptions configures a headless WAI-ARIA APG TreeView controller.
type TreeOptions struct {
	Nodes           []TreeNode
	MultiSelect     bool
	InitialExpanded []string
	InitialSelected []string
	Label           string
	OnSelect        func(id string, selected bool)
	OnToggle        func(id string, expanded bool)
}

type indexedTreeNode struct {
	node   TreeNode
	parent string
	level  int
}

// TreeView manages headless WAI-ARIA APG tree state, expand/collapse,
// single or multi-selection, roving tabindex, and keyboard navigation.
type TreeView struct {
	id          string
	label       string
	nodes       []TreeNode
	multiSelect bool
	expanded    *rx.Signal[map[string]bool]
	selected    *rx.Signal[map[string]bool]
	focused     *rx.Signal[string]
	index       map[string]indexedTreeNode
	nodeRefs    map[string]*h.ElRef
	onSelect    func(id string, selected bool)
	onToggle    func(id string, expanded bool)
}

func cloneTreeNodes(src []TreeNode) []TreeNode {
	if len(src) == 0 {
		return nil
	}
	out := make([]TreeNode, len(src))
	for i, n := range src {
		out[i] = TreeNode{
			ID:       n.ID,
			Label:    n.Label,
			Disabled: n.Disabled,
			Children: cloneTreeNodes(n.Children),
		}
	}
	return out
}

func cloneBoolMap(src map[string]bool) map[string]bool {
	out := make(map[string]bool, len(src))
	for k, v := range src {
		if v {
			out[k] = true
		}
	}
	return out
}

// NewTreeView creates a new headless TreeView controller with deterministic IDs
// derived from ctx via UseID.
func NewTreeView(ctx context.Context, opts TreeOptions) *TreeView {
	nodes := cloneTreeNodes(opts.Nodes)
	idx := make(map[string]indexedTreeNode)
	var walk func(list []TreeNode, parent string, level int)
	walk = func(list []TreeNode, parent string, level int) {
		for _, n := range list {
			idx[n.ID] = indexedTreeNode{node: n, parent: parent, level: level}
			if len(n.Children) > 0 {
				walk(n.Children, n.ID, level+1)
			}
		}
	}
	walk(nodes, "", 1)

	exp := make(map[string]bool, len(opts.InitialExpanded))
	for _, id := range opts.InitialExpanded {
		if entry, ok := idx[id]; ok && len(entry.node.Children) > 0 {
			exp[id] = true
		}
	}
	sel := make(map[string]bool, len(opts.InitialSelected))
	for _, id := range opts.InitialSelected {
		if entry, ok := idx[id]; ok && !entry.node.Disabled {
			sel[id] = true
			if !opts.MultiSelect {
				break
			}
		}
	}

	initialFocus := ""
	if len(nodes) > 0 {
		initialFocus = nodes[0].ID
	}

	return &TreeView{
		id:          UseID(ctx, "tree"),
		label:       opts.Label,
		nodes:       nodes,
		multiSelect: opts.MultiSelect,
		expanded:    rx.NewEqual(exp, maps.Equal),
		selected:    rx.NewEqual(sel, maps.Equal),
		focused:     rx.New(initialFocus),
		index:       idx,
		nodeRefs:    make(map[string]*h.ElRef, len(idx)),
		onSelect:    opts.OnSelect,
		onToggle:    opts.OnToggle,
	}
}

// ID returns the deterministic tree container element ID.
func (tv *TreeView) ID() string { return tv.id }

// NodeID returns the deterministic element ID for tree node id.
func (tv *TreeView) NodeID(id string) string { return tv.id + "-node-" + id }

// FocusedIDSignal returns the reactive focused node ID signal for roving tabindex.
func (tv *TreeView) FocusedIDSignal() *rx.Signal[string] { return tv.focused }

// FocusedID returns the current focused and subscribes the track to its changes. FocusedIDSignal returns the writable signal.
func (tv *TreeView) FocusedID(t *rx.Track) string {
	return tv.FocusedIDSignal().Get(t)
}

// IsExpanded reports whether node id is currently expanded.
func (tv *TreeView) IsExpanded(t *rx.Track, id string) bool {
	return tv.expanded.Get(t)[id]
}

// IsSelected reports whether node id is currently selected.
func (tv *TreeView) IsSelected(t *rx.Track, id string) bool {
	return tv.selected.Get(t)[id]
}

// Toggle toggles the expanded state of node id when it has children and returns
// the resulting expanded state.
func (tv *TreeView) Toggle(id string) bool {
	entry, ok := tv.index[id]
	if !ok || len(entry.node.Children) == 0 {
		return false
	}
	next := cloneBoolMap(tv.expanded.Peek())
	isExp := !next[id]
	if isExp {
		next[id] = true
	} else {
		delete(next, id)
	}
	tv.expanded.Set(next)
	if tv.onToggle != nil {
		tv.onToggle(id, isExp)
	}
	return isExp
}

// Select selects (or toggles in MultiSelect mode) node id and returns its new
// selected state.
func (tv *TreeView) Select(id string) bool {
	entry, ok := tv.index[id]
	if !ok || entry.node.Disabled {
		return false
	}
	var next map[string]bool
	var isSel bool
	if tv.multiSelect {
		next = cloneBoolMap(tv.selected.Peek())
		isSel = !next[id]
		if isSel {
			next[id] = true
		} else {
			delete(next, id)
		}
	} else {
		next = map[string]bool{id: true}
		isSel = true
	}
	tv.focused.Set(id)
	tv.selected.Set(next)
	if tv.onSelect != nil {
		tv.onSelect(id, isSel)
	}
	return isSel
}

func (tv *TreeView) visibleOrder(exp map[string]bool) []string {
	out := make([]string, 0, len(tv.index))
	var walk func(list []TreeNode)
	walk = func(list []TreeNode) {
		for _, n := range list {
			out = append(out, n.ID)
			if len(n.Children) > 0 && exp[n.ID] {
				walk(n.Children)
			}
		}
	}
	walk(tv.nodes)
	return out
}

func (tv *TreeView) focusNode(id string) {
	if id == "" {
		return
	}
	tv.focused.Set(id)
	if ref := tv.nodeRefs[id]; ref != nil && ref.IsConnected() {
		ref.Focus()
	}
}

func (tv *TreeView) ensureRef(id string) *h.ElRef {
	ref := tv.nodeRefs[id]
	if ref == nil {
		ref = &h.ElRef{}
		tv.nodeRefs[id] = ref
	}
	return ref
}

// HandleKeyDown processes WAI-ARIA tree keyboard navigation (ArrowUp/Down/Left/
// Right, Home/End, Enter/Space) and reports whether the key was handled.
func (tv *TreeView) HandleKeyDown(key string) bool {
	exp := tv.expanded.Peek()
	vis := tv.visibleOrder(exp)
	if len(vis) == 0 {
		return false
	}
	curIdx := 0
	curID := tv.focused.Peek()
	for i, id := range vis {
		if id == curID {
			curIdx = i
			break
		}
	}
	curID = vis[curIdx]
	entry := tv.index[curID]

	switch key {
	case "ArrowDown":
		if curIdx+1 < len(vis) {
			tv.focusNode(vis[curIdx+1])
		}
		return true
	case "ArrowUp":
		if curIdx-1 >= 0 {
			tv.focusNode(vis[curIdx-1])
		}
		return true
	case "ArrowRight":
		if len(entry.node.Children) > 0 {
			if !exp[curID] {
				tv.Toggle(curID)
			} else {
				tv.focusNode(entry.node.Children[0].ID)
			}
		}
		return true
	case "ArrowLeft":
		if len(entry.node.Children) > 0 && exp[curID] {
			tv.Toggle(curID)
		} else if entry.parent != "" {
			tv.focusNode(entry.parent)
		}
		return true
	case "Home":
		tv.focusNode(vis[0])
		return true
	case "End":
		tv.focusNode(vis[len(vis)-1])
		return true
	case "Enter", " ", "Space":
		tv.Select(curID)
		return true
	default:
		return false
	}
}

// Tree returns a single composable h.Item for the role="tree" container.
func (tv *TreeView) Tree() h.Item {
	items := make([]h.Item, 0, 4)
	items = append(items, h.ID(tv.id), h.Role("tree"))
	if tv.label != "" {
		items = append(items, h.Aria("label", tv.label))
	}
	if tv.multiSelect {
		items = append(items, h.Aria("multiselectable", "true"))
	}
	return h.Group(items...)
}

// Item returns a single composable h.Item for tree node id with role="treeitem",
// aria-level, aria-expanded (when expandable), aria-selected, roving tabindex,
// and click/keyboard handlers.
func (tv *TreeView) Item(id string) h.Item {
	entry, ok := tv.index[id]
	if !ok {
		return nil
	}
	hasChildren := len(entry.node.Children) > 0
	items := make([]h.Item, 0, 11)
	items = append(items,
		h.ID(tv.NodeID(id)),
		h.Role("treeitem"),
		h.Ref(tv.ensureRef(id)),
		h.Aria("level", strconv.Itoa(entry.level)),
		h.BindAttr("aria-selected", func(t *rx.Track) string {
			return boolStr(tv.IsSelected(t, id))
		}),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if tv.focused.Get(t) == id {
				return "0"
			}
			return "-1"
		}),
		h.On("click", func(e h.Event) {
			e.StopPropagation()
			tv.focused.Set(id)
			if !entry.node.Disabled {
				tv.Select(id)
			}
		}),
		h.OnFocus(func(_ h.Event) {
			tv.focused.Set(id)
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) {
				return
			}
			tv.focused.Set(id)
			if tv.HandleKeyDown(e.Key()) {
				e.PreventDefault()
				e.StopPropagation()
			}
		}),
	)
	if hasChildren {
		items = append(items, h.BindAttr("aria-expanded", func(t *rx.Track) string {
			return boolStr(tv.IsExpanded(t, id))
		}))
	}
	if entry.node.Disabled {
		items = append(items, h.Aria("disabled", "true"))
	}
	return h.Group(items...)
}
