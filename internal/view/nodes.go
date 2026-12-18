package view

import (
	"context"
	"sync/atomic"
)

// UnmountHook runs just before an element is detached from the DOM,
// while the element handle is still live and connected.
type UnmountHook struct {
	Fn func(handle ElementHandle)
}

func (UnmountHook) isViewItem() {}

// DOMQueryHandle is an optional extension interface implemented by platform
// element handles (Wasm and testkit) to support fluent ElRef DOM escape hatches
// and selector-based event delegation without breaking minimal ElementHandle mocks.
type DOMQueryHandle interface {
	AddClass(classes ...string)
	RemoveClass(classes ...string)
	ToggleClass(class string)
	HasClass(class string) bool
	GetAttr(name string) (string, bool)
	SetAttr(name, value string)
	Dataset() map[string]string
	Closest(selector string) ElementHandle
	Matches(selector string) bool
	Find(selector string) ElementHandle
	FindAll(selector string) []ElementHandle
	AddListener(event string, fn func(EventData), capture bool) (remove func())
	AddDelegatedListener(event, selector string, fn func(EventData, ElementHandle)) (remove func())
}

// DatasetProvider may be implemented by EventData.RawVal on non-Wasm hosts
// (such as testkit) so h.Event.Data can read data-* attributes of the target element.
type DatasetProvider interface {
	EventDataset() map[string]string
}

// DocumentDelegator attaches a single document-level delegated listener and
// returns a cleanup function that removes it.
type DocumentDelegator func(event, selector string, fn func(EventData, ElementHandle)) (remove func())

type documentDelegatorKey struct{}

var defaultDocDelegator atomic.Pointer[DocumentDelegator]

// SetDefaultDocumentDelegator installs the process-wide fallback DocumentDelegator
// (called by the js/wasm runtime on init).
func SetDefaultDocumentDelegator(d DocumentDelegator) {
	if d == nil {
		defaultDocDelegator.Store(nil)
		return
	}
	cp := d
	defaultDocDelegator.Store(&cp)
}

// WithDocumentDelegator attaches a scoped DocumentDelegator to ctx (used by
// testkit so isolated TestDOM instances do not share global state).
func WithDocumentDelegator(ctx context.Context, d DocumentDelegator) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, documentDelegatorKey{}, d)
}

// DocumentDelegatorFromContext returns the DocumentDelegator attached to ctx,
// falling back to the default platform delegator if none is set in ctx.
func DocumentDelegatorFromContext(ctx context.Context) (DocumentDelegator, bool) {
	if ctx != nil {
		if d, ok := ctx.Value(documentDelegatorKey{}).(DocumentDelegator); ok && d != nil {
			return d, true
		}
	}
	if p := defaultDocDelegator.Load(); p != nil && *p != nil {
		return *p, true
	}
	return nil, false
}
