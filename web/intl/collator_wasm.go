//go:build js && wasm

package intl

import (
	"slices"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func safeIntlCtor(name string) (ctor js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			ctor = js.Undefined()
			ok = false
		}
	}()
	intlRaw, err := interop.SafeGet(nil, "Intl")
	if err != nil {
		return js.Undefined(), false
	}
	intlObj, isJS := intlRaw.(js.Value)
	if !isJS || intlObj.IsUndefined() || intlObj.IsNull() {
		return js.Undefined(), false
	}
	ctorRaw, err := interop.SafeGet(intlObj, name)
	if err != nil {
		return js.Undefined(), false
	}
	ctor, isJS = ctorRaw.(js.Value)
	if !isJS || ctor.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	return ctor, true
}

func safeNewJSObject() (obj js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			obj = js.Undefined()
			ok = false
		}
	}()
	raw, err := interop.SafeGet(nil, "Object")
	if err != nil {
		return js.Undefined(), false
	}
	ctor, isJS := raw.(js.Value)
	if !isJS || ctor.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	return ctor.New(), true
}

func newJSCollator(locale string, opts CollatorOptions) (coll js.Value, ok bool) {
	ctor, ok := safeIntlCtor("Collator")
	if !ok {
		return js.Undefined(), false
	}
	jsOpts, ok := safeNewJSObject()
	if !ok {
		return js.Undefined(), false
	}
	defer func() {
		if recover() != nil {
			coll = js.Undefined()
			ok = false
		}
	}()
	if opts.Sensitivity != "" {
		jsOpts.Set("sensitivity", opts.Sensitivity)
	}
	if opts.Numeric {
		jsOpts.Set("numeric", true)
	}
	if opts.IgnorePunctuation {
		jsOpts.Set("ignorePunctuation", true)
	}
	if opts.CaseFirst != "" {
		jsOpts.Set("caseFirst", opts.CaseFirst)
	}
	return ctor.New(localeArg(locale), jsOpts), true
}

func comparePlatform(locale, a, b string, opts CollatorOptions) int {
	coll, ok := newJSCollator(locale, opts)
	if !ok {
		return compareFallback(locale, a, b, opts)
	}
	var res int
	failed := false
	func() {
		defer func() {
			if recover() != nil {
				failed = true
			}
		}()
		res = normalizeCompareSign(coll.Call("compare", a, b).Float())
	}()
	if failed {
		return compareFallback(locale, a, b, opts)
	}
	return res
}

func sortStringsPlatform(locale string, items []string, opts CollatorOptions) {
	coll, ok := newJSCollator(locale, opts)
	if !ok {
		sortStringsFallback(locale, items, opts)
		return
	}
	failed := false
	slices.SortFunc(items, func(a, b string) int {
		if failed {
			return compareFallback(locale, a, b, opts)
		}
		var res int
		func() {
			defer func() {
				if recover() != nil {
					failed = true
				}
			}()
			res = normalizeCompareSign(coll.Call("compare", a, b).Float())
		}()
		if failed {
			return compareFallback(locale, a, b, opts)
		}
		return res
	})
	if failed {
		sortStringsFallback(locale, items, opts)
	}
}

func formatListPlatform(locale string, items []string, listType ListType, style ListStyle) string {
	ctor, ok := safeIntlCtor("ListFormat")
	if !ok {
		return formatListFallback(locale, items, listType, style)
	}
	jsOpts, ok := safeNewJSObject()
	if !ok {
		return formatListFallback(locale, items, listType, style)
	}
	arrRaw, err := interop.SafeGet(nil, "Array")
	if err != nil {
		return formatListFallback(locale, items, listType, style)
	}
	arrCtor, isJS := arrRaw.(js.Value)
	if !isJS || arrCtor.Type() != js.TypeFunction {
		return formatListFallback(locale, items, listType, style)
	}

	var out string
	failed := false
	func() {
		defer func() {
			if recover() != nil {
				failed = true
			}
		}()
		jsOpts.Set("type", string(listType))
		jsOpts.Set("style", string(style))
		lf := ctor.New(localeArg(locale), jsOpts)
		jsItems := arrCtor.New(len(items))
		for i, item := range items {
			jsItems.SetIndex(i, item)
		}
		out = lf.Call("format", jsItems).String()
	}()
	if failed {
		return formatListFallback(locale, items, listType, style)
	}
	return out
}

func segmentPlatform(locale, text string, g Granularity) []string {
	ctor, ok := safeIntlCtor("Segmenter")
	if !ok {
		return segmentFallback(locale, text, g)
	}
	jsOpts, ok := safeNewJSObject()
	if !ok {
		return segmentFallback(locale, text, g)
	}
	arrRaw, err := interop.SafeGet(nil, "Array")
	if err != nil {
		return segmentFallback(locale, text, g)
	}
	arrCtor, isJS := arrRaw.(js.Value)
	if !isJS || arrCtor.Type() != js.TypeFunction {
		return segmentFallback(locale, text, g)
	}

	var out []string
	failed := false
	func() {
		defer func() {
			if recover() != nil {
				failed = true
			}
		}()
		jsOpts.Set("granularity", string(g))
		seg := ctor.New(localeArg(locale), jsOpts)
		iter := seg.Call("segment", text)
		arr := arrCtor.Call("from", iter)
		n := arr.Length()
		out = make([]string, 0, n)
		for i := 0; i < n; i++ {
			entry := arr.Index(i)
			if raw, sErr := interop.SafeGet(entry, "segment"); sErr == nil {
				if sv, isStr := raw.(js.Value); isStr && sv.Type() == js.TypeString {
					out = append(out, sv.String())
				}
			}
		}
	}()
	if failed {
		return segmentFallback(locale, text, g)
	}
	return out
}
