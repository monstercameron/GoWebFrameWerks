//go:build js && wasm

package device

import (
	"context"
	"strings"
	"sync"

	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

// ClipboardWriteText writes text to the browser clipboard via navigator.clipboard.writeText.
func ClipboardWriteText(ctx context.Context, text string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return err
	}
	cb, err := safeGetJS(nav, "clipboard")
	if err != nil {
		return err
	}
	if cb.IsUndefined() || cb.IsNull() {
		return ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.ClipboardWriteText")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	p, err := safeCallDeviceJS(cb, "writeText", text)
	if err != nil {
		return err
	}
	_, err = awaitPromise(ctx, p)
	return err
}

// ClipboardWriteTextAsync starts navigator.clipboard.writeText synchronously,
// so a trusted user-activation handler can call it. It does not wait for the
// promise, and it may run inside event dispatch, where ClipboardWriteText
// refuses to run.
//
// done is called exactly once. It runs before this function returns when the
// write cannot start (no clipboard, unsupported, a synchronous throw, or ctx
// already done). Otherwise it runs later, when the promise settles or ctx is
// done first. A denied permission reports ErrPermissionDenied. Cancelling ctx
// only stops the wait; the browser write may still complete. done may be nil.
func ClipboardWriteTextAsync(ctx context.Context, text string, done func(error)) {
	if done == nil {
		done = func(error) {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		done(err)
		return
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		done(err)
		return
	}
	cb, err := safeGetJS(nav, "clipboard")
	if err != nil {
		done(err)
		return
	}
	if cb.IsUndefined() || cb.IsNull() {
		done(ErrUnavailable)
		return
	}
	p, err := safeCallDeviceJS(cb, "writeText", text)
	if err != nil {
		done(err)
		return
	}
	if p.IsUndefined() || p.IsNull() || !hasJSFunction(p, "then") {
		done(ErrUnavailable)
		return
	}
	awaitClipboardPromise(ctx, p, done)
}

// awaitClipboardPromise calls done once with the outcome of p, or with ctx's
// error if ctx ends first. The JS callbacks are released only after p settles,
// so a cancelled wait does not free a callback the browser can still call.
// The goroutine lives until p settles, the same bound awaitPromise has.
func awaitClipboardPromise(ctx context.Context, p js.Value, done func(error)) {
	ch := make(chan promiseResult, 1)
	var sendOnce sync.Once
	send := func(res promiseResult) {
		sendOnce.Do(func() { ch <- res })
	}
	thenFn := js.FuncOf(func(js.Value, []js.Value) any {
		send(promiseResult{})
		return nil
	})
	catchFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		send(promiseResult{err: jsValueError(reason)})
		return nil
	})
	if _, err := safeCallDeviceJS(p, "then", thenFn, catchFn); err != nil {
		thenFn.Release()
		catchFn.Release()
		done(err)
		return
	}
	go func() {
		select {
		case res := <-ch:
			done(res.err)
		case <-ctx.Done():
			done(ctx.Err())
			<-ch
		}
		thenFn.Release()
		catchFn.Release()
	}()
}

// ClipboardReadText reads text from the browser clipboard via navigator.clipboard.readText.
func ClipboardReadText(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return "", err
	}
	cb, err := safeGetJS(nav, "clipboard")
	if err != nil {
		return "", err
	}
	if cb.IsUndefined() || cb.IsNull() {
		return "", ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.ClipboardReadText")
	if jsutil.InEventDispatch(ctx) {
		return "", jsutil.ErrBlockingInEventHandler
	}
	p, err := safeCallDeviceJS(cb, "readText")
	if err != nil {
		return "", err
	}
	val, err := awaitPromise(ctx, p)
	if err != nil {
		return "", err
	}
	return val.String(), nil
}

// ReadClipboardImage reads image bytes and MIME type via navigator.clipboard.read().
func ReadClipboardImage(ctx context.Context) (data []byte, mimeType string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return nil, "", err
	}
	cb, err := safeGetJS(nav, "clipboard")
	if err != nil {
		return nil, "", err
	}
	if cb.IsUndefined() || cb.IsNull() {
		return nil, "", ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.ReadClipboardImage")
	if jsutil.InEventDispatch(ctx) {
		return nil, "", jsutil.ErrBlockingInEventHandler
	}
	p, err := safeCallDeviceJS(cb, "read")
	if err != nil {
		return nil, "", err
	}
	items, err := awaitPromise(ctx, p)
	if err != nil {
		return nil, "", err
	}
	if items.IsUndefined() || items.IsNull() {
		return nil, "", ErrUnavailable
	}
	lenVal, err := safeGetJS(items, "length")
	if err != nil {
		return nil, "", err
	}
	if lenVal.Type() != js.TypeNumber || lenVal.Int() <= 0 {
		return nil, "", ErrUnavailable
	}
	u8Ctor, err := safeGetJS(nil, "Uint8Array")
	if err != nil {
		return nil, "", err
	}
	if u8Ctor.Type() != js.TypeFunction {
		return nil, "", ErrUnavailable
	}

	n := lenVal.Int()
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		item := items.Index(i)
		if item.IsUndefined() || item.IsNull() {
			continue
		}
		typesVal, tErr := safeGetJS(item, "types")
		if tErr != nil || typesVal.IsUndefined() || typesVal.IsNull() {
			continue
		}
		tLenVal, tlErr := safeGetJS(typesVal, "length")
		if tlErr != nil || tLenVal.Type() != js.TypeNumber {
			continue
		}
		var imgMime string
		for j := 0; j < tLenVal.Int(); j++ {
			t := typesVal.Index(j)
			if t.Type() == js.TypeString && strings.HasPrefix(strings.ToLower(t.String()), "image/") {
				imgMime = t.String()
				break
			}
		}
		if imgMime == "" {
			continue
		}
		blobP, err := safeCallDeviceJS(item, "getType", imgMime)
		if err != nil {
			return nil, "", err
		}
		blob, err := awaitPromise(ctx, blobP)
		if err != nil {
			return nil, "", err
		}
		if blob.IsUndefined() || blob.IsNull() {
			return nil, "", ErrUnavailable
		}
		bufP, err := safeCallDeviceJS(blob, "arrayBuffer")
		if err != nil {
			return nil, "", err
		}
		buf, err := awaitPromise(ctx, bufP)
		if err != nil {
			return nil, "", err
		}
		u8, err := safeNewDeviceJS(u8Ctor, buf)
		if err != nil {
			return nil, "", err
		}
		byteLenVal, err := safeGetJS(u8, "byteLength")
		if err != nil {
			return nil, "", err
		}
		byteLen := byteLenVal.Int()
		out := make([]byte, byteLen)
		if byteLen > 0 {
			js.CopyBytesToGo(out, u8)
		}
		return out, imgMime, nil
	}
	return nil, "", ErrUnavailable
}

// WriteClipboardImage writes an image blob via navigator.clipboard.write([new ClipboardItem({[mimeType]: blob})]).
func WriteClipboardImage(ctx context.Context, mimeType string, data []byte) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return err
	}
	cb, err := safeGetJS(nav, "clipboard")
	if err != nil {
		return err
	}
	if cb.IsUndefined() || cb.IsNull() {
		return ErrUnavailable
	}
	writeFn, err := safeGetJS(cb, "write")
	if err != nil {
		return err
	}
	if writeFn.Type() != js.TypeFunction {
		return ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.WriteClipboardImage")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}

	clipItemCtor, err := safeGetJS(nil, "ClipboardItem")
	if err != nil {
		return err
	}
	blobCtor, err := safeGetJS(nil, "Blob")
	if err != nil {
		return err
	}
	u8Ctor, err := safeGetJS(nil, "Uint8Array")
	if err != nil {
		return err
	}
	arrCtor, err := safeGetJS(nil, "Array")
	if err != nil {
		return err
	}
	objCtor, err := safeGetJS(nil, "Object")
	if err != nil {
		return err
	}
	if clipItemCtor.Type() != js.TypeFunction ||
		blobCtor.Type() != js.TypeFunction ||
		u8Ctor.Type() != js.TypeFunction ||
		arrCtor.Type() != js.TypeFunction ||
		objCtor.Type() != js.TypeFunction {
		return ErrUnavailable
	}

	mime := normalizeClipboardImageMIME(mimeType)
	u8, err := safeNewDeviceJS(u8Ctor, len(data))
	if err != nil {
		return err
	}
	if len(data) > 0 {
		js.CopyBytesToJS(u8, data)
	}
	parts, err := safeNewDeviceJS(arrCtor, 1)
	if err != nil {
		return err
	}
	parts.SetIndex(0, u8)
	blobOpts, err := safeNewDeviceJS(objCtor)
	if err != nil {
		return err
	}
	if err := safeSetJS(blobOpts, "type", mime); err != nil {
		return err
	}
	blob, err := safeNewDeviceJS(blobCtor, parts, blobOpts)
	if err != nil {
		return err
	}

	itemMap, err := safeNewDeviceJS(objCtor)
	if err != nil {
		return err
	}
	if err := safeSetJS(itemMap, mime, blob); err != nil {
		return err
	}
	clipItem, err := safeNewDeviceJS(clipItemCtor, itemMap)
	if err != nil {
		return err
	}
	items, err := safeNewDeviceJS(arrCtor, 1)
	if err != nil {
		return err
	}
	items.SetIndex(0, clipItem)

	p, err := safeCallDeviceJS(cb, "write", items)
	if err != nil {
		return err
	}
	_, err = awaitPromise(ctx, p)
	return err
}
