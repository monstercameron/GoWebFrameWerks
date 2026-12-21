package cdp

import (
	"context"
	"encoding/json"
	"strings"
)

// Session is one flattened target session (or the browser itself) on a
// shared connection. Page, iframe and worker targets all use the same Client.
type Session struct {
	c  *Client
	id string
}

// Browser returns the root session, which addresses browser-level domains.
func (c *Client) Browser() *Session { return &Session{c: c} }

// Session returns the session with the given flattened ID, as reported by
// Target.attachToTarget or a Target.attachedToTarget event.
func (c *Client) Session(id string) *Session { return &Session{c: c, id: id} }

// Client returns the connection this session belongs to.
func (s *Session) Client() *Client { return s.c }

// ID returns the flattened session ID, or "" for the browser session.
func (s *Session) ID() string { return s.id }

// Call sends method on this session and decodes the result into result when not nil.
func (s *Session) Call(ctx context.Context, method string, params, result any) error {
	return s.c.call(ctx, s.id, method, params, result)
}

// Subscribe returns this session's events named method ("" matches all).
func (s *Session) Subscribe(method string, buffer int) *Subscription {
	return s.c.Subscribe(s.id, method, buffer)
}

// Version is the answer to Browser.getVersion.
type Version struct {
	ProtocolVersion string `json:"protocolVersion"`
	Product         string `json:"product"`
	Revision        string `json:"revision"`
	UserAgent       string `json:"userAgent"`
	JSVersion       string `json:"jsVersion"`
}

// Version reads Browser.getVersion.
func (c *Client) Version(ctx context.Context) (Version, error) {
	var v Version
	err := c.Browser().Call(ctx, "Browser.getVersion", nil, &v)
	return v, err
}

// TargetInfo describes a browser target.
type TargetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Attached bool   `json:"attached"`
}

// Targets lists the browser's targets.
func (c *Client) Targets(ctx context.Context) ([]TargetInfo, error) {
	var out struct {
		TargetInfos []TargetInfo `json:"targetInfos"`
	}
	if err := c.Browser().Call(ctx, "Target.getTargets", nil, &out); err != nil {
		return nil, err
	}
	return out.TargetInfos, nil
}

// Attach opens a flattened session on a target, so its commands share this connection.
func (c *Client) Attach(ctx context.Context, targetID string) (*Session, error) {
	var out struct {
		SessionID string `json:"sessionId"`
	}
	err := c.Browser().Call(ctx, "Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, &out)
	if err != nil {
		return nil, err
	}
	return c.Session(out.SessionID), nil
}

// AutoAttach makes new child targets (iframes, workers) of the session appear
// as Target.attachedToTarget events with their own flattened sessions.
func (s *Session) AutoAttach(ctx context.Context) error {
	return s.Call(ctx, "Target.setAutoAttach", map[string]any{
		"autoAttach":             true,
		"waitForDebuggerOnStart": false,
		"flatten":                true,
	}, nil)
}

// knownDomains are the protocol domains fw enables. Enabling anything else is a bug.
var knownDomains = map[string]bool{
	"Page": true, "Runtime": true, "Log": true, "Network": true, "Fetch": true,
	"DOM": true, "CSS": true, "Accessibility": true, "Overlay": true,
	"Profiler": true, "Audits": true, "Storage": true, "WebAuthn": true,
	"Debugger": true, "DOMSnapshot": true, "Emulation": true, "Target": true,
}

// Enable turns on events for a protocol domain such as "Page" or "Log".
func (s *Session) Enable(ctx context.Context, domain string) error {
	if !knownDomains[domain] {
		return newError(CodeProtocol, "unknown protocol domain "+domain, nil)
	}
	return s.Call(ctx, domain+".enable", nil, nil)
}

// NavigateResult is the answer to Page.navigate.
type NavigateResult struct {
	FrameID   string `json:"frameId"`
	LoaderID  string `json:"loaderId"`
	ErrorText string `json:"errorText"`
}

// Navigate loads url in the page. A load failure such as a refused connection
// is reported in the result's ErrorText, not as an error.
func (s *Session) Navigate(ctx context.Context, url string) (NavigateResult, error) {
	var out NavigateResult
	err := s.Call(ctx, "Page.navigate", map[string]any{"url": url}, &out)
	return out, err
}

// ScreenshotOptions selects what Page.captureScreenshot captures.
type ScreenshotOptions struct {
	// Format is "png" (default), "jpeg" or "webp".
	Format string
	// Quality is 0-100 for jpeg and webp.
	Quality int
	// FullPage captures beyond the viewport.
	FullPage bool
	// Clip, when not nil, captures only this rectangle of the page, in CSS pixels
	// from the document's top left corner.
	Clip *Rect
}

// Rect is a rectangle in CSS pixels.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// CaptureScreenshot returns the screenshot as the base64 text the browser
// produced, so callers can pass it on without decoding and re-encoding.
func (s *Session) CaptureScreenshot(ctx context.Context, opts ScreenshotOptions) (string, error) {
	params := map[string]any{"format": "png"}
	if opts.Format != "" {
		params["format"] = opts.Format
	}
	if opts.Quality > 0 {
		params["quality"] = opts.Quality
	}
	if opts.FullPage {
		params["captureBeyondViewport"] = true
	}
	if opts.Clip != nil {
		params["clip"] = map[string]float64{
			"x": opts.Clip.X, "y": opts.Clip.Y, "width": opts.Clip.Width, "height": opts.Clip.Height, "scale": 1,
		}
		params["captureBeyondViewport"] = true
	}
	var out struct {
		Data string `json:"data"`
	}
	if err := s.Call(ctx, "Page.captureScreenshot", params, &out); err != nil {
		return "", err
	}
	return out.Data, nil
}

// EvalResult is the outcome of Runtime.evaluate.
type EvalResult struct {
	Value     json.RawMessage
	Type      string
	Exception string
}

// Evaluate runs expression in the page and returns its JSON value. A thrown
// exception is reported in the result's Exception field, not as an error.
func (s *Session) Evaluate(ctx context.Context, expression string, awaitPromise bool) (EvalResult, error) {
	var out struct {
		Result struct {
			Type  string          `json:"type"`
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	err := s.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expression,
		"returnByValue": true,
		"awaitPromise":  awaitPromise,
	}, &out)
	if err != nil {
		return EvalResult{}, err
	}
	res := EvalResult{Value: out.Result.Value, Type: out.Result.Type}
	if out.ExceptionDetails != nil {
		res.Exception = strings.TrimSpace(out.ExceptionDetails.Exception.Description)
		if res.Exception == "" {
			res.Exception = out.ExceptionDetails.Text
		}
	}
	return res, nil
}

// EmulationOptions describes the environment to emulate in a page.
type EmulationOptions struct {
	// Width and Height set the viewport in CSS pixels; both must be positive to apply.
	Width, Height int
	// Locale is a BCP 47 tag such as "de-DE".
	Locale string
	// ColorScheme is "light" or "dark".
	ColorScheme string
	// ReducedMotion turns on prefers-reduced-motion: reduce.
	ReducedMotion bool
}

// Emulate applies the viewport, locale and media-feature overrides in opts.
func (s *Session) Emulate(ctx context.Context, opts EmulationOptions) error {
	if opts.Width > 0 && opts.Height > 0 {
		err := s.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
			"width": opts.Width, "height": opts.Height, "deviceScaleFactor": 1, "mobile": false,
		}, nil)
		if err != nil {
			return err
		}
	}
	if opts.Locale != "" {
		if err := s.Call(ctx, "Emulation.setLocaleOverride", map[string]any{"locale": opts.Locale}, nil); err != nil {
			return err
		}
	}
	var features []map[string]string
	if opts.ColorScheme != "" {
		features = append(features, map[string]string{"name": "prefers-color-scheme", "value": opts.ColorScheme})
	}
	if opts.ReducedMotion {
		features = append(features, map[string]string{"name": "prefers-reduced-motion", "value": "reduce"})
	}
	if len(features) > 0 {
		return s.Call(ctx, "Emulation.setEmulatedMedia", map[string]any{"features": features}, nil)
	}
	return nil
}

// Focus brings the page to the front and makes it behave as focused. A
// headless page that nobody focused can stall Page.captureScreenshot until it
// next produces a frame, so managed browsers call this before they are used.
func (s *Session) Focus(ctx context.Context) error {
	if err := s.Call(ctx, "Page.bringToFront", nil, nil); err != nil {
		return err
	}
	return s.Call(ctx, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
}

// MouseEvent is the parameter of Input.dispatchMouseEvent.
type MouseEvent struct {
	Type       string  `json:"type"` // mousePressed, mouseReleased, mouseMoved
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Button     string  `json:"button,omitempty"`
	ClickCount int     `json:"clickCount,omitempty"`
	// Buttons is the bit mask of buttons held down (1 left, 2 right, 4 middle), which a drag needs on every move.
	Buttons int `json:"buttons,omitempty"`
	// Modifiers is a mask of ModAlt, ModCtrl, ModMeta and ModShift.
	Modifiers int `json:"modifiers,omitempty"`
}

// DispatchMouse sends one trusted mouse event.
func (s *Session) DispatchMouse(ctx context.Context, ev MouseEvent) error {
	return s.Call(ctx, "Input.dispatchMouseEvent", ev, nil)
}

// KeyEvent is the parameter of Input.dispatchKeyEvent.
type KeyEvent struct {
	Type string `json:"type"` // keyDown, rawKeyDown, keyUp, char
	Key  string `json:"key,omitempty"`
	Code string `json:"code,omitempty"`
	Text string `json:"text,omitempty"`
	// Modifiers is a mask of ModAlt, ModCtrl, ModMeta and ModShift.
	Modifiers int `json:"modifiers,omitempty"`
	// WindowsVirtualKeyCode is what gives Tab, Enter, Backspace and the arrows
	// their default action: without it the page sees the key but nothing moves.
	WindowsVirtualKeyCode int `json:"windowsVirtualKeyCode,omitempty"`
	// Commands are editing commands such as "paste" to run with the key.
	Commands []string `json:"commands,omitempty"`
}

// DispatchKey sends one trusted key event.
func (s *Session) DispatchKey(ctx context.Context, ev KeyEvent) error {
	return s.Call(ctx, "Input.dispatchKeyEvent", ev, nil)
}

// FullAXTree returns Chrome's accessibility tree as raw JSON nodes.
func (s *Session) FullAXTree(ctx context.Context) (json.RawMessage, error) {
	var out struct {
		Nodes json.RawMessage `json:"nodes"`
	}
	if err := s.Call(ctx, "Accessibility.getFullAXTree", nil, &out); err != nil {
		return nil, err
	}
	return out.Nodes, nil
}
