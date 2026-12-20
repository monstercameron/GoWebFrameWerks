//go:build js && wasm

package cache

import (
	"context"
	"errors"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

// Storage is a no-op handle on js/wasm where window.caches is used directly.
type Storage struct{}

// NewMemoryStorage returns a Storage handle for API parity with native builds.
func NewMemoryStorage() *Storage {
	return &Storage{}
}

// WithStorage returns ctx unchanged on js/wasm where window.caches is used.
func WithStorage(ctx context.Context, _ *Storage) context.Context {
	return ctx
}

// Cache represents a named browser Cache instance from window.caches.
type Cache struct {
	name    string
	jsCache js.Value
}

func cachesGlobal() (js.Value, error) {
	c, panicVal := jsutil.SafeGet(js.Global(), "caches")
	if panicVal != nil || c.IsUndefined() || c.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	return c, nil
}

// Open opens or creates the named cache via window.caches.open.
func Open(ctx context.Context, name string) (*Cache, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, ErrInvalidName
	}
	caches, err := cachesGlobal()
	if err != nil {
		return nil, err
	}
	devhook.AssertNotInEventDispatch(ctx, "cache.Open")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}
	val, err := awaitPromise(ctx, caches.Call("open", name))
	if err != nil {
		return nil, err
	}
	return &Cache{name: name, jsCache: val}, nil
}

// DeleteCache deletes the named cache via window.caches.delete.
func DeleteCache(ctx context.Context, name string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if name == "" {
		return false, ErrInvalidName
	}
	caches, err := cachesGlobal()
	if err != nil {
		return false, err
	}
	devhook.AssertNotInEventDispatch(ctx, "cache.DeleteCache")
	if jsutil.InEventDispatch(ctx) {
		return false, jsutil.ErrBlockingInEventHandler
	}
	val, err := awaitPromise(ctx, caches.Call("delete", name))
	if err != nil {
		return false, err
	}
	return val.Bool(), nil
}

// CacheNames returns the list of cache names via window.caches.keys.
func CacheNames(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	caches, err := cachesGlobal()
	if err != nil {
		return nil, err
	}
	devhook.AssertNotInEventDispatch(ctx, "cache.CacheNames")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}
	val, err := awaitPromise(ctx, caches.Call("keys"))
	if err != nil {
		return nil, err
	}
	n := val.Length()
	names := make([]string, 0, n)
	for i := 0; i < n; i++ {
		names = append(names, val.Index(i).String())
	}
	return names, nil
}

// Name returns the cache name.
func (c *Cache) Name() string {
	return c.name
}

// Match returns the cached Entry for reqURL if present.
func (c *Cache) Match(ctx context.Context, reqURL string) (Entry, bool, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, false, err
	}
	if reqURL == "" {
		return Entry{}, false, ErrInvalidURL
	}
	devhook.AssertNotInEventDispatch(ctx, "cache.Match")
	if jsutil.InEventDispatch(ctx) {
		return Entry{}, false, jsutil.ErrBlockingInEventHandler
	}
	res, err := awaitPromise(ctx, c.jsCache.Call("match", reqURL))
	if err != nil {
		return Entry{}, false, err
	}
	if res.IsUndefined() || res.IsNull() {
		return Entry{}, false, nil
	}

	headers := make(map[string]string)
	jsHeaders := res.Get("headers")
	if !jsHeaders.IsUndefined() && !jsHeaders.IsNull() {
		cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
			if len(args) >= 2 {
				headers[args[1].String()] = args[0].String()
			}
			return nil
		})
		jsHeaders.Call("forEach", cb)
		cb.Release()
	}

	bufVal, err := awaitPromise(ctx, res.Call("arrayBuffer"))
	if err != nil {
		return Entry{}, false, err
	}
	u8 := js.Global().Get("Uint8Array").New(bufVal)
	body := make([]byte, u8.Get("byteLength").Int())
	js.CopyBytesToGo(body, u8)

	return Entry{
		URL:     res.Get("url").String(),
		Status:  res.Get("status").Int(),
		Headers: headers,
		Body:    body,
	}, true, nil
}

func isNullBodyStatus(status int) bool {
	switch status {
	case 101, 103, 204, 205, 304:
		return true
	default:
		return false
	}
}

// Put stores entry in the browser cache under reqURL.
func (c *Cache) Put(ctx context.Context, reqURL string, entry Entry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if reqURL == "" {
		return ErrInvalidURL
	}
	devhook.AssertNotInEventDispatch(ctx, "cache.Put")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	status := entry.Status
	if status == 0 {
		status = 200
	}
	var resp js.Value
	var buildErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				switch v := r.(type) {
				case js.Error:
					buildErr = errors.New("cache: " + v.Error())
				case error:
					buildErr = v
				default:
					buildErr = errors.New("cache: failed to construct response")
				}
			}
		}()
		jsHeaders := js.Global().Get("Headers").New()
		for k, v := range entry.Headers {
			jsHeaders.Call("set", k, v)
		}
		initObj := js.Global().Get("Object").New()
		initObj.Set("status", status)
		initObj.Set("headers", jsHeaders)

		var body any
		if isNullBodyStatus(status) {
			body = js.Null()
		} else {
			u8 := js.Global().Get("Uint8Array").New(len(entry.Body))
			if len(entry.Body) > 0 {
				js.CopyBytesToJS(u8, entry.Body)
			}
			body = u8
		}
		resp = js.Global().Get("Response").New(body, initObj)
	}()
	if buildErr != nil {
		return buildErr
	}
	_, err := awaitPromise(ctx, c.jsCache.Call("put", reqURL, resp))
	return err
}

// AddAll fetches and caches all given URLs via Cache.addAll.
func (c *Cache) AddAll(ctx context.Context, urls ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	devhook.AssertNotInEventDispatch(ctx, "cache.AddAll")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	arr := js.Global().Get("Array").New(len(urls))
	for i, u := range urls {
		if u == "" {
			return ErrInvalidURL
		}
		arr.SetIndex(i, u)
	}
	_, err := awaitPromise(ctx, c.jsCache.Call("addAll", arr))
	return err
}

// Delete removes reqURL from the browser cache and reports whether it existed.
func (c *Cache) Delete(ctx context.Context, reqURL string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if reqURL == "" {
		return false, ErrInvalidURL
	}
	devhook.AssertNotInEventDispatch(ctx, "cache.Delete")
	if jsutil.InEventDispatch(ctx) {
		return false, jsutil.ErrBlockingInEventHandler
	}
	val, err := awaitPromise(ctx, c.jsCache.Call("delete", reqURL))
	if err != nil {
		return false, err
	}
	return val.Bool(), nil
}

// Keys returns the list of cached request URLs via Cache.keys.
func (c *Cache) Keys(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	devhook.AssertNotInEventDispatch(ctx, "cache.Keys")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}
	val, err := awaitPromise(ctx, c.jsCache.Call("keys"))
	if err != nil {
		return nil, err
	}
	n := val.Length()
	keys := make([]string, 0, n)
	for i := 0; i < n; i++ {
		keys = append(keys, val.Index(i).Get("url").String())
	}
	return keys, nil
}

type promiseResult struct {
	val js.Value
	err error
}

func awaitPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch(ctx, "cache.awaitPromise")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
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
		ch <- promiseResult{err: jsValueError(reason)}
		return nil
	})
	p.Call("then", thenFn, catchFn)

	select {
	case res := <-ch:
		thenFn.Release()
		catchFn.Release()
		return res.val, res.err
	case <-ctx.Done():
		// Wait to release on settlement? No, release only after promise settles
		// or in a goroutine draining ch so JS never invokes a released Func.
		go func() {
			<-ch
			thenFn.Release()
			catchFn.Release()
		}()
		return js.Undefined(), ctx.Err()
	}
}

func jsValueError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("cache: promise rejected")
	}
	msg := v.Get("message")
	if msg.Type() == js.TypeString && msg.String() != "" {
		return errors.New("cache: " + msg.String())
	}
	return errors.New("cache: " + v.String())
}
