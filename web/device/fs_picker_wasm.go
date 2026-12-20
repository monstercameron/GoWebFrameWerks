//go:build js && wasm

package device

import (
	"context"
	"errors"
	"strings"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func fsWindowObject() (js.Value, bool) {
	if raw, err := interop.SafeGet(nil, "window"); err == nil {
		if w, ok := raw.(js.Value); ok && !w.IsUndefined() && !w.IsNull() {
			return w, true
		}
	}
	g := js.Global()
	if g.IsUndefined() || g.IsNull() {
		return js.Undefined(), false
	}
	return g, true
}

func hasJSFunction(target js.Value, prop string) bool {
	if target.IsUndefined() || target.IsNull() {
		return false
	}
	raw, err := interop.SafeGet(target, prop)
	if err != nil {
		return false
	}
	fn, ok := raw.(js.Value)
	return ok && fn.Type() == js.TypeFunction
}

func supportsFileSystemAccessPlatform() bool {
	win, ok := fsWindowObject()
	if !ok {
		return false
	}
	return hasJSFunction(win, "showOpenFilePicker") && hasJSFunction(win, "showSaveFilePicker")
}

func openFilePlatform(ctx context.Context, opts OpenFileOptions) ([]PickedFile, error) {
	if win, ok := fsWindowObject(); ok && hasJSFunction(win, "showOpenFilePicker") {
		return openFileViaShowPicker(ctx, win, opts)
	}
	return openFileViaInputFallback(ctx, opts)
}

func saveFilePlatform(ctx context.Context, data []byte, opts SaveFileOptions) error {
	if win, ok := fsWindowObject(); ok && hasJSFunction(win, "showSaveFilePicker") {
		return saveFileViaShowPicker(ctx, win, data, opts)
	}
	return DownloadBlob(ctx, opts.SuggestedName, saveFallbackMIMEType(opts), data)
}

func openFileViaShowPicker(ctx context.Context, win js.Value, opts OpenFileOptions) ([]PickedFile, error) {
	devhook.AssertNotInEventDispatch(ctx, "device.OpenFile")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}
	objCtor := js.Global().Get("Object")
	if objCtor.Type() != js.TypeFunction {
		return nil, ErrUnavailable
	}
	jsOpts := objCtor.New()
	jsOpts.Set("multiple", opts.Multiple)
	if typesArr, ok := buildPickerTypesJS(opts.Accept); ok {
		jsOpts.Set("types", typesArr)
	}

	p, err := safeCallJS(win, "showOpenFilePicker", jsOpts)
	if err != nil {
		return nil, err
	}
	handles, err := awaitPickerPromise(ctx, p)
	if err != nil {
		return nil, err
	}
	if handles.IsUndefined() || handles.IsNull() {
		return nil, ErrPickerCancelled
	}
	lenRaw, err := interop.SafeGet(handles, "length")
	if err != nil {
		return nil, classifyPickerErrorMessage(err.Error())
	}
	lenVal, ok := lenRaw.(js.Value)
	if !ok || lenVal.Type() != js.TypeNumber || lenVal.Int() <= 0 {
		return nil, ErrPickerCancelled
	}

	n := lenVal.Int()
	out := make([]PickedFile, 0, n)
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		handle := handles.Index(i)
		if handle.IsUndefined() || handle.IsNull() {
			continue
		}
		fp, err := safeCallJS(handle, "getFile")
		if err != nil {
			return nil, err
		}
		jsFile, err := awaitPickerPromise(ctx, fp)
		if err != nil {
			return nil, err
		}
		picked, err := readPickedJSFile(ctx, jsFile, opts.MaxBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, picked)
	}
	if len(out) == 0 {
		return nil, ErrPickerCancelled
	}
	return out, nil
}

type inputPickerResult struct {
	files js.Value
	err   error
}

func openFileViaInputFallback(ctx context.Context, opts OpenFileOptions) ([]PickedFile, error) {
	devhook.AssertNotInEventDispatch(ctx, "device.OpenFile")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	docRaw, err := interop.SafeGet(nil, "document")
	if err != nil {
		return nil, classifyPickerErrorMessage(err.Error())
	}
	doc, ok := docRaw.(js.Value)
	if !ok || doc.IsUndefined() || doc.IsNull() {
		return nil, ErrUnavailable
	}
	input, err := safeCallJS(doc, "createElement", "input")
	if err != nil || input.IsUndefined() || input.IsNull() {
		if err != nil {
			return nil, err
		}
		return nil, ErrUnavailable
	}

	input.Set("type", "file")
	input.Set("hidden", true)
	if opts.Multiple {
		input.Set("multiple", true)
	}
	if accept := FormatAcceptAttribute(opts.Accept); accept != "" {
		input.Set("accept", accept)
	}

	var body js.Value
	attached := false
	if bodyRaw, bErr := interop.SafeGet(doc, "body"); bErr == nil {
		if b, ok := bodyRaw.(js.Value); ok && !b.IsUndefined() && !b.IsNull() {
			if _, appendErr := safeCallJS(b, "appendChild", input); appendErr == nil {
				body = b
				attached = true
			}
		}
	}

	ch := make(chan inputPickerResult, 1)
	var sendOnce sync.Once
	send := func(res inputPickerResult) {
		sendOnce.Do(func() {
			ch <- res
		})
	}

	var changeFn, cancelFn js.Func
	changeFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		filesRaw, fErr := interop.SafeGet(input, "files")
		if fErr != nil {
			send(inputPickerResult{err: classifyPickerErrorMessage(fErr.Error())})
			return nil
		}
		filesVal, ok := filesRaw.(js.Value)
		if !ok || filesVal.IsUndefined() || filesVal.IsNull() {
			send(inputPickerResult{err: ErrPickerCancelled})
			return nil
		}
		lenRaw, lErr := interop.SafeGet(filesVal, "length")
		if lErr != nil {
			send(inputPickerResult{err: classifyPickerErrorMessage(lErr.Error())})
			return nil
		}
		lenVal, ok := lenRaw.(js.Value)
		if !ok || lenVal.Type() != js.TypeNumber || lenVal.Int() <= 0 {
			send(inputPickerResult{err: ErrPickerCancelled})
			return nil
		}
		send(inputPickerResult{files: filesVal})
		return nil
	})
	cancelFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		send(inputPickerResult{err: ErrPickerCancelled})
		return nil
	})

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			_, _ = safeCallJS(input, "removeEventListener", "change", changeFn)
			_, _ = safeCallJS(input, "removeEventListener", "cancel", cancelFn)
			if attached {
				if _, remErr := safeCallJS(body, "removeChild", input); remErr != nil {
					_, _ = safeCallJS(input, "remove")
				}
			} else {
				_, _ = safeCallJS(input, "remove")
			}
			changeFn.Release()
			cancelFn.Release()
		})
	}
	defer cleanup()

	if _, err := safeCallJS(input, "addEventListener", "change", changeFn); err != nil {
		return nil, err
	}
	if _, err := safeCallJS(input, "addEventListener", "cancel", cancelFn); err != nil {
		return nil, err
	}
	if _, err := safeCallJS(input, "click"); err != nil {
		return nil, err
	}

	var filesVal js.Value
	select {
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		filesVal = res.files
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	// Snapshot File objects before detaching the temporary <input> node and
	// releasing all event listener js.Funcs.
	jsFiles := snapshotFileList(filesVal)
	cleanup()
	if len(jsFiles) == 0 {
		return nil, ErrPickerCancelled
	}

	out := make([]PickedFile, 0, len(jsFiles))
	for _, jsFile := range jsFiles {
		picked, err := readPickedJSFile(ctx, jsFile, opts.MaxBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, picked)
	}
	return out, nil
}

func snapshotFileList(filesVal js.Value) []js.Value {
	if filesVal.IsUndefined() || filesVal.IsNull() {
		return nil
	}
	lenRaw, err := interop.SafeGet(filesVal, "length")
	if err != nil {
		return nil
	}
	lenVal, ok := lenRaw.(js.Value)
	if !ok || lenVal.Type() != js.TypeNumber || lenVal.Int() <= 0 {
		return nil
	}
	n := lenVal.Int()
	out := make([]js.Value, 0, n)
	for i := 0; i < n; i++ {
		item := filesVal.Index(i)
		if !item.IsUndefined() && !item.IsNull() {
			out = append(out, item)
		}
	}
	return out
}

func saveFileViaShowPicker(ctx context.Context, win js.Value, data []byte, opts SaveFileOptions) error {
	devhook.AssertNotInEventDispatch(ctx, "device.SaveFile")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	objCtor := js.Global().Get("Object")
	u8Ctor := js.Global().Get("Uint8Array")
	if objCtor.Type() != js.TypeFunction || u8Ctor.Type() != js.TypeFunction {
		return ErrUnavailable
	}

	jsOpts := objCtor.New()
	if name := strings.TrimSpace(opts.SuggestedName); name != "" {
		jsOpts.Set("suggestedName", sanitizeDownloadFilename(name))
	}
	if typesArr, ok := buildPickerTypesJS(opts.Accept); ok {
		jsOpts.Set("types", typesArr)
	}

	p, err := safeCallJS(win, "showSaveFilePicker", jsOpts)
	if err != nil {
		return err
	}
	handle, err := awaitPickerPromise(ctx, p)
	if err != nil {
		return err
	}
	if handle.IsUndefined() || handle.IsNull() {
		return ErrPickerCancelled
	}

	wp, err := safeCallJS(handle, "createWritable")
	if err != nil {
		return err
	}
	writable, err := awaitPickerPromise(ctx, wp)
	if err != nil {
		return err
	}
	if writable.IsUndefined() || writable.IsNull() {
		return ErrUnavailable
	}

	u8 := u8Ctor.New(len(data))
	if len(data) > 0 {
		js.CopyBytesToJS(u8, data)
	}

	writeP, err := safeCallJS(writable, "write", u8)
	if err != nil {
		abortWritableBestEffort(writable)
		return err
	}
	if _, err := awaitPickerPromise(ctx, writeP); err != nil {
		abortWritableBestEffort(writable)
		return err
	}

	closeP, err := safeCallJS(writable, "close")
	if err != nil {
		return err
	}
	_, err = awaitPickerPromise(ctx, closeP)
	return err
}

func abortWritableBestEffort(writable js.Value) {
	if _, err := safeCallJS(writable, "abort"); err != nil {
		_, _ = safeCallJS(writable, "close")
	}
}

func readPickedJSFile(ctx context.Context, jsFile js.Value, maxBytes int64) (PickedFile, error) {
	if err := ctx.Err(); err != nil {
		return PickedFile{}, err
	}
	if jsFile.IsUndefined() || jsFile.IsNull() {
		return PickedFile{}, ErrUnavailable
	}
	var name, mime string
	var declaredSize int64
	if raw, err := interop.SafeGet(jsFile, "name"); err == nil {
		if v, ok := raw.(js.Value); ok && v.Type() == js.TypeString {
			name = v.String()
		}
	}
	if raw, err := interop.SafeGet(jsFile, "type"); err == nil {
		if v, ok := raw.(js.Value); ok && v.Type() == js.TypeString {
			mime = v.String()
		}
	}
	if raw, err := interop.SafeGet(jsFile, "size"); err == nil {
		if v, ok := raw.(js.Value); ok && v.Type() == js.TypeNumber {
			declaredSize = int64(v.Float())
		}
	}
	if maxBytes > 0 && declaredSize > maxBytes {
		return PickedFile{}, ErrPickerTooLarge
	}

	p, err := safeCallJS(jsFile, "arrayBuffer")
	if err != nil {
		return PickedFile{}, err
	}
	bufVal, err := awaitPickerPromise(ctx, p)
	if err != nil {
		return PickedFile{}, err
	}
	u8Ctor := js.Global().Get("Uint8Array")
	if u8Ctor.Type() != js.TypeFunction {
		return PickedFile{}, ErrUnavailable
	}
	u8 := u8Ctor.New(bufVal)
	byteLen := u8.Get("byteLength").Int()
	if maxBytes > 0 && int64(byteLen) > maxBytes {
		return PickedFile{}, ErrPickerTooLarge
	}
	var data []byte
	if byteLen > 0 {
		data = make([]byte, byteLen)
		js.CopyBytesToGo(data, u8)
	}
	return PickedFile{
		Name: name,
		Type: mime,
		Size: int64(len(data)),
		Data: data,
	}, nil
}

func buildPickerTypesJS(accept []FilePickerAccept) (js.Value, bool) {
	if len(accept) == 0 {
		return js.Undefined(), false
	}
	objCtor := js.Global().Get("Object")
	arrCtor := js.Global().Get("Array")
	if objCtor.Type() != js.TypeFunction || arrCtor.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	entries := make([]js.Value, 0, len(accept))
	for _, a := range accept {
		mime := normalizePickerMIMEType(a.MIMEType)
		exts := normalizePickerExtensions(a.Extensions)
		if mime == "" && len(exts) == 0 {
			continue
		}
		if mime == "" {
			mime = "application/octet-stream"
		}
		extArr := arrCtor.New(len(exts))
		for i, ext := range exts {
			extArr.SetIndex(i, ext)
		}
		acceptObj := objCtor.New()
		acceptObj.Set(mime, extArr)

		entry := objCtor.New()
		if desc := strings.TrimSpace(a.Description); desc != "" {
			entry.Set("description", desc)
		}
		entry.Set("accept", acceptObj)
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return js.Undefined(), false
	}
	typesArr := arrCtor.New(len(entries))
	for i, e := range entries {
		typesArr.SetIndex(i, e)
	}
	return typesArr, true
}

func safeCallJS(target js.Value, method string, args ...any) (val js.Value, err error) {
	if target.IsUndefined() || target.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	fnRaw, getErr := interop.SafeGet(target, method)
	if getErr != nil {
		return js.Undefined(), classifyPickerErrorMessage(getErr.Error())
	}
	fn, ok := fnRaw.(js.Value)
	if !ok || fn.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToPickerError(r)
		}
	}()
	return target.Call(method, args...), nil
}

func awaitPickerPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch(ctx, "device.awaitPickerPromise")
	if jsutil.InEventDispatch(ctx) {
		suppressUnhandledPromise(p)
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	if err := ctx.Err(); err != nil {
		return js.Undefined(), err
	}
	if p.IsUndefined() || p.IsNull() || (p.Type() != js.TypeObject && p.Type() != js.TypeFunction) {
		return js.Undefined(), ErrUnavailable
	}
	if !hasJSFunction(p, "then") {
		return js.Undefined(), ErrUnavailable
	}

	ch := make(chan promiseResult, 1)
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		ch <- promiseResult{val: v}
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		ch <- promiseResult{err: pickerJSError(reason)}
		return nil
	})

	if _, callErr := safeCallJS(p, "then", thenFn, catchFn); callErr != nil {
		thenFn.Release()
		catchFn.Release()
		return js.Undefined(), callErr
	}

	select {
	case res := <-ch:
		thenFn.Release()
		catchFn.Release()
		return res.val, res.err
	case <-ctx.Done():
		go func() {
			<-ch
			thenFn.Release()
			catchFn.Release()
		}()
		return js.Undefined(), ctx.Err()
	}
}

func pickerJSError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("device: file picker request rejected")
	}
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		if nameRaw, err := interop.SafeGet(v, "name"); err == nil {
			if nameVal, ok := nameRaw.(js.Value); ok && nameVal.Type() == js.TypeString {
				switch nameVal.String() {
				case "AbortError":
					return ErrPickerCancelled
				case "NotAllowedError", "SecurityError":
					return ErrPermissionDenied
				}
			}
		}
		if msgRaw, err := interop.SafeGet(v, "message"); err == nil {
			if msgVal, ok := msgRaw.(js.Value); ok && msgVal.Type() == js.TypeString && msgVal.String() != "" {
				return classifyPickerErrorMessage(msgVal.String())
			}
		}
	}
	return classifyPickerErrorMessage(v.String())
}

func classifyPickerErrorMessage(msg string) error {
	if strings.Contains(msg, "AbortError") {
		return ErrPickerCancelled
	}
	if strings.Contains(msg, "NotAllowedError") || strings.Contains(msg, "SecurityError") {
		return ErrPermissionDenied
	}
	return errors.New("device: " + msg)
}

func panicValToPickerError(r any) error {
	if r == nil {
		return nil
	}
	switch v := r.(type) {
	case js.Error:
		return pickerJSError(v.Value)
	case js.Value:
		return pickerJSError(v)
	case error:
		return classifyPickerErrorMessage(v.Error())
	case string:
		return classifyPickerErrorMessage(v)
	default:
		return errors.New("device: file picker invocation failed")
	}
}
