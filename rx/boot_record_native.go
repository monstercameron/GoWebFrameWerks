//go:build !js || !wasm

package rx

// bootEncoder returns a closure that serializes a resolved value for SSR boot
// replay, or nil when the Resource has no key or no codec. The closure is only
// allocated for keyed, codec-bearing resources.
func bootEncoder[T any](cfg *resourceConfig[T]) func(T) ([]byte, error) {
	if cfg.key == "" {
		return nil
	}
	if cfg.typedCodec != nil {
		return cfg.typedCodec.Encode
	}
	if cfg.codec != nil {
		c := cfg.codec
		return func(v T) ([]byte, error) { return c.Marshal(v) }
	}
	return nil
}

// recordBoot stores the encoded payload of a resolved Resource on its Runtime
// when that Runtime is recording SSR boot data. Encoding happens outside rt.mu.
func (r *Resource[T]) recordBoot(val T) {
	if r.bootEnc == nil {
		return
	}
	rt := r.owner.rt
	if rt == nil || !rt.bootRecording() {
		return
	}
	raw, err := r.bootEnc(val)
	if err != nil {
		rt.discardBootRecord(r.bootKey)
		return
	}
	rt.putBootRecord(r.bootKey, raw)
}

// forgetBoot drops a stale payload when the Resource leaves the ready state.
func (r *Resource[T]) forgetBoot() {
	if r.bootEnc == nil {
		return
	}
	if rt := r.owner.rt; rt != nil && rt.bootRecording() {
		rt.discardBootRecord(r.bootKey)
	}
}

// enableBootRecording makes rt collect encoded payloads of keyed Resources that resolve on it.
func (rt *Runtime) enableBootRecording() {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.bootRecord = true
	rt.mu.Unlock()
}

func (rt *Runtime) bootRecording() bool {
	rt.mu.Lock()
	on := rt.bootRecord
	rt.mu.Unlock()
	return on
}

func (rt *Runtime) putBootRecord(key string, raw []byte) {
	rt.mu.Lock()
	if rt.bootOut == nil {
		rt.bootOut = make(map[string][]byte)
	}
	rt.bootOut[key] = raw
	rt.mu.Unlock()
}

func (rt *Runtime) discardBootRecord(key string) {
	rt.mu.Lock()
	delete(rt.bootOut, key)
	rt.mu.Unlock()
}

// drainBootRecords returns the payloads recorded since the previous drain and clears them.
func (rt *Runtime) drainBootRecords() map[string][]byte {
	if rt == nil {
		return nil
	}
	rt.mu.Lock()
	out := rt.bootOut
	rt.bootOut = nil
	rt.mu.Unlock()
	return out
}
