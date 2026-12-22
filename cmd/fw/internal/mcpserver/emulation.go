package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// EmulationState is the environment a managed browser page is emulating. A zero
// field is not overridden.
type EmulationState struct {
	Width             int     `json:"width,omitempty"`
	Height            int     `json:"height,omitempty"`
	DeviceScaleFactor float64 `json:"deviceScaleFactor,omitempty"`
	Mobile            bool    `json:"mobile,omitempty"`
	Touch             bool    `json:"touch,omitempty"`
	ColorScheme       string  `json:"colorScheme,omitempty"`
	Contrast          string  `json:"contrast,omitempty"`
	ReducedMotion     bool    `json:"reducedMotion,omitempty"`
	ForcedColors      bool    `json:"forcedColors,omitempty"`
	Locale            string  `json:"locale,omitempty"`
	Timezone          string  `json:"timezone,omitempty"`
	CPUThrottle       float64 `json:"cpuThrottle,omitempty"`
	Network           string  `json:"network,omitempty"`
	VisionDeficiency  string  `json:"visionDeficiency,omitempty"`
}

// EmulationChange is a partial environment: a nil field is left as it is, and
// "", 0, false or "none" removes an override.
type EmulationChange struct {
	Width             *int     `json:"width,omitempty"`
	Height            *int     `json:"height,omitempty"`
	DeviceScaleFactor *float64 `json:"deviceScaleFactor,omitempty"`
	Mobile            *bool    `json:"mobile,omitempty"`
	Touch             *bool    `json:"touch,omitempty"`
	ColorScheme       *string  `json:"colorScheme,omitempty"`
	Contrast          *string  `json:"contrast,omitempty"`
	ReducedMotion     *bool    `json:"reducedMotion,omitempty"`
	ForcedColors      *bool    `json:"forcedColors,omitempty"`
	Locale            *string  `json:"locale,omitempty"`
	Timezone          *string  `json:"timezone,omitempty"`
	CPUThrottle       *float64 `json:"cpuThrottle,omitempty"`
	Network           *string  `json:"network,omitempty"`
	VisionDeficiency  *string  `json:"visionDeficiency,omitempty"`
}

// EmulateRequest is the fw_emulate input. Reset first restores the environment
// the browser was opened with; the other fields then apply on top of it.
type EmulateRequest struct {
	Reset bool `json:"reset,omitempty"`
	EmulationChange
}

// PageEnvironment is what the page itself sees, read back through matchMedia
// and navigator after an environment was applied.
type PageEnvironment struct {
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	Dark          bool   `json:"dark"`
	ReducedMotion bool   `json:"reducedMotion"`
	MoreContrast  bool   `json:"moreContrast"`
	ForcedColors  bool   `json:"forcedColors"`
	CoarsePointer bool   `json:"coarsePointer"`
	Language      string `json:"language"`
	Timezone      string `json:"timezone"`
	DocumentLang  string `json:"documentLang,omitempty"`
	Direction     string `json:"direction,omitempty"`
	Online        bool   `json:"online"`
}

// EmulateResult is the fw_emulate output.
type EmulateResult struct {
	SessionID string          `json:"sessionId"`
	State     EmulationState  `json:"state"`
	Page      PageEnvironment `json:"page"`
}

// MatrixAxis is one varying dimension of fw_matrix: each value is one change.
type MatrixAxis struct {
	Name   string            `json:"name"`
	Values []json.RawMessage `json:"values"`
}

// MatrixRequest is the validated fw_matrix input.
type MatrixRequest struct {
	SessionID string       `json:"sessionId,omitempty"`
	URL       string       `json:"url,omitempty"`
	Axes      []MatrixAxis `json:"axes"`
	Checks    []string     `json:"checks"`
	// Components names fw_component components; each cell keeps a cropped
	// screenshot of every one that the page has.
	Components []string `json:"components,omitempty"`
	// Reload reloads the page in every cell, so it starts in that environment
	// with no state from the cell before.
	Reload    bool `json:"reload"`
	FullPage  bool `json:"fullPage,omitempty"`
	TimeoutMs int  `json:"timeoutMs"`
}

// MatrixFinding is one problem a check found in one cell.
type MatrixFinding struct {
	Check   string   `json:"check"`
	Message string   `json:"message"`
	Details []string `json:"details,omitempty"`
}

// Matrix cell statuses.
const (
	CellPass    = "pass"
	CellFail    = "fail"
	CellError   = "error"
	CellSkipped = "skipped"
)

// MatrixCell is the outcome of one combination.
type MatrixCell struct {
	ID         string                     `json:"id"`
	Env        map[string]json.RawMessage `json:"env"`
	Status     string                     `json:"status"`
	Findings   []MatrixFinding            `json:"findings,omitempty"`
	Screenshot string                     `json:"screenshot,omitempty"`
	// Components maps each requested component to its cropped PNG under Dir.
	Components map[string]string `json:"components,omitempty"`
	Page       *PageEnvironment  `json:"page,omitempty"`
	Error      string            `json:"error,omitempty"`
	DurationMs int64             `json:"durationMs"`
}

// MatrixResult is the fw_matrix output.
type MatrixResult struct {
	SessionID string `json:"sessionId"`
	// Dir is where the screenshots and matrix.json of this run were written.
	Dir        string       `json:"dir,omitempty"`
	Total      int          `json:"total"`
	Passed     int          `json:"passed"`
	Failed     int          `json:"failed"`
	Errors     int          `json:"errors"`
	Skipped    int          `json:"skipped"`
	DurationMs int64        `json:"durationMs"`
	Cells      []MatrixCell `json:"cells"`
}

// AgentEmulateHub is the optional capability interface on RuntimeHub for
// fw_emulate and fw_matrix. The dev server's hub and the stdio bridge implement it.
type AgentEmulateHub interface {
	Emulate(ctx context.Context, sessionID string, req EmulateRequest) (EmulateResult, error)
	Matrix(ctx context.Context, req MatrixRequest) (MatrixResult, error)
}

// Matrix limits. The time budget stays under the stdio bridge's request limit.
const (
	MaxMatrixCells         = 200
	DefaultMatrixTimeoutMs = 90_000
	MaxMatrixTimeoutMs     = 100_000
)

// MatrixChecks are the checks fw_matrix can run in a cell.
var MatrixChecks = []string{"screenshot", "overflow", "console", "text", "layoutShift", "a11y"}

var defaultMatrixChecks = []string{"screenshot", "overflow", "console"}

// matrixAxisOrder fixes the order axes vary in, so cell IDs are stable.
var matrixAxisOrder = []string{
	"theme", "colorScheme", "contrast", "forcedColors", "reducedMotion", "locale", "timezone",
	"width", "network", "cpuThrottle", "visionDeficiency",
}

// matrixThemes are the values of the "theme" axis: the light, dark and contrast
// modes every visible change is checked in.
var matrixThemes = map[string]EmulationState{
	"light":    {ColorScheme: "light"},
	"dark":     {ColorScheme: "dark"},
	"contrast": {ColorScheme: "light", Contrast: "more"},
	"forced":   {ColorScheme: "dark", ForcedColors: true},
}

// defaultMatrixAxes is the AGENTS.md set: three themes, a left-to-right and a
// right-to-left locale, four widths, and motion on and off.
const defaultMatrixAxes = `{"theme":["light","dark","contrast"],"locale":["en-US","ar-EG"],"width":[375,768,1280,1920],"reducedMotion":[false,true]}`

var visionDeficiencies = []string{
	"achromatopsia", "blurredVision", "deuteranopia", "protanopia", "reducedContrast", "tritanopia",
}

// ViewportHeight is the height used for a viewport that names only its width.
func ViewportHeight(width int) int {
	switch {
	case width <= 480:
		return 812
	case width <= 1024:
		return 1024
	case width <= 1440:
		return 800
	}
	return 1080
}

var errEmulationInput = errors.New("invalid emulation input")

func invalidEmulation(msg string) error { return &emulationError{msg: msg} }

// emulationError is a rejected fw_emulate or fw_matrix value.
type emulationError struct{ msg string }

func (e *emulationError) Error() string  { return e.msg }
func (e *emulationError) FWCode() string { return "FW-MCP-INVALID-PARAMS" }
func (e *emulationError) Unwrap() error  { return errEmulationInput }

// validLocale accepts the characters of a BCP 47 tag.
func validLocale(s string) bool {
	if len(s) > 35 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// Apply returns base with the change applied, or an error naming the bad value.
func (c EmulationChange) Apply(base EmulationState) (EmulationState, error) {
	out := base
	set := func(dst *string, src *string, name string, allowed ...string) error {
		if src == nil {
			return nil
		}
		v := strings.TrimSpace(*src)
		if v == "none" {
			v = ""
		}
		if v != "" && len(allowed) > 0 && !slices.Contains(allowed, v) {
			return invalidEmulation(name + " must be one of " + strings.Join(allowed, ", ") + " or none, got " + strconv.Quote(v))
		}
		*dst = v
		return nil
	}
	for _, f := range []struct {
		dst     *string
		src     *string
		name    string
		allowed []string
	}{
		{&out.ColorScheme, c.ColorScheme, "colorScheme", []string{"light", "dark"}},
		{&out.Contrast, c.Contrast, "contrast", []string{"more", "less", "no-preference"}},
		{&out.Locale, c.Locale, "locale", nil},
		{&out.Timezone, c.Timezone, "timezone", nil},
		{&out.Network, c.Network, "network", []string{cdp.NetworkOnline, cdp.NetworkOffline, cdp.NetworkSlow3G, cdp.NetworkFast3G, cdp.NetworkSlow4G, cdp.NetworkFast4G}},
		{&out.VisionDeficiency, c.VisionDeficiency, "visionDeficiency", visionDeficiencies},
	} {
		if err := set(f.dst, f.src, f.name, f.allowed...); err != nil {
			return base, err
		}
	}
	if !validLocale(out.Locale) {
		return base, invalidEmulation("locale must be a BCP 47 tag such as de-DE, got " + strconv.Quote(out.Locale))
	}
	if len(out.Timezone) > 64 {
		return base, invalidEmulation("timezone must be an IANA zone such as Asia/Tokyo")
	}
	if out.Network == cdp.NetworkOnline {
		out.Network = ""
	}
	if c.Mobile != nil {
		out.Mobile = *c.Mobile
	}
	if c.Touch != nil {
		out.Touch = *c.Touch
	}
	if c.ReducedMotion != nil {
		out.ReducedMotion = *c.ReducedMotion
	}
	if c.ForcedColors != nil {
		out.ForcedColors = *c.ForcedColors
	}
	for _, d := range []struct {
		dst, src *int
		name     string
	}{{&out.Width, c.Width, "width"}, {&out.Height, c.Height, "height"}} {
		if d.src == nil {
			continue
		}
		if *d.src < 0 || *d.src > 10000 {
			return base, invalidEmulation(d.name + " must be between 0 and 10000")
		}
		*d.dst = *d.src
	}
	// A viewport has both sides or neither.
	switch {
	case c.Width != nil && out.Width == 0, c.Height != nil && out.Height == 0 && c.Width == nil:
		out.Width, out.Height = 0, 0
	case c.Width != nil && c.Height == nil:
		out.Height = ViewportHeight(out.Width)
	case out.Height != 0 && out.Width == 0:
		out.Width = 1280
	case out.Width != 0 && out.Height == 0:
		out.Height = ViewportHeight(out.Width)
	}
	if c.DeviceScaleFactor != nil {
		if v := *c.DeviceScaleFactor; v != 0 && (v < 0.1 || v > 10) {
			return base, invalidEmulation("deviceScaleFactor must be 0 or between 0.1 and 10")
		}
		out.DeviceScaleFactor = *c.DeviceScaleFactor
	}
	if c.CPUThrottle != nil {
		if v := *c.CPUThrottle; v != 0 && (v < 1 || v > 100) {
			return base, invalidEmulation("cpuThrottle must be 0 or between 1 and 100")
		}
		out.CPUThrottle = *c.CPUThrottle
		if out.CPUThrottle == 1 {
			out.CPUThrottle = 0
		}
	}
	return out, nil
}

// Change returns the change one value of an axis stands for.
func (a MatrixAxis) Change(value json.RawMessage) (EmulationChange, error) {
	var c EmulationChange
	if a.Name == "theme" {
		var name string
		theme, ok := EmulationState{}, false
		if json.Unmarshal(value, &name) == nil {
			theme, ok = matrixThemes[name]
		}
		if !ok {
			return c, invalidEmulation("theme values are " + strings.Join(slices.Sorted(maps.Keys(matrixThemes)), ", ") + ", got " + string(value))
		}
		c.ColorScheme, c.Contrast, c.ForcedColors = &theme.ColorScheme, &theme.Contrast, &theme.ForcedColors
		return c, nil
	}
	obj, err := json.Marshal(map[string]json.RawMessage{a.Name: value})
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(obj))
		dec.DisallowUnknownFields()
		err = dec.Decode(&c)
	}
	if err != nil {
		return c, invalidEmulation("axis " + a.Name + " has a value of the wrong type: " + string(value))
	}
	return c, nil
}

// Cells returns every combination of the request's axes as the value chosen
// per axis; the last axis varies fastest.
func (r MatrixRequest) Cells() ([]map[string]json.RawMessage, error) {
	total := 1
	for _, a := range r.Axes {
		if len(a.Values) == 0 {
			return nil, invalidEmulation("axis " + a.Name + " has no values")
		}
		for _, v := range a.Values {
			c, err := a.Change(v)
			if err != nil {
				return nil, err
			}
			if _, err := c.Apply(EmulationState{}); err != nil {
				return nil, err
			}
		}
		total *= len(a.Values)
		if total > MaxMatrixCells {
			return nil, invalidEmulation("the axes make more than " + strconv.Itoa(MaxMatrixCells) + " cells; use fewer values")
		}
	}
	cells := make([]map[string]json.RawMessage, total)
	for i := range cells {
		cell := make(map[string]json.RawMessage, len(r.Axes))
		n := i
		for j := len(r.Axes) - 1; j >= 0; j-- {
			a := r.Axes[j]
			cell[a.Name] = a.Values[n%len(a.Values)]
			n /= len(a.Values)
		}
		cells[i] = cell
	}
	return cells, nil
}

// ParseMatrixRequest validates fw_matrix arguments and fills the defaults.
func ParseMatrixRequest(args map[string]any) (MatrixRequest, error) {
	req := MatrixRequest{
		SessionID: strings.TrimSpace(strArg(args, "sessionId")),
		URL:       strings.TrimSpace(strArg(args, "url")),
		Reload:    boolDefault(args, "reload", true),
		FullPage:  boolArg(args, "fullPage"),
		TimeoutMs: intArg(args, "timeoutMs", DefaultMatrixTimeoutMs),
	}
	if req.TimeoutMs <= 0 || req.TimeoutMs > MaxMatrixTimeoutMs {
		return req, invalidEmulation("timeoutMs must be between 1 and " + strconv.Itoa(MaxMatrixTimeoutMs))
	}
	var axes map[string][]json.RawMessage
	raw := []byte(defaultMatrixAxes)
	if v, ok := args["axes"]; ok && v != nil {
		var err error
		if raw, err = json.Marshal(v); err != nil {
			return req, invalidEmulation("axes must be an object of value lists")
		}
	}
	if err := json.Unmarshal(raw, &axes); err != nil || len(axes) == 0 {
		return req, invalidEmulation("axes must be a non-empty object of value lists, for example {\"width\":[375,1280]}")
	}
	for name := range axes {
		if !slices.Contains(matrixAxisOrder, name) {
			return req, invalidEmulation("unknown axis " + strconv.Quote(name) + "; axes are " + strings.Join(matrixAxisOrder, ", "))
		}
	}
	for _, name := range matrixAxisOrder {
		if values, ok := axes[name]; ok {
			req.Axes = append(req.Axes, MatrixAxis{Name: name, Values: values})
		}
	}
	req.Checks = slices.Clone(defaultMatrixChecks)
	if list, ok := args["checks"].([]any); ok && len(list) > 0 {
		req.Checks = req.Checks[:0]
		for _, v := range list {
			name, _ := v.(string)
			if !slices.Contains(MatrixChecks, name) {
				return req, invalidEmulation("checks are " + strings.Join(MatrixChecks, ", ") + ", got " + strconv.Quote(name))
			}
			req.Checks = append(req.Checks, name)
		}
	}
	if list, ok := args["components"].([]any); ok {
		for _, v := range list {
			name, _ := v.(string)
			if name == "" {
				return req, invalidEmulation("components must be non-empty component names")
			}
			req.Components = append(req.Components, name)
		}
	}
	if _, err := req.Cells(); err != nil {
		return req, err
	}
	return req, nil
}

func (s *Server) registerEmulationTools() {
	enum := func(desc string, values ...string) map[string]any {
		return map[string]any{"type": "string", "enum": values, "description": desc}
	}
	number := func(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }

	s.registerTool(toolDef{
		Name: "fw_emulate",
		Description: "Change the environment of a managed browser (fw_browser_open) through the DevTools protocol: viewport, device scale, touch, color scheme, contrast, forced colors, reduced motion, locale, timezone, CPU and network throttling and vision deficiencies. " +
			"Only the fields you pass change; \"none\" or 0 removes one override and reset restores what the browser was opened with. The result's page is what the page reads back through matchMedia and navigator. " +
			"Reload with fw_reload if the app reads a setting such as the locale only at startup. Tabs a person opened fail with FW-BROWSER-NOT-MANAGED",
		InputSchema: objSchema(map[string]any{
			"leaseId":           strProp("Active write leaseId"),
			"sessionId":         strProp("Session ID from fw_browser_open (optional if 1 active)"),
			"reset":             boolProp("First restore the environment the browser was opened with"),
			"width":             intProp("Viewport width in CSS pixels"),
			"height":            intProp("Viewport height in CSS pixels (chosen from the width when omitted)"),
			"deviceScaleFactor": number("Device pixel ratio"),
			"mobile":            boolProp("Lay out as a mobile device, honouring the viewport meta tag"),
			"touch":             boolProp("Emulate a touch screen"),
			"colorScheme":       enum("prefers-color-scheme", "light", "dark", "none"),
			"contrast":          enum("prefers-contrast", "more", "less", "no-preference", "none"),
			"reducedMotion":     boolProp("prefers-reduced-motion: reduce"),
			"forcedColors":      boolProp("forced-colors: active"),
			"locale":            strProp("BCP 47 locale such as ar-EG: Intl, navigator.language and Accept-Language"),
			"timezone":          strProp("IANA timezone such as Asia/Tokyo"),
			"cpuThrottle":       number("CPU slowdown factor, 1 to 100"),
			"network":           enum("Network conditions; offline also makes navigator.onLine false", cdp.NetworkOnline, cdp.NetworkOffline, cdp.NetworkSlow3G, cdp.NetworkFast3G, cdp.NetworkSlow4G, cdp.NetworkFast4G),
			"visionDeficiency":  enum("Simulated vision deficiency", append(slices.Clone(visionDeficiencies), "none")...),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_emulate", args)
			}
			hub, ok := s.opts.Runtime.(AgentEmulateHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_emulate", "", false, nil), nil
			}
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			var req EmulateRequest
			raw, err := json.Marshal(args)
			if err == nil {
				err = json.Unmarshal(raw, &req)
			}
			if err != nil {
				return toolErr("FW-MCP-INVALID-PARAMS", "fw_emulate has a value of the wrong type: "+err.Error(), "", false, nil), nil
			}
			if _, err := req.Apply(EmulationState{}); err != nil {
				return browserToolErr("FW-MCP-INVALID-PARAMS", err), nil
			}
			res, err := hub.Emulate(ctx, strArg(args, "sessionId"), req)
			if err != nil {
				return browserToolErr("FW-MCP-EMULATE", err), nil
			}
			return toolOK("", res), nil
		},
	})

	s.registerTool(toolDef{
		Name: "fw_matrix",
		Description: "Run checks and screenshots across a grid of environments in a managed browser, and return findings per cell. Give sessionId (restored afterwards), or url or neither to use a fresh browser that is closed afterwards. " +
			"The default axes are light, dark and contrast themes, en-US and ar-EG, widths 375, 768, 1280 and 1920, and reduced motion off and on (48 cells). " +
			"Checks: screenshot (the page, written under .fw/matrix, not returned), overflow (horizontal page scroll and the elements that cause it), console (errors, warnings, CSP violations), " +
			"text (clipped text and i18n keys with no message in the cell's locale), layoutShift (the layout shift while the page loads; needs reload), a11y (the fw_a11y_audit findings of the page). " +
			"components names fw_component components: each cell keeps a cropped screenshot of every one the page has, and reports one the page lacks. " +
			"Each cell reloads the page unless reload is false, so no state leaks between cells. Cells the time budget does not reach are reported as skipped",
		InputSchema: objSchema(map[string]any{
			"leaseId":   strProp("Active write leaseId"),
			"sessionId": strProp("Session ID from fw_browser_open"),
			"url":       strProp("Path on the dev server to check (default /, or the session's current page)"),
			"axes": map[string]any{
				"type":        "object",
				"description": "Value lists per axis: theme (light, dark, contrast, forced), colorScheme, contrast, forcedColors, reducedMotion, locale, timezone, width, network, cpuThrottle, visionDeficiency. Only the axes given vary",
			},
			"checks":     map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": MatrixChecks}, "description": "Default screenshot, overflow, console. Any of screenshot, overflow, console, text, layoutShift, a11y"},
			"components": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Component names (fw_component) to crop in every cell"},
			"reload":     boolProp("Reload the page in every cell (default true)"),
			"fullPage":   boolProp("Screenshot the whole scrollable page"),
			"timeoutMs":  intProp("Time budget for the whole run (default 90000, maximum 100000)"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			if s.opts.Runtime == nil {
				return s.forwardRuntimeTool(ctx, "fw_matrix", args)
			}
			hub, ok := s.opts.Runtime.(AgentEmulateHub)
			if !ok {
				return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_matrix", "", false, nil), nil
			}
			if rpcErr := s.requireWriteLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}
			req, err := ParseMatrixRequest(args)
			if err != nil {
				return browserToolErr("FW-MCP-INVALID-PARAMS", err), nil
			}
			res, err := hub.Matrix(ctx, req)
			if err != nil {
				return browserToolErr("FW-MCP-EMULATE", err), nil
			}
			return toolOK("", res), nil
		},
	})
}
