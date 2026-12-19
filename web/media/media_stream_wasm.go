//go:build js && wasm

package media

import (
	"syscall/js"
)

func buildConstraintsJS(c MediaConstraints) (js.Value, error) {
	objCtor, err := safeGetJS(nil, "Object")
	if err != nil || objCtor.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	root, err := safeNewJS(objCtor)
	if err != nil {
		return js.Undefined(), err
	}
	if err := safeSetJS(root, "audio", c.Audio); err != nil {
		return js.Undefined(), err
	}
	if !c.Video {
		if err := safeSetJS(root, "video", false); err != nil {
			return js.Undefined(), err
		}
		return root, nil
	}
	if c.FacingMode == "" && c.Width <= 0 && c.Height <= 0 && c.FrameRate <= 0 {
		if err := safeSetJS(root, "video", true); err != nil {
			return js.Undefined(), err
		}
		return root, nil
	}
	videoObj, err := safeNewJS(objCtor)
	if err != nil {
		return js.Undefined(), err
	}
	if c.FacingMode != "" {
		if err := safeSetJS(videoObj, "facingMode", c.FacingMode); err != nil {
			return js.Undefined(), err
		}
	}
	if c.Width > 0 {
		if err := safeSetJS(videoObj, "width", c.Width); err != nil {
			return js.Undefined(), err
		}
	}
	if c.Height > 0 {
		if err := safeSetJS(videoObj, "height", c.Height); err != nil {
			return js.Undefined(), err
		}
	}
	if c.FrameRate > 0 {
		if err := safeSetJS(videoObj, "frameRate", c.FrameRate); err != nil {
			return js.Undefined(), err
		}
	}
	if err := safeSetJS(root, "video", videoObj); err != nil {
		return js.Undefined(), err
	}
	return root, nil
}

type wasmStreamBackend struct {
	jsStream js.Value
}

func (b *wasmStreamBackend) jsValue() (js.Value, bool) {
	if b == nil || b.jsStream.IsUndefined() || b.jsStream.IsNull() {
		return js.Undefined(), false
	}
	return b.jsStream, true
}

func (b *wasmStreamBackend) ID() string {
	if v, err := safeGetJS(b.jsStream, "id"); err == nil && v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

func (b *wasmStreamBackend) Active() bool {
	if v, err := safeGetJS(b.jsStream, "active"); err == nil && v.Type() == js.TypeBoolean {
		return v.Bool()
	}
	return false
}

func (b *wasmStreamBackend) Tracks() []TrackInfo {
	tracksVal, err := safeCallJS(b.jsStream, "getTracks")
	if err != nil || tracksVal.IsUndefined() || tracksVal.IsNull() {
		return nil
	}
	lenVal, err := safeGetJS(tracksVal, "length")
	if err != nil || lenVal.Type() != js.TypeNumber {
		return nil
	}
	n := lenVal.Int()
	if n <= 0 {
		return nil
	}
	out := make([]TrackInfo, 0, n)
	for i := 0; i < n; i++ {
		tr, ok := safeIndexJS(tracksVal, i)
		if !ok || tr.IsUndefined() || tr.IsNull() {
			continue
		}
		var info TrackInfo
		if v, err := safeGetJS(tr, "id"); err == nil && v.Type() == js.TypeString {
			info.ID = v.String()
		}
		if v, err := safeGetJS(tr, "kind"); err == nil && v.Type() == js.TypeString {
			info.Kind = v.String()
		}
		if v, err := safeGetJS(tr, "label"); err == nil && v.Type() == js.TypeString {
			info.Label = v.String()
		}
		if v, err := safeGetJS(tr, "enabled"); err == nil && v.Type() == js.TypeBoolean {
			info.Enabled = v.Bool()
		}
		if v, err := safeGetJS(tr, "muted"); err == nil && v.Type() == js.TypeBoolean {
			info.Muted = v.Bool()
		}
		out = append(out, info)
	}
	return out
}

func (b *wasmStreamBackend) SetTrackEnabled(kind string, enabled bool) {
	tracksVal, err := safeCallJS(b.jsStream, "getTracks")
	if err != nil || tracksVal.IsUndefined() || tracksVal.IsNull() {
		return
	}
	lenVal, err := safeGetJS(tracksVal, "length")
	if err != nil || lenVal.Type() != js.TypeNumber {
		return
	}
	n := lenVal.Int()
	for i := 0; i < n; i++ {
		tr, ok := safeIndexJS(tracksVal, i)
		if !ok || tr.IsUndefined() || tr.IsNull() {
			continue
		}
		if kind != "" {
			kv, err := safeGetJS(tr, "kind")
			if err != nil || kv.Type() != js.TypeString || kv.String() != kind {
				continue
			}
		}
		_ = safeSetJS(tr, "enabled", enabled)
	}
}

func (b *wasmStreamBackend) Stop() {
	stopJSMediaStream(b.jsStream)
}

func stopJSMediaStream(stream js.Value) {
	if stream.IsUndefined() || stream.IsNull() {
		return
	}
	tracksVal, err := safeCallJS(stream, "getTracks")
	if err != nil || tracksVal.IsUndefined() || tracksVal.IsNull() {
		return
	}
	lenVal, err := safeGetJS(tracksVal, "length")
	if err != nil || lenVal.Type() != js.TypeNumber {
		return
	}
	n := lenVal.Int()
	for i := 0; i < n; i++ {
		tr, ok := safeIndexJS(tracksVal, i)
		if !ok || tr.IsUndefined() || tr.IsNull() {
			continue
		}
		_, _ = safeCallJS(tr, "stop")
	}
}

// --- MediaRecorder ---

func isTypeSupportedPlatform(mimeType string) bool {
	mrCtor, err := safeGetJS(nil, "MediaRecorder")
	if err != nil || mrCtor.Type() != js.TypeFunction {
		return false
	}
	if !hasJSFunction(mrCtor, "isTypeSupported") {
		return false
	}
	res, err := safeCallJS(mrCtor, "isTypeSupported", mimeType)
	if err != nil || res.Type() != js.TypeBoolean {
		return false
	}
	return res.Bool()
}
