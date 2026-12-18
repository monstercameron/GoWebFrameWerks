//go:build js && wasm

package storage

import (
	"context"
	"errors"
	"strings"
	"sync"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

// Storage is a no-op handle on js/wasm where browser storage APIs are used directly.
type Storage struct{}

// NewMemoryStorage returns a Storage handle for API parity with native builds.
func NewMemoryStorage() *Storage {
	return &Storage{}
}

// WithStorage returns ctx unchanged on js/wasm.
func WithStorage(ctx context.Context, _ *Storage) context.Context {
	return ctx
}

var (
	wasmFallbackReg   = newKeyRegistry()
	storageListenerMu sync.Mutex
	storageListenerOn bool
)

func ensureStorageListener() {
	storageListenerMu.Lock()
	defer storageListenerMu.Unlock()
	if storageListenerOn {
		return
	}
	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return
	}
	localStore, _ := jsutil.SafeGet(win, "localStorage")
	sessionStore, _ := jsutil.SafeGet(win, "sessionStorage")
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		ev := args[0]
		keyVal := ev.Get("key")
		if keyVal.Type() != js.TypeString {
			return nil
		}
		key := keyVal.String()
		area := AreaLocal
		evArea := ev.Get("storageArea")
		if !sessionStore.IsUndefined() && !sessionStore.IsNull() && evArea.Equal(sessionStore) {
			area = AreaSession
		} else if !localStore.IsUndefined() && !localStore.IsNull() && !evArea.Equal(localStore) {
			return nil
		}
		newVal := ev.Get("newValue")
		removed := newVal.IsNull() || newVal.IsUndefined()
		var raw string
		if !removed {
			raw = newVal.String()
		}

		wasmFallbackReg.notifyRemote(area, key, raw, removed)
		rtRegistriesMu.Lock()
		regs := make([]*keyRegistry, 0, len(rtRegistries))
		for _, reg := range rtRegistries {
			regs = append(regs, reg)
		}
		rtRegistriesMu.Unlock()
		for _, reg := range regs {
			reg.notifyRemote(area, key, raw, removed)
		}
		return nil
	})
	var attached bool
	func() {
		defer func() {
			if recover() != nil {
				cb.Release()
			}
		}()
		win.Call("addEventListener", "storage", cb)
		attached = true
	}()
	if attached {
		storageListenerOn = true
	}
}

func jsStorageArea(area Area) (js.Value, error) {
	prop := "localStorage"
	if area == AreaSession {
		prop = "sessionStorage"
	}
	res, panicVal := jsutil.SafeGet(js.Global(), prop)
	if panicVal != nil {
		return js.Undefined(), classifyJSError(panicVal)
	}
	if res.IsUndefined() || res.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	return res, nil
}

func callJSStorage(fn func() error) error {
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = classifyJSError(r)
			}
		}()
		err = fn()
	}()
	return err
}

func classifyJSError(r any) error {
	switch v := r.(type) {
	case js.Error:
		msg := v.Error()
		if strings.Contains(msg, "SecurityError") {
			return ErrSecurity
		}
		if strings.Contains(msg, "QuotaExceededError") {
			return ErrQuotaExceeded
		}
		return errors.New("storage: " + msg)
	case error:
		msg := v.Error()
		if strings.Contains(msg, "SecurityError") {
			return ErrSecurity
		}
		if strings.Contains(msg, "QuotaExceededError") {
			return ErrQuotaExceeded
		}
		return v
	default:
		return ErrSecurity
	}
}

func storageAdapter(ctx context.Context, area Area) (
	reg *keyRegistry,
	readFn func(key string) (string, bool, error),
	writeFn func(key, val string) error,
	removeFn func(key string) error,
) {
	ensureStorageListener()
	reg = registryForContext(ctx, wasmFallbackReg)

	readFn = func(key string) (string, bool, error) {
		store, err := jsStorageArea(area)
		if err != nil {
			return "", false, err
		}
		var raw string
		var found bool
		err = callJSStorage(func() error {
			v := store.Call("getItem", key)
			if !v.IsNull() && !v.IsUndefined() {
				raw = v.String()
				found = true
			}
			return nil
		})
		return raw, found, err
	}
	writeFn = func(key, val string) error {
		store, err := jsStorageArea(area)
		if err != nil {
			return err
		}
		return callJSStorage(func() error {
			store.Call("setItem", key, val)
			return nil
		})
	}
	removeFn = func(key string) error {
		store, err := jsStorageArea(area)
		if err != nil {
			return err
		}
		return callJSStorage(func() error {
			store.Call("removeItem", key)
			return nil
		})
	}
	return reg, readFn, writeFn, removeFn
}

func splitOPFSPath(path string) ([]string, error) {
	trimmed := strings.TrimSpace(path)
	trimmed = strings.TrimPrefix(trimmed, "/")
	if trimmed == "" {
		return nil, ErrInvalidPath
	}
	parts := strings.Split(trimmed, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return nil, ErrInvalidPath
		}
	}
	return parts, nil
}

func opfsRoot(ctx context.Context) (js.Value, error) {
	nav := js.Global().Get("navigator")
	if nav.IsUndefined() || nav.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	sm, panicVal := jsutil.SafeGet(nav, "storage")
	if panicVal != nil {
		return js.Undefined(), classifyJSError(panicVal)
	}
	if sm.IsUndefined() || sm.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	getDir := sm.Get("getDirectory")
	if getDir.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	return awaitPromise(ctx, sm.Call("getDirectory"))
}

func opfsDirFor(ctx context.Context, root js.Value, dirs []string, create bool) (js.Value, error) {
	cur := root
	opts := js.Global().Get("Object").New()
	opts.Set("create", create)
	for _, d := range dirs {
		next, err := awaitPromise(ctx, cur.Call("getDirectoryHandle", d, opts))
		if err != nil {
			return js.Undefined(), err
		}
		cur = next
	}
	return cur, nil
}

// ReadFile reads the contents of path from the browser Origin Private File System.
func ReadFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	parts, err := splitOPFSPath(path)
	if err != nil {
		return nil, err
	}
	root, err := opfsRoot(ctx)
	if err != nil {
		return nil, err
	}
	dir, err := opfsDirFor(ctx, root, parts[:len(parts)-1], false)
	if err != nil {
		return nil, err
	}
	opts := js.Global().Get("Object").New()
	opts.Set("create", false)
	fh, err := awaitPromise(ctx, dir.Call("getFileHandle", parts[len(parts)-1], opts))
	if err != nil {
		return nil, err
	}
	file, err := awaitPromise(ctx, fh.Call("getFile"))
	if err != nil {
		return nil, err
	}
	buf, err := awaitPromise(ctx, file.Call("arrayBuffer"))
	if err != nil {
		return nil, err
	}
	u8 := js.Global().Get("Uint8Array").New(buf)
	out := make([]byte, u8.Get("byteLength").Int())
	if len(out) > 0 {
		js.CopyBytesToGo(out, u8)
	}
	return out, nil
}

// WriteFile writes data to path in the browser Origin Private File System.
func WriteFile(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	parts, err := splitOPFSPath(path)
	if err != nil {
		return err
	}
	root, err := opfsRoot(ctx)
	if err != nil {
		return err
	}
	dir, err := opfsDirFor(ctx, root, parts[:len(parts)-1], true)
	if err != nil {
		return err
	}
	opts := js.Global().Get("Object").New()
	opts.Set("create", true)
	fh, err := awaitPromise(ctx, dir.Call("getFileHandle", parts[len(parts)-1], opts))
	if err != nil {
		return err
	}
	writable, err := awaitPromise(ctx, fh.Call("createWritable"))
	if err != nil {
		return err
	}
	u8 := js.Global().Get("Uint8Array").New(len(data))
	if len(data) > 0 {
		js.CopyBytesToJS(u8, data)
	}
	if _, err := awaitPromise(ctx, writable.Call("write", u8)); err != nil {
		return err
	}
	_, err = awaitPromise(ctx, writable.Call("close"))
	return err
}

// RemoveFile removes path from the browser Origin Private File System.
func RemoveFile(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	parts, err := splitOPFSPath(path)
	if err != nil {
		return err
	}
	root, err := opfsRoot(ctx)
	if err != nil {
		return err
	}
	dir, err := opfsDirFor(ctx, root, parts[:len(parts)-1], false)
	if err != nil {
		return err
	}
	_, err = awaitPromise(ctx, dir.Call("removeEntry", parts[len(parts)-1]))
	return err
}

// ListFiles lists all file paths in the browser Origin Private File System.
func ListFiles(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := opfsRoot(ctx)
	if err != nil {
		return nil, err
	}
	var files []string
	if err := walkOPFS(ctx, root, "", &files); err != nil {
		return nil, err
	}
	return files, nil
}

func walkOPFS(ctx context.Context, dir js.Value, prefix string, out *[]string) error {
	it := dir.Call("entries")
	for {
		step, err := awaitPromise(ctx, it.Call("next"))
		if err != nil {
			return err
		}
		if step.Get("done").Bool() {
			return nil
		}
		pair := step.Get("value")
		name := pair.Index(0).String()
		handle := pair.Index(1)
		full := name
		if prefix != "" {
			full = prefix + "/" + name
		}
		if handle.Get("kind").String() == "directory" {
			if err := walkOPFS(ctx, handle, full, out); err != nil {
				return err
			}
		} else {
			*out = append(*out, full)
		}
	}
}

// GetCookie returns the value of the named cookie from document.cookie.
func GetCookie(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if name == "" {
		return "", ErrInvalidKey
	}
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return "", ErrUnavailable
	}
	cookieVal, panicVal := jsutil.SafeGet(doc, "cookie")
	if panicVal != nil {
		return "", classifyJSError(panicVal)
	}
	if cookieVal.Type() != js.TypeString {
		return "", ErrNotFound
	}
	val, ok := parseCookieHeader(cookieVal.String(), name)
	if !ok {
		return "", ErrNotFound
	}
	return val, nil
}

// SetCookie writes a cookie to document.cookie.
func SetCookie(ctx context.Context, name, val string, opts CookieOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if name == "" {
		return ErrInvalidKey
	}
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return ErrUnavailable
	}
	if panicVal := jsutil.SafeSet(doc, "cookie", formatCookieString(name, val, opts)); panicVal != nil {
		return classifyJSError(panicVal)
	}
	return nil
}

// DeleteCookie deletes the named cookie by expiring it on document.cookie.
func DeleteCookie(ctx context.Context, name string) error {
	return SetCookie(ctx, name, "", CookieOptions{
		Path:      "/",
		MaxAge:    0,
		HasMaxAge: true,
		Expires:   time.Unix(0, 0).UTC(),
	})
}

type promiseResult struct {
	val js.Value
	err error
}

func awaitPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch("storage.awaitPromise")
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
		ch <- promiseResult{err: jsPromiseError(reason)}
		return nil
	})
	p.Call("then", thenFn, catchFn)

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

func jsPromiseError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("storage: promise rejected")
	}
	msg := v.Get("message")
	if msg.Type() == js.TypeString && msg.String() != "" {
		return errors.New("storage: " + msg.String())
	}
	return errors.New("storage: " + v.String())
}
