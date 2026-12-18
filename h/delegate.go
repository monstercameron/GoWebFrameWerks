package h

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
				fn(buildDelegatedEvent(d, matched))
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
		fn(buildDelegatedEvent(d, matched))
	})
	if remove != nil {
		if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
			o.OnCleanup(remove)
		}
	}
}
