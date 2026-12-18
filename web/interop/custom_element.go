package interop

import (
	"context"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// CustomElementMount mounts a GoWebFrameWerks component inside a registered
// Web Component host element. The attrs lookup returns a reactive read-only
// signal for any attribute name (updated whenever attributeChangedCallback
// fires). The optional cleanup function runs when the element disconnects.
type CustomElementMount func(ctx context.Context, host any, attrs func(name string) rx.Read[string]) (cleanup func())

// CustomElementOptions configures a Custom Element registered via
// DefineCustomElement.
type CustomElementOptions struct {
	// ObservedAttributes lists attribute names watched for changes via
	// attributeChangedCallback. Names are normalized to lowercase ASCII and
	// deduplicated preserving declaration order.
	ObservedAttributes []string

	// ShadowDOM attaches a Shadow Root to each connected element instance and
	// passes it as host to CustomElementMount.
	ShadowDOM bool

	// ShadowMode selects the Shadow DOM mode ("open" or "closed").
	// Defaults to "open".
	ShadowMode string
}

type customElementDef struct {
	tag   string
	opts  CustomElementOptions
	mount CustomElementMount
}

var (
	customElementMu sync.RWMutex
	customElements  map[string]*customElementDef
)

// ValidateCustomElementTag enforces the HTML Custom Elements specification
// naming rules: lowercase ASCII, starts with 'a'-'z', contains at least one
// '-', uses only valid ASCII tag characters, and is not a reserved standard
// name such as "font-face" or "color-profile".
func ValidateCustomElementTag(tag string) error {
	if len(tag) == 0 {
		return errcode.New(errcode.SecUnsafeAttr, "interop: custom element tag must not be empty", nil)
	}
	c0 := tag[0]
	if c0 < 'a' || c0 > 'z' {
		return errcode.New(errcode.SecUnsafeAttr, "interop: custom element tag must start with a lowercase ASCII letter: "+tag, nil)
	}
	hasHyphen := false
	for i := 1; i < len(tag); i++ {
		c := tag[i]
		if c == '-' {
			hasHyphen = true
			continue
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' {
			continue
		}
		return errcode.New(errcode.SecUnsafeAttr, "interop: invalid character in custom element tag: "+tag, nil)
	}
	if !hasHyphen {
		return errcode.New(errcode.SecUnsafeAttr, "interop: custom element tag must contain at least one '-': "+tag, nil)
	}
	if isReservedCustomElementName(tag) {
		return errcode.New(errcode.SecUnsafeAttr, "interop: reserved HTML custom element tag name: "+tag, nil)
	}
	return nil
}

func isReservedCustomElementName(tag string) bool {
	switch tag {
	case "annotation-xml",
		"color-profile",
		"font-face",
		"font-face-src",
		"font-face-uri",
		"font-face-format",
		"font-face-name",
		"missing-glyph":
		return true
	default:
		return false
	}
}

func normalizeCustomElementOptions(opts CustomElementOptions) (CustomElementOptions, error) {
	out := opts
	if out.ShadowMode == "" {
		out.ShadowMode = "open"
	} else {
		out.ShadowMode = strings.ToLower(strings.TrimSpace(out.ShadowMode))
		if out.ShadowMode == "" {
			out.ShadowMode = "open"
		}
	}
	if out.ShadowMode != "open" && out.ShadowMode != "closed" {
		return CustomElementOptions{}, errcode.New(errcode.AppInvalidConfig, "interop: custom element ShadowMode must be \"open\" or \"closed\"", nil)
	}
	if len(opts.ObservedAttributes) > 0 {
		seen := make(map[string]struct{}, len(opts.ObservedAttributes))
		dedup := make([]string, 0, len(opts.ObservedAttributes))
		for _, raw := range opts.ObservedAttributes {
			name := strings.ToLower(strings.TrimSpace(raw))
			if name == "" {
				continue
			}
			if _, exists := seen[name]; exists {
				continue
			}
			seen[name] = struct{}{}
			dedup = append(dedup, name)
		}
		out.ObservedAttributes = dedup
	} else {
		out.ObservedAttributes = nil
	}
	return out, nil
}

// DefineCustomElement validates tag and opts, ensures the tag has not already
// been defined, and registers a Strict-CSP Custom Element backed by mount.
//
// On js/wasm, it registers an HTMLElement subclass via customElements.define
// using Reflect.construct and Object.setPrototypeOf (zero eval, zero
// new Function). On native builds, it registers the definition for SSR/test
// inspection via MountCustomElementForTest.
func DefineCustomElement(tag string, opts CustomElementOptions, mount CustomElementMount) error {
	if err := ValidateCustomElementTag(tag); err != nil {
		return err
	}
	if mount == nil {
		return errcode.New(errcode.AppInvalidConfig, "interop: custom element mount function must not be nil", nil)
	}
	normOpts, err := normalizeCustomElementOptions(opts)
	if err != nil {
		return err
	}

	def := &customElementDef{
		tag:   tag,
		opts:  normOpts,
		mount: mount,
	}

	customElementMu.Lock()
	defer customElementMu.Unlock()
	if customElements == nil {
		customElements = make(map[string]*customElementDef)
	}
	if _, exists := customElements[tag]; exists {
		return errcode.New(errcode.AppInvalidConfig, "interop: custom element already defined: "+tag, nil)
	}
	if err := defineCustomElementPlatform(def); err != nil {
		return err
	}
	customElements[tag] = def
	return nil
}

func lookupCustomElement(tag string) (*customElementDef, bool) {
	customElementMu.RLock()
	def, ok := customElements[tag]
	customElementMu.RUnlock()
	return def, ok
}

type customElementInstance struct {
	mu       sync.Mutex
	owner    *rx.Owner
	ctx      context.Context
	cancel   context.CancelFunc
	cleanup  func()
	attrs    map[string]*rx.Signal[string]
	disposed bool
}

func newCustomElementInstance(def *customElementDef, host any, initialAttrs map[string]string) *customElementInstance {
	baseCtx, cancel := context.WithCancel(context.Background())
	ctx, owner := rx.NewRootContext(baseCtx)

	attrs := make(map[string]*rx.Signal[string], len(def.opts.ObservedAttributes)+len(initialAttrs))
	for _, name := range def.opts.ObservedAttributes {
		attrs[name] = rx.New("")
	}
	for rawName, val := range initialAttrs {
		name := strings.ToLower(strings.TrimSpace(rawName))
		if name == "" {
			continue
		}
		if sig, ok := attrs[name]; ok {
			sig.Set(val)
		} else {
			attrs[name] = rx.New(val)
		}
	}

	inst := &customElementInstance{
		owner:  owner,
		ctx:    ctx,
		cancel: cancel,
		attrs:  attrs,
	}

	readAttr := func(name string) rx.Read[string] {
		key := strings.ToLower(strings.TrimSpace(name))
		inst.mu.Lock()
		sig, ok := inst.attrs[key]
		if !ok {
			sig = rx.New("")
			inst.attrs[key] = sig
		}
		inst.mu.Unlock()
		return sig
	}

	var cleanup func()
	func() {
		defer func() {
			if r := recover(); r != nil {
				reportCallbackError(ctx, owner, recoverToPanicError(r))
			}
		}()
		cleanup = def.mount(ctx, host, readAttr)
	}()

	inst.mu.Lock()
	alreadyDisposed := inst.disposed
	if !alreadyDisposed {
		inst.cleanup = cleanup
	}
	inst.mu.Unlock()
	if alreadyDisposed && cleanup != nil {
		cleanup()
	}
	return inst
}

func (inst *customElementInstance) setAttr(name, value string) {
	if inst == nil {
		return
	}
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return
	}
	inst.mu.Lock()
	if inst.disposed {
		inst.mu.Unlock()
		return
	}
	sig, ok := inst.attrs[key]
	if !ok {
		sig = rx.New(value)
		inst.attrs[key] = sig
		inst.mu.Unlock()
		return
	}
	inst.mu.Unlock()
	sig.Set(value)
}

func (inst *customElementInstance) getAttr(name string) string {
	if inst == nil {
		return ""
	}
	key := strings.ToLower(strings.TrimSpace(name))
	inst.mu.Lock()
	sig, ok := inst.attrs[key]
	inst.mu.Unlock()
	if !ok {
		return ""
	}
	return sig.Peek()
}

func (inst *customElementInstance) disconnect() {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	if inst.disposed {
		inst.mu.Unlock()
		return
	}
	inst.disposed = true
	owner := inst.owner
	cancel := inst.cancel
	cleanup := inst.cleanup
	inst.cleanup = nil
	inst.mu.Unlock()

	if owner != nil {
		owner.Dispose()
	}
	if cancel != nil {
		cancel()
	}
	if cleanup != nil {
		cleanup()
	}
}
