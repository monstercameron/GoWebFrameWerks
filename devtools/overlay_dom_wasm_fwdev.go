//go:build js && wasm && fwdev

package devtools

import (
	"encoding/json"
	"strconv"
	"syscall/js"
)

func appendTableCell(doc, tr js.Value, text, color string, nowrap bool) {
	td := doc.Call("createElement", "td")
	td.Set("textContent", text)
	styles := [][2]string{
		{"padding", "3px 6px"},
		{"color", color},
		{"vertical-align", "top"},
	}
	if nowrap {
		styles = append(styles, [2]string{"white-space", "nowrap"})
	} else {
		styles = append(styles, [2]string{"word-break", "break-word"})
	}
	setStyles(td, styles)
	tr.Call("appendChild", td)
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

func createOverlayButton(doc js.Value, label, title string) js.Value {
	btn := doc.Call("createElement", "button")
	btn.Call("setAttribute", "type", "button")
	btn.Call("setAttribute", "title", title)
	btn.Set("textContent", label)
	setStyles(btn, [][2]string{
		{"background", "#1e293b"},
		{"color", "#e2e8f0"},
		{"border", "1px solid #334155"},
		{"border-radius", "5px"},
		{"padding", "2px 7px"},
		{"font-family", "inherit"},
		{"font-size", "11px"},
		{"cursor", "pointer"},
	})
	return btn
}

func createOverlayTabButton(doc js.Value, label string) js.Value {
	btn := doc.Call("createElement", "button")
	btn.Call("setAttribute", "type", "button")
	btn.Set("textContent", label)
	setStyles(btn, [][2]string{
		{"border-radius", "5px"},
		{"padding", "3px 8px"},
		{"font-family", "inherit"},
		{"font-size", "11px"},
		{"font-weight", "600"},
		{"cursor", "pointer"},
		{"border", "1px solid #334155"},
	})
	return btn
}

func applyTabStyle(btn js.Value, active bool) {
	if active {
		setStyles(btn, [][2]string{
			{"background", "#0ea5e9"},
			{"color", "#082f49"},
			{"border-color", "#38bdf8"},
		})
		return
	}
	setStyles(btn, [][2]string{
		{"background", "#1e293b"},
		{"color", "#cbd5e1"},
		{"border-color", "#334155"},
	})
}

func createMetricGrid(doc js.Value) js.Value {
	grid := doc.Call("createElement", "div")
	setStyles(grid, [][2]string{
		{"display", "grid"},
		{"grid-template-columns", "repeat(2, minmax(0, 1fr))"},
		{"gap", "6px"},
	})
	return grid
}

func createMetricCard(doc js.Value, label, val, accent string) js.Value {
	card := doc.Call("createElement", "div")
	setStyles(card, [][2]string{
		{"background", "#1e293b"},
		{"border", "1px solid #334155"},
		{"border-radius", "6px"},
		{"padding", "6px 8px"},
		{"display", "flex"},
		{"flex-direction", "column"},
		{"gap", "2px"},
	})
	k := doc.Call("createElement", "span")
	k.Set("textContent", label)
	setStyles(k, [][2]string{
		{"color", "#94a3b8"},
		{"font-size", "10px"},
	})
	v := doc.Call("createElement", "strong")
	v.Set("textContent", val)
	setStyles(v, [][2]string{
		{"color", accent},
		{"font-size", "13px"},
		{"font-weight", "700"},
	})
	card.Call("appendChild", k)
	card.Call("appendChild", v)
	return card
}

func createSectionTitle(doc js.Value, text string) js.Value {
	el := doc.Call("createElement", "div")
	el.Set("textContent", text)
	setStyles(el, [][2]string{
		{"color", "#94a3b8"},
		{"font-size", "10px"},
		{"font-weight", "700"},
		{"text-transform", "uppercase"},
		{"letter-spacing", "0.05em"},
	})
	return el
}

func createEmptyNote(doc js.Value, text string) js.Value {
	el := doc.Call("createElement", "div")
	el.Set("textContent", text)
	setStyles(el, [][2]string{
		{"color", "#64748b"},
		{"font-size", "11px"},
		{"padding", "4px 2px"},
	})
	return el
}

func createKeyValueRow(doc js.Value, leftText, rightText, leftColor, rightColor string) js.Value {
	row := doc.Call("createElement", "div")
	setStyles(row, [][2]string{
		{"display", "flex"},
		{"justify-content", "space-between"},
		{"align-items", "baseline"},
		{"gap", "8px"},
		{"padding", "4px 6px"},
		{"background", "#1e293b"},
		{"border-radius", "6px"},
	})
	left := doc.Call("createElement", "span")
	left.Set("textContent", leftText)
	setStyles(left, [][2]string{
		{"color", leftColor},
		{"overflow", "hidden"},
		{"text-overflow", "ellipsis"},
		{"white-space", "nowrap"},
	})
	right := doc.Call("createElement", "span")
	right.Set("textContent", rightText)
	setStyles(right, [][2]string{
		{"color", rightColor},
		{"white-space", "nowrap"},
	})
	row.Call("appendChild", left)
	row.Call("appendChild", right)
	return row
}

func setStyleProp(el js.Value, prop, val string) {
	if !isJSObject(el) {
		return
	}
	style := el.Get("style")
	if !isJSObject(style) || style.Get("setProperty").Type() != js.TypeFunction {
		return
	}
	style.Call("setProperty", prop, val)
}

func setStyles(el js.Value, props [][2]string) {
	if !isJSObject(el) {
		return
	}
	style := el.Get("style")
	if !isJSObject(style) || style.Get("setProperty").Type() != js.TypeFunction {
		return
	}
	for _, p := range props {
		style.Call("setProperty", p[0], p[1])
	}
}

func clearChildren(el js.Value) {
	if !isJSObject(el) {
		return
	}
	for {
		child := el.Get("firstChild")
		if child.IsNull() || child.IsUndefined() {
			return
		}
		el.Call("removeChild", child)
	}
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
