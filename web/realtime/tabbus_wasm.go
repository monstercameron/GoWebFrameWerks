//go:build js && wasm

package realtime

import (
	"context"
	"errors"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

type tabBusPlatform struct {
	bc           js.Value
	bcOnMsg      js.Func
	hasBCMsg     bool
	storage      js.Value
	storageKey   string
	storageOnMsg js.Func
	hasStorage   bool
}

func (b *TabBus[T]) initPlatform(_ context.Context, channel string) {
	if b.tryOpenBroadcastChannel(channel) {
		return
	}
	if b.tryOpenStorageTransport(channel) {
		return
	}
	b.transport = TabTransportMemory
}

func safeGetGlobal(prop string) (js.Value, error) {
	raw, err := interop.SafeGet(nil, prop)
	if err != nil {
		return js.Undefined(), err
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), interop.ErrUnavailable
	}
	return v, nil
}

func safeGetProp(target js.Value, prop string) (js.Value, error) {
	raw, err := interop.SafeGet(target, prop)
	if err != nil {
		return js.Undefined(), err
	}
	v, ok := raw.(js.Value)
	if !ok {
		return js.Undefined(), interop.ErrUnavailable
	}
	return v, nil
}

func jsRecoverError(fallback string, r any) error {
	switch v := r.(type) {
	case error:
		return v
	case js.Value:
		return js.Error{Value: v}
	case string:
		return errors.New(fallback + ": " + v)
	default:
		return errors.New(fallback)
	}
}

func callCloseSafe(obj js.Value) {
	if obj.IsUndefined() || obj.IsNull() {
		return
	}
	defer func() {
		_ = recover()
	}()
	obj.Call("close")
}

func callStorageWriteRemove(ls js.Value, key, val string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = jsRecoverError("realtime: localStorage operation failed", r)
		}
	}()
	ls.Call("setItem", key, val)
	ls.Call("removeItem", key)
	return nil
}

func (b *TabBus[T]) tryOpenBroadcastChannel(channel string) bool {
	ctor, err := safeGetGlobal("BroadcastChannel")
	if err != nil || ctor.Type() != js.TypeFunction {
		return false
	}

	var bc js.Value
	var onMsg js.Func
	var hasMsg bool
	opened := false

	func() {
		defer func() {
			if recover() != nil {
				if !bc.IsUndefined() && !bc.IsNull() {
					if hasMsg {
						_ = interop.SafeSet(bc, "onmessage", js.Null())
					}
					callCloseSafe(bc)
				}
				if hasMsg {
					onMsg.Release()
				}
				opened = false
			}
		}()

		bc = ctor.New(channel)
		if bc.IsUndefined() || bc.IsNull() {
			return
		}
		onMsg = js.FuncOf(func(_ js.Value, args []js.Value) any {
			if len(args) == 0 {
				return nil
			}
			dv, err := safeGetProp(args[0], "data")
			if err != nil {
				return nil
			}
			if raw, ok := extractTabBytes(dv); ok {
				b.handleIncomingRaw(raw)
			}
			return nil
		})
		hasMsg = true
		if err := interop.SafeSet(bc, "onmessage", onMsg); err != nil {
			onMsg.Release()
			hasMsg = false
			callCloseSafe(bc)
			return
		}
		opened = true
	}()

	if !opened {
		return false
	}

	b.platform.bc = bc
	b.platform.bcOnMsg = onMsg
	b.platform.hasBCMsg = true
	b.transport = TabTransportBroadcast
	return true
}

func (b *TabBus[T]) tryOpenStorageTransport(channel string) bool {
	ls, err := safeGetGlobal("localStorage")
	if err != nil {
		return false
	}
	setItemVal, err := safeGetProp(ls, "setItem")
	if err != nil || setItemVal.Type() != js.TypeFunction {
		return false
	}
	rmItemVal, err := safeGetProp(ls, "removeItem")
	if err != nil || rmItemVal.Type() != js.TypeFunction {
		return false
	}
	addEv, err := safeGetGlobal("addEventListener")
	if err != nil || addEv.Type() != js.TypeFunction {
		return false
	}

	// Probe write/remove so SecurityError or QuotaExceededError in sandboxed
	// iframes degrades cleanly to TabTransportMemory.
	probeKey := tabBusStoragePrefix + ":__probe__:" + b.senderID
	if err := callStorageWriteRemove(ls, probeKey, "1"); err != nil {
		return false
	}

	storageKey := tabBusStorageKey(channel)
	var onStorage js.Func
	var hasHandler bool
	attached := false

	func() {
		defer func() {
			if recover() != nil {
				if hasHandler {
					onStorage.Release()
				}
				attached = false
			}
		}()

		onStorage = js.FuncOf(func(_ js.Value, args []js.Value) any {
			if len(args) == 0 {
				return nil
			}
			ev := args[0]
			if ev.IsUndefined() || ev.IsNull() {
				return nil
			}
			if areaVal, err := safeGetProp(ev, "storageArea"); err == nil && !areaVal.IsUndefined() && !areaVal.IsNull() {
				if !areaVal.Equal(ls) {
					return nil
				}
			}
			keyVal, err := safeGetProp(ev, "key")
			if err != nil || keyVal.Type() != js.TypeString || keyVal.String() != storageKey {
				return nil
			}
			newVal, err := safeGetProp(ev, "newValue")
			if err != nil || newVal.IsNull() || newVal.IsUndefined() || newVal.Type() != js.TypeString {
				return nil
			}
			sender, _, payload, ok := parseTabEnvelope(newVal.String())
			if !ok || sender == b.senderID {
				return nil
			}
			b.handleIncomingRaw(payload)
			return nil
		})
		hasHandler = true
		js.Global().Call("addEventListener", "storage", onStorage)
		attached = true
	}()

	if !attached {
		return false
	}

	b.platform.storage = ls
	b.platform.storageKey = storageKey
	b.platform.storageOnMsg = onStorage
	b.platform.hasStorage = true
	b.transport = TabTransportStorage
	return true
}

func (b *TabBus[T]) sendPlatform(raw []byte) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	transport := b.transport
	bc := b.platform.bc
	ls := b.platform.storage
	storageKey := b.platform.storageKey
	senderID := b.senderID
	b.mu.Unlock()

	switch transport {
	case TabTransportBroadcast:
		if bc.IsUndefined() || bc.IsNull() {
			return ErrClosed
		}
		return postBroadcastBytes(bc, raw)
	case TabTransportStorage:
		if ls.IsUndefined() || ls.IsNull() {
			return ErrClosed
		}
		env := encodeTabEnvelope(senderID, b.nextNonce(), raw)
		return callStorageWriteRemove(ls, storageKey, env)
	default:
		// TabTransportMemory: graceful no-op cross-tab.
		return nil
	}
}

func (b *TabBus[T]) closePlatform() {
	b.mu.Lock()
	bc := b.platform.bc
	bcOnMsg := b.platform.bcOnMsg
	hasBCMsg := b.platform.hasBCMsg
	storageOnMsg := b.platform.storageOnMsg
	hasStorage := b.platform.hasStorage
	b.platform = tabBusPlatform{}
	b.mu.Unlock()

	if !bc.IsUndefined() && !bc.IsNull() {
		if hasBCMsg {
			_ = interop.SafeSet(bc, "onmessage", js.Null())
		}
		callCloseSafe(bc)
	}
	if hasBCMsg {
		bcOnMsg.Release()
	}
	if hasStorage {
		if rmEv, err := safeGetGlobal("removeEventListener"); err == nil && rmEv.Type() == js.TypeFunction {
			func() {
				defer func() { _ = recover() }()
				js.Global().Call("removeEventListener", "storage", storageOnMsg)
			}()
		}
		storageOnMsg.Release()
	}
}

func postBroadcastBytes(bc js.Value, raw []byte) (err error) {
	u8Ctor, uErr := safeGetGlobal("Uint8Array")
	if uErr != nil || u8Ctor.Type() != js.TypeFunction {
		return ErrUnsupported
	}
	defer func() {
		if r := recover(); r != nil {
			err = jsRecoverError("realtime: broadcast postMessage failed", r)
		}
	}()
	u8 := u8Ctor.New(len(raw))
	if len(raw) > 0 {
		js.CopyBytesToJS(u8, raw)
	}
	bc.Call("postMessage", u8)
	return nil
}

func extractTabBytes(data js.Value) ([]byte, bool) {
	if data.IsUndefined() || data.IsNull() {
		return nil, false
	}
	if u8Ctor, err := safeGetGlobal("Uint8Array"); err == nil && u8Ctor.Type() == js.TypeFunction {
		if data.InstanceOf(u8Ctor) {
			n := data.Get("byteLength").Int()
			buf := make([]byte, n)
			if n > 0 {
				js.CopyBytesToGo(buf, data)
			}
			return buf, true
		}
		if abCtor, abErr := safeGetGlobal("ArrayBuffer"); abErr == nil && abCtor.Type() == js.TypeFunction && data.InstanceOf(abCtor) {
			u8 := u8Ctor.New(data)
			n := u8.Get("byteLength").Int()
			buf := make([]byte, n)
			if n > 0 {
				js.CopyBytesToGo(buf, u8)
			}
			return buf, true
		}
	}
	if data.Type() == js.TypeString {
		return []byte(data.String()), true
	}
	return nil, false
}
