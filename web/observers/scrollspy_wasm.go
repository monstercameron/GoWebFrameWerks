//go:build js && wasm

package observers

import (
	"context"
	"sync"
	"syscall/js"
)

// scrollSpyBand is the rootMargin of the scroll-spy observer. It leaves only
// the top 40% of the viewport as the observed band, so the section that
// reaches the upper part of the screen is the one reported.
const (
	scrollSpyBand      = "0px 0px -60% 0px"
	scrollSpyBandRatio = 0.4
)

// ScrollSpy calls fn with the id of the first section in sections that overlaps
// the top 40% of the viewport, each time that section changes. The sections
// are element ids, and ids missing from the document are skipped. fn is not
// called while no section overlaps that band, so the last section stays
// reported. The observer stops when ctx is done or its rx.Owner is disposed,
// and the returned function stops it at once.
func ScrollSpy(ctx context.Context, sections []string, fn func(id string)) func() {
	if fn == nil || len(sections) == 0 {
		return func() {}
	}
	doc := js.Global().Get("document")
	ctor := js.Global().Get("IntersectionObserver")
	if doc.IsUndefined() || doc.IsNull() || ctor.Type() != js.TypeFunction {
		return func() {}
	}

	var (
		obs    js.Value
		cb     js.Func
		once   sync.Once
		seen   = make(map[string]bool, len(sections))
		inView = make([]bool, len(sections))
		order  = make([]js.Value, 0, len(sections))
		last   string
	)
	stop := func() {
		once.Do(func() {
			defer func() { _ = recover() }()
			if !obs.IsUndefined() && !obs.IsNull() {
				obs.Call("disconnect")
			}
			cb.Release()
		})
	}

	for _, id := range sections {
		if seen[id] || id == "" {
			continue
		}
		el := doc.Call("getElementById", id)
		if el.IsUndefined() || el.IsNull() {
			continue
		}
		seen[id] = true
		order = append(order, el)
	}
	if len(order) == 0 {
		return func() {}
	}

	// The observer only signals that something crossed the band. Its entries
	// are not trusted for state: a section whose edge touches the band keeps its
	// state with no event, so each callback re-reads every section's layout.
	docEl := doc.Get("documentElement")
	cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		defer func() { _ = recover() }()
		bandBottom := jsNumber(docEl.Get("clientHeight")) * scrollSpyBandRatio
		for idx, el := range order {
			rect := el.Call("getBoundingClientRect")
			inView[idx] = jsNumber(rect.Get("bottom")) > 0 && jsNumber(rect.Get("top")) < bandBottom
		}
		for idx := range order {
			if !inView[idx] {
				continue
			}
			if id := order[idx].Get("id").String(); id != last {
				last = id
				fn(id)
			}
			break
		}
		return nil
	})

	opts := js.Global().Get("Object").New()
	opts.Set("rootMargin", scrollSpyBand)
	opts.Set("threshold", 0)
	created := false
	func() {
		defer func() {
			if recover() != nil {
				created = false
			}
		}()
		obs = ctor.New(cb, opts)
		for _, el := range order {
			obs.Call("observe", el)
		}
		created = true
	}()
	if !created {
		stop()
		return func() {}
	}
	registerCleanup(ctx, stop)
	return stop
}

// jsNumber reads a JavaScript number, or 0 for any other value.
func jsNumber(v js.Value) float64 {
	if v.Type() == js.TypeNumber {
		return v.Float()
	}
	return 0
}
