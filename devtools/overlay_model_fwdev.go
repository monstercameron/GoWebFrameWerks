//go:build fwdev

package devtools

import (
	"encoding/json"
	"slices"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// The overlay's Tree and Why tabs are computed here, without the DOM, so native tests
// cover them. They read the registry behind __FW_DEVTOOLS__.components(), component(id)
// and causalTrace(), which is what the DevTools panel and the MCP tools read.

const (
	overlayMaxDepth  = 64
	overlayMaxWrites = 5
	// overlayMaxValueLen caps the text of one value.
	overlayMaxValueLen = 96
)

// overlayNode is one component of the Tree tab with its depth below a root.
type overlayNode struct {
	devhook.ComponentInfo
	Depth int
}

// overlayTree orders components, given in creation order, as a depth-first tree. A
// component whose parent is not in the list is a root, so a partial list still shows.
func overlayTree(components []devhook.ComponentInfo) []overlayNode {
	known := make(map[uint64]bool, len(components))
	for _, c := range components {
		known[c.OwnerID] = true
	}
	kids := make(map[uint64][]devhook.ComponentInfo)
	var roots []devhook.ComponentInfo
	for _, c := range components {
		if c.ParentID != 0 && c.ParentID != c.OwnerID && known[c.ParentID] {
			kids[c.ParentID] = append(kids[c.ParentID], c)
		} else {
			roots = append(roots, c)
		}
	}
	out := make([]overlayNode, 0, len(components))
	var visit func(c devhook.ComponentInfo, depth int)
	visit = func(c devhook.ComponentInfo, depth int) {
		out = append(out, overlayNode{ComponentInfo: c, Depth: depth})
		if depth >= overlayMaxDepth {
			return
		}
		for _, k := range kids[c.OwnerID] {
			visit(k, depth+1)
		}
	}
	for _, r := range roots {
		visit(r, 0)
	}
	return out
}

// whyReport explains the last update of one component.
type whyReport struct {
	// Writes are the recent writes to signals the component reads, newest first. When
	// Derived is 0 the first one is the cause of the last update.
	Writes []string
	// Runs are the component's computations, latest run first.
	Runs []string
	// Others are the other events in the causal ring, newest first. They are filled
	// when Writes may lack the cause: it is empty, or Derived is not 0.
	Others []string
	// Derived counts the reads without a name, which are derived values. The causal
	// ring has the writes to the signals behind them, but not the link.
	Derived int
}

// explainUpdate builds the causal chain of a component's last update from the signals it
// reads, its computations and the causal ring (oldest event first).
func explainUpdate(d devhook.ComponentDetail, events []CausalEvent, nowMs float64) whyReport {
	var r whyReport
	keys := make(map[string]string, len(d.Reads))
	for _, read := range d.Reads {
		if read.Key == "" {
			r.Derived++
			continue
		}
		value := ""
		if read.HasValue {
			value = formatOverlayValue(read.Value)
		}
		keys[read.Key] = value
	}
	shown := make(map[string]bool, len(keys))
	for i := len(events) - 1; i >= 0 && len(r.Writes) < overlayMaxWrites; i-- {
		ev := events[i]
		value, ok := keys[ev.Target]
		if !ok || ev.Kind != "signal.set" {
			continue
		}
		line := ev.Kind + " " + ev.Target
		// Only the newest write of a key made the value it has now.
		if value != "" && !shown[ev.Target] {
			line += " (now " + value + ")"
		}
		shown[ev.Target] = true
		r.Writes = append(r.Writes, line)
	}
	if len(r.Writes) == 0 || r.Derived > 0 {
		for i := len(events) - 1; i >= 0 && len(r.Others) < overlayMaxWrites; i-- {
			if shown[events[i].Target] {
				continue
			}
			line := events[i].Kind + " " + events[i].Target
			if events[i].Detail != "" {
				line += ": " + events[i].Detail
			}
			r.Others = append(r.Others, line)
		}
	}
	effects := slices.Clone(d.Effects)
	slices.SortStableFunc(effects, func(a, b devhook.ComponentEffect) int {
		switch {
		case a.LastRunMs > b.LastRunMs:
			return -1
		case a.LastRunMs < b.LastRunMs:
			return 1
		}
		return 0
	})
	for _, e := range effects {
		if e.Runs == 0 {
			continue
		}
		r.Runs = append(r.Runs, e.Kind+" "+e.Name+" ran "+formatAgeMS(int64(nowMs-e.LastRunMs))+" ago, "+
			strconv.FormatUint(uint64(e.Runs), 10)+" runs, last "+strconv.FormatFloat(e.LastDurationMs, 'f', 2, 64)+" ms")
	}
	return r
}

func formatAgeMS(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	if ms < 1000 {
		return strconv.FormatInt(ms, 10) + "ms"
	}
	if ms < 60000 {
		return strconv.FormatFloat(float64(ms)/1000.0, 'f', 1, 64) + "s"
	}
	mins := ms / 60000
	secs := (ms % 60000) / 1000
	return strconv.FormatInt(mins, 10) + "m " + strconv.FormatInt(secs, 10) + "s"
}

func formatOverlayValue(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		s = "nil"
	case string:
		s = strconv.Quote(x)
	case bool:
		s = strconv.FormatBool(x)
	case int:
		s = strconv.Itoa(x)
	case int8:
		s = strconv.FormatInt(int64(x), 10)
	case int16:
		s = strconv.FormatInt(int64(x), 10)
	case int32:
		s = strconv.FormatInt(int64(x), 10)
	case int64:
		s = strconv.FormatInt(x, 10)
	case uint:
		s = strconv.FormatUint(uint64(x), 10)
	case uint8:
		s = strconv.FormatUint(uint64(x), 10)
	case uint16:
		s = strconv.FormatUint(uint64(x), 10)
	case uint32:
		s = strconv.FormatUint(uint64(x), 10)
	case uint64:
		s = strconv.FormatUint(x, 10)
	case float32:
		s = strconv.FormatFloat(float64(x), 'g', 6, 32)
	case float64:
		s = strconv.FormatFloat(x, 'g', 6, 64)
	default:
		if b, err := json.Marshal(v); err == nil {
			s = string(b)
		} else {
			s = "<value>"
		}
	}
	if len(s) > overlayMaxValueLen {
		return s[:overlayMaxValueLen-3] + "..."
	}
	return s
}
