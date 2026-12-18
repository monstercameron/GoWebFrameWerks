//go:build !js || !wasm

package interop

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func defineCustomElementPlatform(_ *customElementDef) error {
	return nil
}

// TestCustomElement represents a mounted Custom Element instance for native
// go test verification without a browser runtime.
type TestCustomElement struct {
	Tag        string
	ShadowDOM  bool
	ShadowMode string
	inst       *customElementInstance
}

// MountCustomElementForTest mounts a previously defined Custom Element tag
// with initialAttrs and returns a handle to drive reactive attribute updates
// and disconnect lifecycle cleanup natively in unit tests.
func MountCustomElementForTest(tag string, initialAttrs map[string]string) (*TestCustomElement, error) {
	def, ok := lookupCustomElement(tag)
	if !ok {
		return nil, errcode.New(errcode.AppInvalidConfig, "interop: custom element is not defined: "+tag, nil)
	}
	el := &TestCustomElement{
		Tag:        def.tag,
		ShadowDOM:  def.opts.ShadowDOM,
		ShadowMode: def.opts.ShadowMode,
	}
	el.inst = newCustomElementInstance(def, el, initialAttrs)
	return el, nil
}

// SetAttr updates an attribute on the test element, triggering any reactive
// subscribers reading that attribute's signal.
func (e *TestCustomElement) SetAttr(name, value string) {
	if e == nil || e.inst == nil {
		return
	}
	e.inst.setAttr(name, value)
}

// Attr returns the current untracked value of name on the test element.
func (e *TestCustomElement) Attr(name string) string {
	if e == nil || e.inst == nil {
		return ""
	}
	return e.inst.getAttr(name)
}

// Context returns the lifecycle context passed to the element's mount callback.
func (e *TestCustomElement) Context() context.Context {
	if e == nil || e.inst == nil {
		return context.Background()
	}
	return e.inst.ctx
}

// Owner returns the reactive *rx.Owner created for this mounted element instance.
func (e *TestCustomElement) Owner() *rx.Owner {
	if e == nil || e.inst == nil {
		return nil
	}
	return e.inst.owner
}

// Disconnect simulates disconnectedCallback, disposing the element's *rx.Owner
// and invoking the mount cleanup callback exactly once.
func (e *TestCustomElement) Disconnect() {
	if e == nil || e.inst == nil {
		return
	}
	e.inst.disconnect()
}
