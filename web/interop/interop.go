// Package interop provides a first-class Strict-CSP JavaScript widget adapter
// for mounting, reactively updating, and cleanly disposing third-party JS
// libraries (charts, maps, editors, canvases) inside GoWebFrameWerks without
// eval, inline script bodies, or leaked listeners.
package interop

import (
	"context"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// ScriptPolicy describes a Strict-CSP external script resource to load before
// mounting a third-party JavaScript widget.
//
// Same-origin relative URLs (such as "/static/chart.js", "./chart_widget.js",
// or "../vendor/chart.js") are permitted by default. External HTTPS URLs are
// permitted only when their normalized origin ("https://host[:port]") matches
// an entry in AllowedOrigins. Unsafe schemes (javascript:, data:, vbscript:,
// blob:, http:, etc.) and protocol-relative URLs ("//...") are always rejected.
type ScriptPolicy struct {
	Src            string
	Module         bool
	Integrity      string
	Nonce          string
	AllowedOrigins []string
}

// ScriptLoaderFunc overrides external script loading for tests or custom runtimes.
type ScriptLoaderFunc func(ctx context.Context, policy ScriptPolicy) error

type scriptLoaderCtxKey struct{}

// WithScriptLoader attaches a context-scoped script loader used by LoadScript.
// ValidateScriptPolicy still runs before fn is invoked.
func WithScriptLoader(ctx context.Context, fn ScriptLoaderFunc) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, scriptLoaderCtxKey{}, fn)
}

func scriptLoaderFromContext(ctx context.Context) ScriptLoaderFunc {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(scriptLoaderCtxKey{}).(ScriptLoaderFunc)
	return fn
}

// ValidateScriptPolicy enforces Strict-CSP constraints on p.
//
// It requires a non-empty Src that passes sanitize.URL, rejects dangerous
// schemes (javascript:, data:, vbscript:, blob:, http:, mailto:, tel:, etc.)
// and protocol-relative URLs ("//..."), allows same-origin relative URLs by
// default, and permits external https:// URLs only if their normalized origin
// matches an entry in p.AllowedOrigins.
func ValidateScriptPolicy(p ScriptPolicy) error {
	if strings.TrimSpace(p.Src) == "" {
		return errcode.New(errcode.SecCSPViolation, "interop: script src must not be empty", nil)
	}
	if hasASCIIControl(p.Integrity) || hasASCIIControl(p.Nonce) {
		return errcode.New(errcode.SecCSPViolation, "interop: control characters are not allowed in script integrity or nonce", nil)
	}

	safe, ok := sanitize.URL(p.Src)
	if !ok || safe == "" {
		return errcode.New(errcode.SecUnsafeURL, "interop: disallowed script URL scheme", nil)
	}
	if hasASCIIControl(safe) {
		return errcode.New(errcode.SecCSPViolation, "interop: control characters are not allowed in script src", nil)
	}

	if strings.HasPrefix(safe, "//") ||
		strings.HasPrefix(safe, `/\`) ||
		strings.HasPrefix(safe, `\/`) ||
		strings.HasPrefix(safe, `\\`) ||
		strings.HasPrefix(safe, `\`) {
		return errcode.New(errcode.SecCSPViolation, "interop: protocol-relative script URLs are not allowed", nil)
	}

	colon := -1
	for i := 0; i < len(safe); i++ {
		c := safe[i]
		if c == ':' {
			colon = i
			break
		}
		if c == '/' || c == '?' || c == '#' {
			break
		}
	}

	// No scheme delimiter: same-origin relative URL (/, ./, ../, path/file.js).
	if colon < 0 {
		if safe[0] == '#' || safe[0] == '?' {
			return errcode.New(errcode.SecCSPViolation, "interop: script src must reference a script path", nil)
		}
		return nil
	}

	scheme := strings.ToLower(safe[:colon])
	if scheme != "https" {
		return errcode.New(errcode.SecUnsafeURL, "interop: only https:// external script URLs are allowed", nil)
	}

	origin, ok := extractHTTPSOrigin(safe)
	if !ok {
		return errcode.New(errcode.SecUnsafeURL, "interop: malformed https script URL", nil)
	}

	for _, allowed := range p.AllowedOrigins {
		normAllowed, ok := normalizeAllowedOrigin(allowed)
		if ok && normAllowed == origin {
			return nil
		}
	}
	return errcode.New(errcode.SecCSPViolation, "interop: external script origin "+origin+" is not in AllowedOrigins", nil)
}

func extractHTTPSOrigin(u string) (string, bool) {
	if len(u) <= 8 || !strings.EqualFold(u[:8], "https://") {
		return "", false
	}
	after := u[8:]
	end := len(after)
	for i := 0; i < len(after); i++ {
		c := after[i]
		if c == '/' || c == '?' || c == '#' {
			end = i
			break
		}
	}
	return normalizeHTTPSAuthority(after[:end])
}

func normalizeAllowedOrigin(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, "/")
	if len(s) <= 8 || !strings.EqualFold(s[:8], "https://") {
		return "", false
	}
	authority := s[8:]
	for i := 0; i < len(authority); i++ {
		c := authority[i]
		if c == '/' || c == '?' || c == '#' {
			return "", false
		}
	}
	return normalizeHTTPSAuthority(authority)
}

func normalizeHTTPSAuthority(authority string) (string, bool) {
	if authority == "" || authority == "*" {
		return "", false
	}
	for i := 0; i < len(authority); i++ {
		c := authority[i]
		if c <= 0x20 || c == 0x7f || c == '@' || c == '\\' || c == '*' {
			return "", false
		}
	}

	low := strings.ToLower(authority)
	host := low
	port := ""

	if low[0] == '[' {
		closeIdx := strings.IndexByte(low, ']')
		if closeIdx <= 1 {
			return "", false
		}
		host = low[:closeIdx+1]
		rest := low[closeIdx+1:]
		if rest != "" {
			if rest[0] != ':' || len(rest) == 1 {
				return "", false
			}
			port = rest[1:]
		}
	} else if colon := strings.LastIndexByte(low, ':'); colon >= 0 {
		host = low[:colon]
		port = low[colon+1:]
		if port == "" {
			return "", false
		}
	}

	if host == "" {
		return "", false
	}
	if port != "" {
		if !isValidPort(port) {
			return "", false
		}
		if port == "443" {
			port = ""
		}
	}

	if port != "" {
		return "https://" + host + ":" + port, true
	}
	return "https://" + host, true
}

func isValidPort(port string) bool {
	if len(port) == 0 || len(port) > 5 {
		return false
	}
	n := 0
	for i := 0; i < len(port); i++ {
		c := port[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n >= 1 && n <= 65535
}

func hasASCIIControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// LoadScript validates policy against Strict-CSP rules and loads the external
// script resource. On js/wasm, in-flight and loaded <script> elements are
// deduplicated by Src and never evaluate inline script bodies. On native builds,
// LoadScript invokes any context-scoped loader from WithScriptLoader or
// succeeds cleanly after validation for SSR and headless testing.
func LoadScript(ctx context.Context, policy ScriptPolicy) error {
	if err := ValidateScriptPolicy(policy); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if loader := scriptLoaderFromContext(ctx); loader != nil {
		return loader(ctx, policy)
	}
	return loadScriptPlatform(ctx, policy)
}

// Callable may be implemented by mock objects registered via SetMockGlobal or
// passed to Call on native builds and tests.
type Callable interface {
	Call(method string, args ...any) (any, bool)
}

var (
	mockGlobalMu sync.RWMutex
	mockGlobals  map[string]any
)

// SetMockGlobal registers a named mock global value returned by JSGlobal when
// running on native builds (or when the browser global is absent in tests).
// Call the returned restore function to revert the previous value.
func SetMockGlobal(name string, val any) (restore func()) {
	if name == "" {
		return func() {}
	}
	mockGlobalMu.Lock()
	if mockGlobals == nil {
		mockGlobals = make(map[string]any)
	}
	prev, hadPrev := mockGlobals[name]
	mockGlobals[name] = val
	mockGlobalMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			mockGlobalMu.Lock()
			if hadPrev {
				mockGlobals[name] = prev
			} else {
				delete(mockGlobals, name)
			}
			mockGlobalMu.Unlock()
		})
	}
}

func lookupMockGlobal(name string) (any, bool) {
	if name == "" {
		return nil, false
	}
	mockGlobalMu.RLock()
	val, ok := mockGlobals[name]
	mockGlobalMu.RUnlock()
	return val, ok
}

func callMockTarget(target any, method string, args ...any) (any, bool) {
	if target == nil || method == "" {
		return nil, false
	}
	if c, ok := target.(Callable); ok {
		return c.Call(method, args...)
	}
	if m, ok := target.(map[string]func(args ...any) any); ok {
		if fn, exists := m[method]; exists && fn != nil {
			return fn(args...), true
		}
	}
	return nil, false
}

// WidgetConfig configures a Strict-CSP third-party JavaScript widget host
// rendered and managed by Widget.
type WidgetConfig[P any] struct {
	// Name optionally identifies the widget (emitted as data-fw-widget).
	Name string

	// Tag specifies the host HTML element tag (defaults to "div").
	// Dangerous tags such as script, style, iframe, object, and embed are rejected.
	Tag string

	// Script optionally specifies an external Strict-CSP script loaded before Mount.
	Script *ScriptPolicy

	// Props optionally computes reactive widget props tracked via rx.WatchSync.
	Props func(t *rx.Track) P

	// Equal optionally compares previous and next props to skip redundant Update calls.
	Equal func(a, b P) bool

	// Mount initializes the widget against the mounted host element and returns
	// an opaque instance handle passed to Update and Unmount.
	Mount func(ctx context.Context, el *h.ElRef, initial P) (any, error)

	// Update pushes changed reactive props into the mounted widget instance.
	Update func(inst any, next P)

	// Unmount disposes the mounted widget instance exactly once on owner disposal.
	Unmount func(inst any)

	// OnError handles policy validation, script loading, or Mount errors.
	// When nil, errors escalate to the owning rx.Owner (e.g. h.ErrorBoundary).
	OnError func(err error)

	// Attrs are sealed attributes, typed CSS styles, event listeners, or SSR
	// fallback nodes attached to the host element.
	Attrs []h.Item
}

// Widget renders a Strict-CSP host element that optionally loads an external
// script, mounts a third-party JavaScript widget in h.OnMount, reactively pushes
// prop updates via rx.WatchSync (respecting cfg.Equal), and invokes cfg.Unmount
// exactly once when the owning reactive scope is disposed.
func Widget[P any](ctx context.Context, cfg WidgetConfig[P]) h.Node {
	tag := strings.TrimSpace(cfg.Tag)
	if tag == "" {
		tag = "div"
	}
	if !isValidWidgetTag(tag) {
		reportWidgetError(ctx, cfg.OnError, errcode.New(errcode.SecUnsafeAttr, "interop: invalid widget host tag: "+tag, nil))
		return h.None()
	}

	mountItem := h.OnMount(func(mountCtx context.Context, el *h.ElRef) {
		if mountCtx == nil {
			if ctx != nil {
				mountCtx = ctx
			} else {
				mountCtx = context.Background()
			}
		}
		effectiveCtx := mergeWidgetContext(mountCtx, ctx)

		var (
			mu          sync.Mutex
			disposed    bool
			mounted     bool
			inst        any
			unmountOnce sync.Once
		)

		doUnmount := func(target any) {
			if cfg.Unmount == nil {
				return
			}
			unmountOnce.Do(func() {
				cfg.Unmount(target)
			})
		}

		registerCleanup(mountCtx, func() {
			mu.Lock()
			disposed = true
			wasMounted := mounted
			target := inst
			mu.Unlock()
			if wasMounted {
				doUnmount(target)
			}
		})

		startWidget := func() {
			mu.Lock()
			isDisposed := disposed
			mu.Unlock()
			if isDisposed || mountCtx.Err() != nil {
				return
			}

			var initial P
			if cfg.Props != nil {
				initial = cfg.Props(rx.Untracked())
			}

			var created any
			if cfg.Mount != nil {
				var err error
				created, err = cfg.Mount(effectiveCtx, el, initial)
				if err != nil {
					reportWidgetError(mountCtx, cfg.OnError, err)
					return
				}
			}

			mu.Lock()
			if disposed {
				mu.Unlock()
				doUnmount(created)
				return
			}
			inst = created
			mounted = true
			mu.Unlock()

			if cfg.Props != nil && cfg.Update != nil {
				if owner, ok := rx.OwnerFromContext(mountCtx); ok && owner != nil && !owner.Disposed() {
					lastVal := initial
					firstRun := true
					rx.WatchSync(mountCtx, func(t *rx.Track) {
						next := cfg.Props(t)
						if firstRun {
							firstRun = false
							lastVal = next
							return
						}
						if cfg.Equal != nil && cfg.Equal(lastVal, next) {
							return
						}
						lastVal = next
						mu.Lock()
						active := mounted && !disposed
						target := inst
						mu.Unlock()
						if active {
							cfg.Update(target, next)
						}
					})
				}
			}
		}

		if cfg.Script == nil {
			startWidget()
			return
		}

		policy := *cfg.Script
		if err := ValidateScriptPolicy(policy); err != nil {
			reportWidgetError(mountCtx, cfg.OnError, err)
			return
		}

		if shouldLoadScriptSync(effectiveCtx, policy) {
			if err := LoadScript(effectiveCtx, policy); err != nil {
				reportWidgetError(mountCtx, cfg.OnError, err)
				return
			}
			startWidget()
			return
		}

		go func() {
			defer func() {
				if r := recover(); r != nil {
					reportWidgetError(mountCtx, cfg.OnError, errcode.New(errcode.ConcPanic, "interop: panic while loading widget script", nil))
				}
			}()
			if err := LoadScript(effectiveCtx, policy); err != nil {
				mu.Lock()
				isDisposed := disposed
				mu.Unlock()
				if !isDisposed {
					reportWidgetError(mountCtx, cfg.OnError, err)
				}
				return
			}
			startWidget()
		}()
	})

	items := make([]h.Item, 0, len(cfg.Attrs)+2)
	for _, it := range cfg.Attrs {
		if it != nil {
			items = append(items, it)
		}
	}
	if cfg.Name != "" {
		items = append(items, h.Data("fw-widget", cfg.Name))
	}
	items = append(items, mountItem)

	switch tag {
	case "div":
		return h.Div(items...)
	case "canvas":
		return h.Canvas(items...)
	default:
		return h.Elem(tag, items...)
	}
}

func isValidWidgetTag(tag string) bool {
	if len(tag) == 0 {
		return false
	}
	c0 := tag[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z')) {
		return false
	}
	for i := 1; i < len(tag); i++ {
		c := tag[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	switch strings.ToLower(tag) {
	case "script", "style", "iframe", "object", "embed", "base", "meta", "applet", "frame", "frameset":
		return false
	default:
		return true
	}
}

func mergeWidgetContext(mountCtx, renderCtx context.Context) context.Context {
	if mountCtx == nil {
		if renderCtx != nil {
			return renderCtx
		}
		return context.Background()
	}
	if scriptLoaderFromContext(mountCtx) == nil {
		if loader := scriptLoaderFromContext(renderCtx); loader != nil {
			return WithScriptLoader(mountCtx, loader)
		}
	}
	return mountCtx
}

func registerCleanup(ctx context.Context, fn func()) {
	if fn == nil || ctx == nil {
		return
	}
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(fn)
		return
	}
	if ctx.Done() != nil {
		context.AfterFunc(ctx, fn)
	}
}

func reportWidgetError(ctx context.Context, onError func(error), err error) {
	if err == nil {
		return
	}
	if onError != nil {
		onError(err)
		return
	}
	if ctx != nil {
		if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil && !owner.Disposed() {
			owner.ReportError(err)
		}
	}
}
