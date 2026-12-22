package devserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// componentDetail is the part of fw_component the inspector test checks.
type componentDetail struct {
	Found  bool   `json:"found"`
	Name   string `json:"name"`
	Key    string `json:"key"`
	Source struct {
		File string `json:"file"`
		Line int    `json:"line"`
	} `json:"source"`
	Reads []struct {
		Key      string `json:"key"`
		Kind     string `json:"kind"`
		Value    any    `json:"value"`
		HasValue bool   `json:"hasValue"`
	} `json:"reads"`
	Effects []struct {
		Kind string `json:"kind"`
		Runs int    `json:"runs"`
	} `json:"effects"`
	Causal []struct {
		Kind   string `json:"kind"`
		Target string `json:"target"`
	} `json:"causal"`
}

// highlightResult is the part of fw_highlight the test checks.
type highlightResult struct {
	Highlighted bool   `json:"highlighted"`
	Cleared     bool   `json:"cleared"`
	Error       string `json:"error"`
	Rects       []struct {
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"rects"`
}

// TestComponentInspectorInManagedBrowser drives the component inspector on a real
// fwdev page. The keyed list reverses in place. fw_component reports a row's reads,
// effects, causes and source line. fw_highlight draws the outline with CDP Overlay
// in a managed session and leaves the page's DOM alone, and keeps the DOM outline
// in a person's tab.
func TestComponentInspectorInManagedBrowser(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss, lines := startFwdevFixture(t, "component_app")
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "component-test", "reason": "test", "ttlSec": 300}))
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": lease["leaseId"]}))
	sid, _ := open["sessionId"].(string)
	t.Cleanup(func() {
		ss.tool(t, "fw_browser_close", map[string]any{"leaseId": lease["leaseId"], "sessionId": sid})
	})
	dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "selectorVisible", "selector": "#rows li", "timeoutMs": 60000}))
	mb, ok := ss.srv.browsers.BySession(sid)
	if !ok {
		t.Fatalf("session %s is not a managed browser", sid)
	}
	page := mb.CDP()
	eval := func(t *testing.T, expr string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := page.Evaluate(ctx, expr, false)
		if err != nil {
			t.Fatal(err)
		}
		if res.Exception != "" {
			t.Fatalf("%s threw: %s", expr, res.Exception)
		}
		return strings.Trim(string(res.Value), `"`)
	}
	component := func(t *testing.T, key string) componentDetail {
		t.Helper()
		var d componentDetail
		unmarshalData(t, ss.tool(t, "fw_component", map[string]any{"sessionId": sid, "name": "RowView", "key": key}), &d)
		return d
	}
	highlight := func(t *testing.T, args map[string]any) highlightResult {
		t.Helper()
		args["sessionId"] = sid
		var h highlightResult
		unmarshalData(t, ss.tool(t, "fw_highlight", args), &h)
		return h
	}

	t.Run("reads, effects, causes and the source line come from the page", func(t *testing.T) {
		eval(t, `document.getElementById("select").click()`)
		eval(t, `document.getElementById("select").click()`)
		d := component(t, "2")
		if !d.Found || d.Name != "RowView" || d.Key != "2" {
			t.Fatalf("fw_component = %+v, want RowView key 2", d)
		}
		readSelected := false
		for _, r := range d.Reads {
			if r.Key == "selected" && r.HasValue && r.Value == float64(2) {
				readSelected = true
			}
		}
		if !readSelected {
			t.Errorf("reads = %+v, want the selected signal (key selected) at 2", d.Reads)
		}
		if len(d.Effects) == 0 {
			t.Errorf("effects = %+v, want the row's effect", d.Effects)
		}
		selectedEvents := 0
		for _, c := range d.Causal {
			if c.Kind == "signal.set" && c.Target == "selected" {
				selectedEvents++
			}
		}
		if selectedEvents != 2 {
			t.Errorf("causal = %+v, want one signal.set per Select click (2)", d.Causal)
		}
		// The rowView mark is the function line; the inspector reports the line of
		// the rx.DevName call on the next line.
		markLine, err := strconv.Atoi(strings.TrimPrefix(lines["rowView"], "main.go:"))
		if err != nil {
			t.Fatalf("rowView mark %q: %v", lines["rowView"], err)
		}
		if !strings.HasSuffix(d.Source.File, "main.go") || d.Source.Line != markLine+1 {
			t.Errorf("source = %+v, want main.go line %d (the DevName call under rowView)", d.Source, markLine+1)
		}
	})

	t.Run("a managed highlight is drawn with CDP Overlay and leaves the DOM alone", func(t *testing.T) {
		before := orangePixels(t, page)
		h := highlight(t, map[string]any{"name": "RowView", "key": "3", "durationMs": 0, "scroll": false})
		if !h.Highlighted || h.Error != "" || len(h.Rects) != 1 {
			t.Fatalf("fw_highlight = %+v, want one rect and no error", h)
		}
		if n := eval(t, `document.querySelectorAll("[data-fw-component-highlight]").length`); n != "0" {
			t.Errorf("DOM outline nodes in a managed session = %s, want 0", n)
		}
		if after := orangePixels(t, page); after <= before {
			t.Errorf("orange outline pixels %d -> %d, want the CDP outline to paint", before, after)
		}
		cleared := highlight(t, map[string]any{"clear": true})
		if !cleared.Cleared {
			t.Fatalf("clear = %+v, want cleared", cleared)
		}
		if restored := orangePixels(t, page); restored > before {
			t.Errorf("orange outline pixels after clear = %d, want back to the baseline %d", restored, before)
		}
	})

	t.Run("a keyed reorder moves the outline with the row", func(t *testing.T) {
		rowTop := func(t *testing.T) int {
			t.Helper()
			v := eval(t, `Math.round(Array.from(document.querySelectorAll("#rows li")).find((li) => li.textContent.indexOf("gamma") === 0).getBoundingClientRect().top)`)
			n, err := strconv.Atoi(v)
			if err != nil {
				t.Fatalf("gamma row top %q: %v", v, err)
			}
			return n
		}
		startY := int(highlight(t, map[string]any{"name": "RowView", "key": "3", "durationMs": 0, "scroll": false}).Rects[0].Y)
		if startY != rowTop(t) {
			t.Fatalf("before the reorder the outline is at %d, the gamma row at %d", startY, rowTop(t))
		}
		eval(t, `document.getElementById("reverse").click()`)
		h := highlight(t, map[string]any{"name": "RowView", "key": "3", "durationMs": 0, "scroll": false})
		if !h.Highlighted || len(h.Rects) != 1 {
			t.Fatalf("fw_highlight after reorder = %+v", h)
		}
		if got := int(h.Rects[0].Y); got != rowTop(t) || got >= startY {
			t.Errorf("after the reorder the outline is at %d, want the moved gamma row at %d (was %d)", got, rowTop(t), startY)
		}
		highlight(t, map[string]any{"clear": true})
	})

	t.Run("a person's tab keeps the DOM outline", func(t *testing.T) {
		tab, tabSID := openManualTab(t, ss)
		// The hub can connect before the wasm registry exists, so wait for the rows.
		waitCtx, cancelWait := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancelWait()
		waitForJS(t, waitCtx, tab, `document.querySelectorAll("#rows li").length === 3 && typeof window.__FW_DEVTOOLS__.components === "function"`)
		var r highlightResult
		unmarshalData(t, ss.tool(t, "fw_highlight", map[string]any{"sessionId": tabSID, "name": "RowView", "key": "1", "durationMs": 0, "scroll": false}), &r)
		if !r.Highlighted {
			t.Fatalf("fw_highlight in a person's tab = %+v", r)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := tab.Evaluate(ctx, `document.querySelectorAll("[data-fw-component-highlight]").length`, false)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Trim(string(res.Value), `"`) == "0" {
			t.Errorf("DOM outline nodes in a person's tab = 0, want the DOM outline")
		}
	})
}

// unmarshalData decodes the data of a successful tool envelope into out.
func unmarshalData(t *testing.T, env map[string]any, out any) {
	t.Helper()
	raw, err := json.Marshal(dataOf(t, env))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

// orangePixels counts the pixels of the CDP outline colour (rgb 249, 115, 22) in a
// screenshot of the page, which shows what the user sees, overlay included.
func orangePixels(t *testing.T, page *cdp.Session) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var shot struct {
		Data string `json:"data"`
	}
	if err := page.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &shot); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			r8, g8, b8 := r>>8, g>>8, bl>>8
			if r8 >= 235 && g8 >= 95 && g8 <= 135 && b8 <= 45 {
				n++
			}
		}
	}
	return n
}
