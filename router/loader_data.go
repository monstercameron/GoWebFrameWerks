package router

import (
	"context"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// SetCodec configures the rx.Codec used for SSR loader boot serialization.
func (c *Context) SetCodec(codec rx.Codec) {
	c = c.target()
	if c == nil {
		return
	}
	c.mu.Lock()
	c.bootCodec = codec
	c.mu.Unlock()
}

// SetBootData injects serialized loader payloads for SSR hydration (0 client refetch).
func (c *Context) SetBootData(data map[string][]byte) {
	c = c.target()
	if c == nil {
		return
	}
	c.mu.Lock()
	if len(data) == 0 {
		c.bootData = nil
	} else {
		cp := make(map[string][]byte, len(data))
		for k, v := range data {
			b := make([]byte, len(v))
			copy(b, v)
			cp[k] = b
		}
		c.bootData = cp
	}
	c.mu.Unlock()
}

// DrainBootData returns and clears all loader payloads recorded during SSR.
func (c *Context) DrainBootData() map[string][]byte {
	c = c.target()
	if c == nil {
		return nil
	}
	c.mu.Lock()
	out := c.recordedBoot
	c.recordedBoot = nil
	c.mu.Unlock()
	return out
}

func (c *Context) loaderKey() string {
	if c.live != nil && c.committed.Load() {
		return c.live.loaderKey()
	}
	loc := c.locSig.Peek()
	if loc.Pattern != "" {
		return "route:" + loc.Pattern + ":" + loc.Path
	}
	return "route:" + loc.Path
}

func (c *Context) takeLoaderBoot(key string) ([]byte, rx.Codec, bool) {
	c = c.target()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bootData == nil {
		return nil, nil, false
	}
	raw, ok := c.bootData[key]
	if ok {
		delete(c.bootData, key)
	}
	return raw, c.bootCodec, ok
}

// recordLoaderResult stores a loader result for SSR hydration. A codec failure is
// returned, not dropped: hydration needs the record, and without it the client
// re-runs the loader and can disagree with the server markup.
func (c *Context) recordLoaderResult(key string, val any) error {
	c = c.target()
	c.mu.Lock()
	codec := c.bootCodec
	c.mu.Unlock()
	if codec == nil {
		return nil
	}
	raw, err := codec.Marshal(val)
	if err != nil {
		return errcode.New(errcode.RouterLoaderEncode, "encode loader result "+key, err)
	}
	c.mu.Lock()
	if c.recordedBoot == nil {
		c.recordedBoot = make(map[string][]byte)
	}
	c.recordedBoot[key] = raw
	c.mu.Unlock()
	return nil
}

func (c *Context) setLoadError(err error) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.loadErr = err
	c.mu.Unlock()
}

func (c *Context) takeLoadError() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	err := c.loadErr
	c.loadErr = nil
	c.mu.Unlock()
	return err
}

func (c *Context) registerRevalidator(ctx context.Context, fn func(context.Context) error) {
	if lc := ensureRouteLifecycle(ctx); lc != nil {
		lc.setRevalidator(fn)
	}
	c = c.target()
	c.mu.Lock()
	c.revalidatorID++
	myID := c.revalidatorID
	c.revalidator = fn
	c.mu.Unlock()
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			c.mu.Lock()
			if c.revalidatorID == myID {
				c.revalidator = nil
			}
			c.mu.Unlock()
		})
	}
}
