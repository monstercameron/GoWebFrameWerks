//go:build js && wasm

package storage

import (
	"context"
	"errors"
	"syscall/js"
)

type channelPlatform struct {
	jsBC      js.Value
	onMessage js.Func
	useJS     bool
}

// OpenChannel opens a cross-tab BroadcastChannel. When ctx carries an explicit
// BroadcastHub via WithBroadcastHub, it binds to that hub; otherwise it wraps
// window.BroadcastChannel and falls back to an in-process hub if unavailable.
func OpenChannel(ctx context.Context, name string) (*Channel, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if name == "" {
		return nil, ErrInvalidKey
	}

	if hub, ok := explicitBroadcastHub(ctx); ok {
		ch := &Channel{
			name: name,
			hub:  hub,
		}
		hub.register(ch)
		registerChannelCleanup(ctx, ch)
		return ch, nil
	}

	ch := &Channel{name: name}
	if jsBC, cb, ok := tryOpenJSBroadcastChannel(ch, name); ok {
		ch.platform = channelPlatform{
			jsBC:      jsBC,
			onMessage: cb,
			useJS:     true,
		}
	} else {
		ch.hub = defaultBroadcastHub
		defaultBroadcastHub.register(ch)
	}
	registerChannelCleanup(ctx, ch)
	return ch, nil
}

func tryOpenJSBroadcastChannel(ch *Channel, name string) (bc js.Value, cb js.Func, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if cb.Truthy() {
				cb.Release()
			}
			bc = js.Undefined()
			ok = false
		}
	}()

	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return js.Undefined(), js.Func{}, false
	}
	ctor := win.Get("BroadcastChannel")
	if ctor.Type() != js.TypeFunction {
		return js.Undefined(), js.Func{}, false
	}
	bc = ctor.New(name)
	if bc.IsUndefined() || bc.IsNull() {
		return js.Undefined(), js.Func{}, false
	}
	cb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		data := args[0].Get("data")
		if data.Type() == js.TypeString {
			ch.dispatch(data.String())
		}
		return nil
	})
	bc.Set("onmessage", cb)
	return bc, cb, true
}

func (c *Channel) postImpl(msg string) error {
	c.mu.Lock()
	closed := c.closed
	useJS := c.platform.useJS
	jsBC := c.platform.jsBC
	hub := c.hub
	c.mu.Unlock()
	if closed {
		return ErrChannelClosed
	}
	if !useJS {
		if hub == nil {
			return ErrChannelClosed
		}
		hub.post(c, msg)
		return nil
	}
	var postErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				switch v := r.(type) {
				case error:
					postErr = v
				default:
					postErr = errors.New("storage: broadcast post failed")
				}
			}
		}()
		jsBC.Call("postMessage", msg)
	}()
	return postErr
}

func (c *Channel) closePlatform() {
	c.mu.Lock()
	useJS := c.platform.useJS
	jsBC := c.platform.jsBC
	onMessage := c.platform.onMessage
	c.platform = channelPlatform{}
	c.mu.Unlock()

	if !useJS {
		return
	}
	func() {
		defer func() {
			_ = recover()
		}()
		if !jsBC.IsUndefined() && !jsBC.IsNull() {
			jsBC.Set("onmessage", js.Null())
			jsBC.Call("close")
		}
	}()
	if onMessage.Truthy() {
		onMessage.Release()
	}
}
