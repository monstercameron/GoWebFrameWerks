//go:build js && wasm

package media

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

// WithProvider returns ctx unchanged on js/wasm where real browser Media APIs
// are used.
func WithProvider(ctx context.Context, _ Provider) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// SetProvider is a no-op on js/wasm where real browser Media APIs are used.
func SetProvider(_ Provider) (restore func()) {
	return func() {}
}

func defaultProvider() Provider {
	return nil
}

func resolveProvider(_ context.Context) Provider {
	return nil
}

type jsStreamHolder interface {
	jsValue() (js.Value, bool)
}

// JSStream returns the underlying browser js.Value MediaStream on js/wasm, or
// (nil, false) when unavailable.
func (s *MediaStream) JSStream() (any, bool) {
	b := s.getBackend()
	if b == nil {
		return nil, false
	}
	h, ok := b.(jsStreamHolder)
	if !ok {
		return nil, false
	}
	v, ok := h.jsValue()
	if !ok || v.IsUndefined() || v.IsNull() {
		return nil, false
	}
	return v, true
}

// --- GetUserMedia ---

func getUserMediaPlatform(ctx context.Context, constraints MediaConstraints) (StreamBackend, error) {
	nav, ok := getNavigatorJS()
	if !ok {
		return nil, ErrUnavailable
	}
	md, err := safeGetJS(nav, "mediaDevices")
	if err != nil {
		return nil, classifyMediaError(err)
	}
	if md.IsUndefined() || md.IsNull() || !hasJSFunction(md, "getUserMedia") {
		return nil, ErrUnavailable
	}
	devhook.AssertNotInEventDispatch("media.GetUserMedia")
	if jsutil.InEventDispatch() {
		return nil, jsutil.ErrBlockingInEventHandler
	}

	jsConstraints, err := buildConstraintsJS(constraints)
	if err != nil {
		return nil, err
	}

	promise, err := safeCallJS(md, "getUserMedia", jsConstraints)
	if err != nil {
		return nil, err
	}

	val, err := awaitMediaPromise(ctx, promise, stopJSMediaStream)
	if err != nil {
		return nil, err
	}
	if val.IsUndefined() || val.IsNull() {
		return nil, ErrUnavailable
	}
	return &wasmStreamBackend{jsStream: val}, nil
}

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

type recorderEventKind uint8

const (
	recorderEventData recorderEventKind = iota
	recorderEventError
	recorderEventStop
)

type recorderEvent struct {
	kind recorderEventKind
	blob js.Value
	err  error
}

type wasmRecorderBackend struct {
	jsRec      js.Value
	mimeType   string
	cb         RecorderCallbacks
	pumpCtx    context.Context
	pumpCancel context.CancelFunc

	onDataFn  js.Func
	onErrorFn js.Func
	onStopFn  js.Func

	qMu       sync.Mutex
	queue     []recorderEvent
	qClosed   bool
	qNotify   chan struct{}
	closeOnce sync.Once
}

func newRecorderPlatform(ctx context.Context, stream *MediaStream, opts RecorderOptions, cb RecorderCallbacks) (RecorderBackend, error) {
	mrCtor, err := safeGetJS(nil, "MediaRecorder")
	if err != nil || mrCtor.Type() != js.TypeFunction {
		return nil, ErrUnavailable
	}

	b := stream.getBackend()
	holder, ok := b.(jsStreamHolder)
	if !ok {
		return nil, ErrUnavailable
	}
	jsStream, ok := holder.jsValue()
	if !ok || jsStream.IsUndefined() || jsStream.IsNull() {
		return nil, ErrUnavailable
	}

	if mime := strings.TrimSpace(opts.MIMEType); mime != "" && hasJSFunction(mrCtor, "isTypeSupported") {
		if res, err := safeCallJS(mrCtor, "isTypeSupported", mime); err == nil && res.Type() == js.TypeBoolean && !res.Bool() {
			return nil, ErrUnsupportedType
		}
	}

	var jsRec js.Value
	if opts.MIMEType != "" || opts.AudioBitsPerSecond > 0 || opts.VideoBitsPerSecond > 0 {
		objCtor, err := safeGetJS(nil, "Object")
		if err != nil || objCtor.Type() != js.TypeFunction {
			return nil, ErrUnavailable
		}
		jsOpts, err := safeNewJS(objCtor)
		if err != nil {
			return nil, err
		}
		if opts.MIMEType != "" {
			if err := safeSetJS(jsOpts, "mimeType", opts.MIMEType); err != nil {
				return nil, err
			}
		}
		if opts.AudioBitsPerSecond > 0 {
			if err := safeSetJS(jsOpts, "audioBitsPerSecond", opts.AudioBitsPerSecond); err != nil {
				return nil, err
			}
		}
		if opts.VideoBitsPerSecond > 0 {
			if err := safeSetJS(jsOpts, "videoBitsPerSecond", opts.VideoBitsPerSecond); err != nil {
				return nil, err
			}
		}
		jsRec, err = safeNewJS(mrCtor, jsStream, jsOpts)
		if err != nil {
			return nil, err
		}
	} else {
		jsRec, err = safeNewJS(mrCtor, jsStream)
		if err != nil {
			return nil, err
		}
	}

	resolvedMime := opts.MIMEType
	if mv, err := safeGetJS(jsRec, "mimeType"); err == nil && mv.Type() == js.TypeString && mv.String() != "" {
		resolvedMime = mv.String()
	}

	pumpCtx, pumpCancel := context.WithCancel(ctx)
	wb := &wasmRecorderBackend{
		jsRec:      jsRec,
		mimeType:   resolvedMime,
		cb:         cb,
		pumpCtx:    pumpCtx,
		pumpCancel: pumpCancel,
		qNotify:    make(chan struct{}, 1),
	}

	wb.onDataFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].IsUndefined() || args[0].IsNull() {
			return nil
		}
		blob, err := safeGetJS(args[0], "data")
		if err != nil || blob.IsUndefined() || blob.IsNull() {
			return nil
		}
		wb.enqueue(recorderEvent{kind: recorderEventData, blob: blob})
		return nil
	})
	wb.onErrorFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var recErr error
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			if evErr, err := safeGetJS(args[0], "error"); err == nil && !evErr.IsUndefined() && !evErr.IsNull() {
				recErr = classifyMediaJSError(evErr)
			} else {
				recErr = classifyMediaJSError(args[0])
			}
		} else {
			recErr = errors.New("media: MediaRecorder error")
		}
		wb.enqueue(recorderEvent{kind: recorderEventError, err: recErr})
		return nil
	})
	wb.onStopFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		wb.enqueue(recorderEvent{kind: recorderEventStop})
		return nil
	})

	if _, err := safeCallJS(jsRec, "addEventListener", "dataavailable", wb.onDataFn); err != nil {
		wb.Close()
		return nil, err
	}
	if _, err := safeCallJS(jsRec, "addEventListener", "error", wb.onErrorFn); err != nil {
		wb.Close()
		return nil, err
	}
	if _, err := safeCallJS(jsRec, "addEventListener", "stop", wb.onStopFn); err != nil {
		wb.Close()
		return nil, err
	}

	go wb.pump()
	return wb, nil
}

func (b *wasmRecorderBackend) enqueue(ev recorderEvent) {
	b.qMu.Lock()
	if b.qClosed {
		b.qMu.Unlock()
		return
	}
	b.queue = append(b.queue, ev)
	b.qMu.Unlock()

	select {
	case b.qNotify <- struct{}{}:
	default:
	}
}

func (b *wasmRecorderBackend) pump() {
	for {
		b.qMu.Lock()
		if len(b.queue) == 0 {
			closed := b.qClosed
			b.qMu.Unlock()
			if closed {
				return
			}
			select {
			case <-b.qNotify:
				continue
			case <-b.pumpCtx.Done():
				return
			}
		}
		ev := b.queue[0]
		b.queue[0] = recorderEvent{}
		b.queue = b.queue[1:]
		b.qMu.Unlock()

		switch ev.kind {
		case recorderEventData:
			data, err := readJSBlobBytes(b.pumpCtx, ev.blob)
			if err != nil {
				if !errors.Is(err, context.Canceled) && b.cb.OnError != nil {
					b.cb.OnError(err)
				}
				continue
			}
			if len(data) > 0 && b.cb.OnData != nil {
				b.cb.OnData(data)
			}
		case recorderEventError:
			if b.cb.OnError != nil {
				b.cb.OnError(ev.err)
			}
		case recorderEventStop:
			if b.cb.OnStop != nil {
				b.cb.OnStop()
			}
		}
	}
}

func (b *wasmRecorderBackend) Start(timeslice time.Duration) error {
	if timeslice > 0 {
		ms := int(timeslice / time.Millisecond)
		if ms <= 0 {
			ms = 1
		}
		_, err := safeCallJS(b.jsRec, "start", ms)
		return err
	}
	_, err := safeCallJS(b.jsRec, "start")
	return err
}

func (b *wasmRecorderBackend) Stop() error {
	_, err := safeCallJS(b.jsRec, "stop")
	return err
}

func (b *wasmRecorderBackend) Pause() error {
	_, err := safeCallJS(b.jsRec, "pause")
	return err
}

func (b *wasmRecorderBackend) Resume() error {
	_, err := safeCallJS(b.jsRec, "resume")
	return err
}

func (b *wasmRecorderBackend) State() RecorderState {
	b.qMu.Lock()
	closed := b.qClosed
	b.qMu.Unlock()
	if closed {
		return RecorderInactive
	}
	v, err := safeGetJS(b.jsRec, "state")
	if err != nil || v.Type() != js.TypeString {
		return RecorderInactive
	}
	switch v.String() {
	case string(RecorderRecording):
		return RecorderRecording
	case string(RecorderPaused):
		return RecorderPaused
	default:
		return RecorderInactive
	}
}

func (b *wasmRecorderBackend) MIMEType() string {
	if v, err := safeGetJS(b.jsRec, "mimeType"); err == nil && v.Type() == js.TypeString && v.String() != "" {
		return v.String()
	}
	return b.mimeType
}

func (b *wasmRecorderBackend) Close() {
	b.closeOnce.Do(func() {
		b.qMu.Lock()
		b.qClosed = true
		b.queue = nil
		b.qMu.Unlock()

		b.pumpCancel()
		select {
		case b.qNotify <- struct{}{}:
		default:
		}

		_, _ = safeCallJS(b.jsRec, "removeEventListener", "dataavailable", b.onDataFn)
		_, _ = safeCallJS(b.jsRec, "removeEventListener", "error", b.onErrorFn)
		_, _ = safeCallJS(b.jsRec, "removeEventListener", "stop", b.onStopFn)

		b.onDataFn.Release()
		b.onErrorFn.Release()
		b.onStopFn.Release()
	})
}

func readJSBlobBytes(ctx context.Context, blob js.Value) ([]byte, error) {
	if blob.IsUndefined() || blob.IsNull() {
		return nil, nil
	}
	if sizeVal, err := safeGetJS(blob, "size"); err == nil && sizeVal.Type() == js.TypeNumber && sizeVal.Int() <= 0 {
		return nil, nil
	}
	p, err := safeCallJS(blob, "arrayBuffer")
	if err != nil {
		return nil, err
	}
	bufVal, err := awaitMediaPromise(ctx, p, nil)
	if err != nil {
		return nil, err
	}
	u8Ctor, err := safeGetJS(nil, "Uint8Array")
	if err != nil || u8Ctor.Type() != js.TypeFunction {
		return nil, ErrUnavailable
	}
	u8, err := safeNewJS(u8Ctor, bufVal)
	if err != nil {
		return nil, err
	}
	lenVal, err := safeGetJS(u8, "byteLength")
	if err != nil || lenVal.Type() != js.TypeNumber {
		return nil, ErrUnavailable
	}
	n := lenVal.Int()
	if n <= 0 {
		return nil, nil
	}
	out := make([]byte, n)
	if err := safeCopyBytesToGo(out, u8); err != nil {
		return nil, err
	}
	return out, nil
}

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

// --- Safe JS / Promise / Error Helpers ---

func getNavigatorJS() (js.Value, bool) {
	nav, err := safeGetJS(nil, "navigator")
	if err != nil || nav.IsUndefined() || nav.IsNull() {
		return js.Undefined(), false
	}
	return nav, true
}

func safeGetJS(target any, prop string) (val js.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToMediaError(r)
		}
	}()
	raw, getErr := interop.SafeGet(target, prop)
	if getErr != nil {
		return js.Undefined(), classifyMediaError(getErr)
	}
	v, ok := raw.(js.Value)
	if !ok {
		return js.Undefined(), ErrUnavailable
	}
	return v, nil
}

func safeSetJS(target any, prop string, value any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = panicValToMediaError(r)
		}
	}()
	if setErr := interop.SafeSet(target, prop, value); setErr != nil {
		return classifyMediaError(setErr)
	}
	return nil
}

func hasJSFunction(target js.Value, prop string) bool {
	if target.IsUndefined() || target.IsNull() {
		return false
	}
	v, err := safeGetJS(target, prop)
	return err == nil && v.Type() == js.TypeFunction
}

func safeCallJS(target js.Value, method string, args ...any) (val js.Value, err error) {
	if target.IsUndefined() || target.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	fn, getErr := safeGetJS(target, method)
	if getErr != nil {
		return js.Undefined(), getErr
	}
	if fn.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToMediaError(r)
		}
	}()
	return target.Call(method, args...), nil
}

func safeNewJS(ctor js.Value, args ...any) (val js.Value, err error) {
	if ctor.IsUndefined() || ctor.IsNull() || ctor.Type() != js.TypeFunction {
		return js.Undefined(), ErrUnavailable
	}
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			err = panicValToMediaError(r)
		}
	}()
	return ctor.New(args...), nil
}

func safeIndexJS(arr js.Value, idx int) (val js.Value, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	return arr.Index(idx), true
}

func safeSetIndexJS(arr js.Value, idx int, v any) {
	defer func() {
		_ = recover()
	}()
	arr.SetIndex(idx, v)
}

func safeCopyBytesToGo(dst []byte, src js.Value) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = panicValToMediaError(r)
		}
	}()
	js.CopyBytesToGo(dst, src)
	return nil
}

type promiseResult struct {
	val js.Value
	err error
}

func awaitMediaPromise(ctx context.Context, p js.Value, onLateResolve func(js.Value)) (js.Value, error) {
	devhook.AssertNotInEventDispatch("media.awaitMediaPromise")
	if jsutil.InEventDispatch() {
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
		ch <- promiseResult{err: classifyMediaJSError(reason)}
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
			res := <-ch
			thenFn.Release()
			catchFn.Release()
			if res.err == nil && onLateResolve != nil && !res.val.IsUndefined() && !res.val.IsNull() {
				onLateResolve(res.val)
			}
		}()
		return js.Undefined(), ctx.Err()
	}
}

func mapDOMErrorName(name string) error {
	switch name {
	case "NotAllowedError", "SecurityError", "PermissionDeniedError":
		return ErrPermissionDenied
	case "NotFoundError", "DevicesNotFoundError":
		return ErrDeviceNotFound
	case "InvalidStateError":
		return ErrInvalidState
	case "NotSupportedError":
		return ErrUnsupportedType
	default:
		return nil
	}
}

func classifyMediaJSError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("media: browser operation failed")
	}
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		if nameVal, err := safeGetJS(v, "name"); err == nil && nameVal.Type() == js.TypeString {
			if mapped := mapDOMErrorName(nameVal.String()); mapped != nil {
				return mapped
			}
		}
		if msgVal, err := safeGetJS(v, "message"); err == nil && msgVal.Type() == js.TypeString && msgVal.String() != "" {
			return classifyMediaErrorMessage(msgVal.String())
		}
	}
	return classifyMediaErrorMessage(v.String())
}

func classifyMediaError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, interop.ErrUnavailable) {
		return ErrUnavailable
	}
	var jsErr js.Error
	if errors.As(err, &jsErr) {
		return classifyMediaJSError(jsErr.Value)
	}
	return classifyMediaErrorMessage(err.Error())
}

func classifyMediaErrorMessage(msg string) error {
	if strings.Contains(msg, "NotAllowedError") || strings.Contains(msg, "SecurityError") || strings.Contains(msg, "PermissionDeniedError") {
		return ErrPermissionDenied
	}
	if strings.Contains(msg, "NotFoundError") || strings.Contains(msg, "DevicesNotFoundError") {
		return ErrDeviceNotFound
	}
	if strings.Contains(msg, "InvalidStateError") {
		return ErrInvalidState
	}
	if strings.Contains(msg, "NotSupportedError") {
		return ErrUnsupportedType
	}
	return errors.New("media: " + msg)
}

func panicValToMediaError(r any) error {
	if r == nil {
		return nil
	}
	switch v := r.(type) {
	case js.Error:
		return classifyMediaJSError(v.Value)
	case js.Value:
		return classifyMediaJSError(v)
	case error:
		return classifyMediaError(v)
	case string:
		return classifyMediaErrorMessage(v)
	default:
		return errors.New("media: browser invocation failed")
	}
}
