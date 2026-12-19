//go:build js && wasm

package media

import (
	"context"
	"sync"
	"sync/atomic"
	"syscall/js"
)

// --- MediaSession ---

var mediaSessionGen atomic.Uint64

type mediaActionBinding struct {
	action string
	fn     func()
}

func setMediaSessionPlatform(_ context.Context, meta MediaMetadata, handlers MediaSessionHandlers) (clear func()) {
	nav, ok := getNavigatorJS()
	if !ok {
		return func() {}
	}
	ms, err := safeGetJS(nav, "mediaSession")
	if err != nil || ms.IsUndefined() || ms.IsNull() {
		return func() {}
	}

	gen := mediaSessionGen.Add(1)

	if metaCtor, err := safeGetJS(nil, "MediaMetadata"); err == nil && metaCtor.Type() == js.TypeFunction {
		if initObj, ok := buildMediaMetadataInitJS(meta); ok {
			if jsMeta, err := safeNewJS(metaCtor, initObj); err == nil {
				_ = safeSetJS(ms, "metadata", jsMeta)
			}
		}
	}

	bindings := []mediaActionBinding{
		{action: "play", fn: handlers.Play},
		{action: "pause", fn: handlers.Pause},
		{action: "stop", fn: handlers.Stop},
		{action: "seekbackward", fn: handlers.SeekBackward},
		{action: "seekforward", fn: handlers.SeekForward},
		{action: "previoustrack", fn: handlers.PreviousTrack},
		{action: "nexttrack", fn: handlers.NextTrack},
	}

	var funcs []js.Func
	var registeredActions []string

	for _, b := range bindings {
		if b.fn == nil {
			_, _ = safeCallJS(ms, "setActionHandler", b.action, js.Null())
			continue
		}
		fn := b.fn
		jf := js.FuncOf(func(_ js.Value, _ []js.Value) any {
			fn()
			return nil
		})
		if _, err := safeCallJS(ms, "setActionHandler", b.action, jf); err != nil {
			jf.Release()
			continue
		}
		funcs = append(funcs, jf)
		registeredActions = append(registeredActions, b.action)
	}

	var clearOnce sync.Once
	return func() {
		clearOnce.Do(func() {
			if mediaSessionGen.Load() == gen {
				for _, action := range registeredActions {
					_, _ = safeCallJS(ms, "setActionHandler", action, js.Null())
				}
				_ = safeSetJS(ms, "metadata", js.Null())
			}
			for _, jf := range funcs {
				jf.Release()
			}
			funcs = nil
			registeredActions = nil
		})
	}
}

func buildMediaMetadataInitJS(meta MediaMetadata) (js.Value, bool) {
	objCtor, err := safeGetJS(nil, "Object")
	if err != nil || objCtor.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	initObj, err := safeNewJS(objCtor)
	if err != nil {
		return js.Undefined(), false
	}
	if meta.Title != "" {
		_ = safeSetJS(initObj, "title", meta.Title)
	}
	if meta.Artist != "" {
		_ = safeSetJS(initObj, "artist", meta.Artist)
	}
	if meta.Album != "" {
		_ = safeSetJS(initObj, "album", meta.Album)
	}
	if len(meta.Artwork) > 0 {
		if arrCtor, err := safeGetJS(nil, "Array"); err == nil && arrCtor.Type() == js.TypeFunction {
			if arr, err := safeNewJS(arrCtor, len(meta.Artwork)); err == nil {
				for i, a := range meta.Artwork {
					item, err := safeNewJS(objCtor)
					if err != nil {
						continue
					}
					if a.Src != "" {
						_ = safeSetJS(item, "src", a.Src)
					}
					if a.Sizes != "" {
						_ = safeSetJS(item, "sizes", a.Sizes)
					}
					if a.Type != "" {
						_ = safeSetJS(item, "type", a.Type)
					}
					safeSetIndexJS(arr, i, item)
				}
				_ = safeSetJS(initObj, "artwork", arr)
			}
		}
	}
	return initObj, true
}

func setPlaybackStatePlatform(state MediaPlaybackState) {
	nav, ok := getNavigatorJS()
	if !ok {
		return
	}
	ms, err := safeGetJS(nav, "mediaSession")
	if err != nil || ms.IsUndefined() || ms.IsNull() {
		return
	}
	_ = safeSetJS(ms, "playbackState", string(state))
}
