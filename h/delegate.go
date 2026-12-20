package h

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// runDelegated runs one dispatch of a delegated listener registered under ctx.
// Writes made by fn flush once, as they do inside app event handlers. A panic
// goes to the owner's error boundary when one handles it, so it does not escape
// the JavaScript callback or stop other listeners. A panic that no boundary
// handles is re-raised after the batch ends, so it is never dropped silently.
func runDelegated(ctx context.Context, fn func()) {
	owner, _ := rx.OwnerFromContext(ctx)
	var unhandled any
	rx.Batch(ctx, func() {
		defer func() {
			r := recover()
			if r == nil {
				return
			}
			if owner != nil && owner.ReportError(delegatedPanicError(r)) {
				return
			}
			unhandled = r
		}()
		fn()
	})
	if unhandled != nil {
		panic(errcode.New(errcode.ConcPanic, "delegated event handler panicked", delegatedPanicCause(unhandled)))
	}
}

// delegatedPanicError wraps a recovered delegated-handler panic as a coded error.
func delegatedPanicError(r any) error {
	return errcode.New(errcode.ConcPanic, "delegated event handler panicked", delegatedPanicCause(r))
}

// delegatedPanicCause keeps the panic value's message: an error is the cause
// itself and a string becomes a coded error carrying it. Any other type gets a
// fixed message, because naming it would need fmt or reflect, which the wasm
// core avoids.
func delegatedPanicCause(r any) error {
	switch v := r.(type) {
	case error:
		return v
	case string:
		return errcode.New(errcode.ConcPanic, v, nil)
	}
	return errcode.New(errcode.ConcPanic, "non-error panic value", nil)
}

func buildDelegatedEvent(d view.EventData, matched view.ElementHandle) Event {
	var (
		ref *ElRef
		ds  map[string]string
	)
	if matched != nil {
		ref = newElRef(matched)
		if qh, ok := matched.(view.DOMQueryHandle); ok {
			ds = qh.Dataset()
		}
	}
	return Event{
		data:      d,
		dataset:   ds,
		matchedEl: ref,
	}
}

// Delegate attaches a single delegated listener for eventType to the element
// this Item is applied to. When a bubbling event matches selector on the target
// or any descendant inside this container, fn receives the Event with Data/DataInt
// and MatchedEl populated from the matched element.
//
// The listener is automatically removed when the element's owning rx.Owner disposes.
func Delegate(eventType, selector string, fn func(e Event)) Item {
	if eventType == "" || selector == "" || fn == nil {
		return nil
	}
	return view.MountHook{
		Fn: func(ctx context.Context, handle view.ElementHandle) {
			qh, ok := handle.(view.DOMQueryHandle)
			if !ok || qh == nil {
				return
			}
			remove := qh.AddDelegatedListener(eventType, selector, func(d view.EventData, matched view.ElementHandle) {
				runDelegated(ctx, func() { fn(buildDelegatedEvent(d, matched)) })
			})
			if remove != nil {
				if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
					o.OnCleanup(remove)
				}
			}
		},
	}
}

// DelegateDocument installs a single document-level delegated listener for
// eventType matching selector. The listener is automatically removed when the
// rx.Owner attached to ctx disposes.
//
// Works on both js/wasm (real document) and native testkit (scoped TestDOM root).
func DelegateDocument(ctx context.Context, eventType, selector string, fn func(e Event)) {
	if eventType == "" || selector == "" || fn == nil {
		return
	}
	delegator, ok := view.DocumentDelegatorFromContext(ctx)
	if !ok || delegator == nil {
		delegator = platformDocumentDelegator()
	}
	if delegator == nil {
		return
	}
	remove := delegator(eventType, selector, func(d view.EventData, matched view.ElementHandle) {
		runDelegated(ctx, func() { fn(buildDelegatedEvent(d, matched)) })
	})
	if remove != nil {
		if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
			o.OnCleanup(remove)
		}
	}
}
