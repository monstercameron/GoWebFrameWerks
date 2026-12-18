package device_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

func isWasmTarget() bool {
	return runtime.GOOS == "js" && runtime.GOARCH == "wasm"
}

func TestMemoryFile(t *testing.T) {
	ctx := context.Background()
	src := []byte("hello world")
	f := device.NewMemoryFile("greeting.txt", "text/plain", src)

	// Mutating caller slice must not affect stored file bytes.
	src[0] = 'X'

	if f.Name != "greeting.txt" {
		t.Fatalf("Name = %q, want %q", f.Name, "greeting.txt")
	}
	if f.Type != "text/plain" {
		t.Fatalf("Type = %q, want %q", f.Type, "text/plain")
	}
	if f.Size != 11 {
		t.Fatalf("Size = %d, want %d", f.Size, 11)
	}
	if v, ok := f.JSBlob(); ok || v != nil {
		t.Fatalf("JSBlob() = (%v, %v), want (nil, false)", v, ok)
	}

	got, err := f.Bytes(ctx)
	if err != nil {
		t.Fatalf("Bytes() error = %v", err)
	}
	if string(got) != "hello world" {
		t.Fatalf("Bytes() = %q, want %q", string(got), "hello world")
	}
	// Mutating returned slice must not affect subsequent reads.
	got[0] = 'Z'

	readBack, err := io.ReadAll(f.Reader())
	if err != nil {
		t.Fatalf("io.ReadAll(Reader()) error = %v", err)
	}
	if string(readBack) != "hello world" {
		t.Fatalf("Reader() = %q, want %q", string(readBack), "hello world")
	}

	empty := device.NewMemoryFile("empty.bin", "application/octet-stream", nil)
	emptyBytes, err := empty.Bytes(ctx)
	if err != nil {
		t.Fatalf("empty.Bytes() error = %v", err)
	}
	if len(emptyBytes) != 0 {
		t.Fatalf("len(empty.Bytes()) = %d, want 0", len(emptyBytes))
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.Bytes(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("Bytes(canceled) error = %v, want context.Canceled", err)
	}
}

func TestBindFiles(t *testing.T) {
	if item := device.BindFiles(nil); item == nil {
		t.Fatal("BindFiles(nil) returned nil view.Item")
	} else if bf, ok := item.(view.BindFilesItem); !ok || bf.OnFiles != nil {
		t.Fatalf("BindFiles(nil) = %#v, want zero BindFilesItem", item)
	}

	var got []device.File
	item := device.BindFiles(func(files []device.File) {
		got = files
	})
	bf, ok := item.(view.BindFilesItem)
	if !ok {
		t.Fatalf("BindFiles returned %T, want view.BindFilesItem", item)
	}

	f1 := device.NewMemoryFile("a.txt", "text/plain", []byte("a"))
	f2 := device.NewMemoryFile("b.txt", "text/plain", []byte("b"))

	tests := []struct {
		name       string
		raw        any
		wantLen    int
		nativeOnly bool
	}{
		{name: "nil", raw: nil, wantLen: 0},
		{name: "empty_slice", raw: []device.File{}, wantLen: 0},
		{name: "slice", raw: []device.File{f1, f2}, wantLen: 2},
		{name: "ptr_slice", raw: &[]device.File{f1}, wantLen: 1, nativeOnly: true},
		{name: "nil_ptr_slice", raw: (*[]device.File)(nil), wantLen: 0, nativeOnly: true},
		{name: "single_file", raw: f1, wantLen: 1, nativeOnly: true},
		{name: "unknown_type", raw: "invalid", wantLen: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.nativeOnly && isWasmTarget() {
				return
			}
			got = nil
			bf.OnFiles(tc.raw)
			if len(got) != tc.wantLen {
				t.Fatalf("len(got) = %d, want %d", len(got), tc.wantLen)
			}
		})
	}
}

func TestClipboard(t *testing.T) {
	ctx := context.Background()
	if err := device.ClipboardWriteText(ctx, "x"); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("ClipboardWriteText unmocked error = %v, want ErrUnavailable", err)
	}
	if _, err := device.ClipboardReadText(ctx); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("ClipboardReadText unmocked error = %v, want ErrUnavailable", err)
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mctx := device.WithMock(ctx, mock)

	if err := device.ClipboardWriteText(mctx, "copied"); err != nil {
		t.Fatalf("ClipboardWriteText() error = %v", err)
	}
	got, err := device.ClipboardReadText(mctx)
	if err != nil {
		t.Fatalf("ClipboardReadText() error = %v", err)
	}
	if got != "copied" {
		t.Fatalf("ClipboardReadText() = %q, want %q", got, "copied")
	}

	wantErr := errors.New("clipboard locked")
	mock.ClipboardErr = wantErr
	if err := device.ClipboardWriteText(mctx, "x"); !errors.Is(err, wantErr) {
		t.Fatalf("ClipboardWriteText() error = %v, want %v", err, wantErr)
	}
	if _, err := device.ClipboardReadText(mctx); !errors.Is(err, wantErr) {
		t.Fatalf("ClipboardReadText() error = %v, want %v", err, wantErr)
	}

	canceled, cancel := context.WithCancel(mctx)
	cancel()
	if err := device.ClipboardWriteText(canceled, "x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("ClipboardWriteText(canceled) = %v, want context.Canceled", err)
	}
	if _, err := device.ClipboardReadText(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("ClipboardReadText(canceled) = %v, want context.Canceled", err)
	}
}

func TestGeolocation(t *testing.T) {
	ctx := context.Background()
	if _, err := device.GetCurrentPosition(ctx); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("GetCurrentPosition unmocked error = %v, want ErrUnavailable", err)
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mock.Position = device.GeoPosition{
		Lat:       37.422,
		Lng:       -122.084,
		Accuracy:  5.5,
		Timestamp: 1700000000,
	}
	mctx := device.WithMock(ctx, mock)

	pos, err := device.GetCurrentPosition(mctx)
	if err != nil {
		t.Fatalf("GetCurrentPosition() error = %v", err)
	}
	if pos != mock.Position {
		t.Fatalf("GetCurrentPosition() = %+v, want %+v", pos, mock.Position)
	}

	mock.PositionErr = device.ErrPermissionDenied
	if _, err := device.GetCurrentPosition(mctx); !errors.Is(err, device.ErrPermissionDenied) {
		t.Fatalf("GetCurrentPosition() error = %v, want ErrPermissionDenied", err)
	}

	canceled, cancel := context.WithCancel(mctx)
	cancel()
	if _, err := device.GetCurrentPosition(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetCurrentPosition(canceled) = %v, want context.Canceled", err)
	}
}

func TestNotifications(t *testing.T) {
	ctx := context.Background()
	if perm, err := device.RequestNotificationPermission(ctx); !errors.Is(err, device.ErrUnavailable) || perm != device.NotificationDenied {
		t.Fatalf("RequestNotificationPermission unmocked = (%q, %v), want (denied, ErrUnavailable)", perm, err)
	}
	if err := device.ShowNotification(ctx, "hi", "body"); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("ShowNotification unmocked error = %v, want ErrUnavailable", err)
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mctx := device.WithMock(ctx, mock)

	perm, err := device.RequestNotificationPermission(mctx)
	if err != nil || perm != device.NotificationDefault {
		t.Fatalf("RequestNotificationPermission() = (%q, %v), want (default, nil)", perm, err)
	}

	mock.NotificationPerm = ""
	perm, err = device.RequestNotificationPermission(mctx)
	if err != nil || perm != device.NotificationDefault {
		t.Fatalf("RequestNotificationPermission(empty) = (%q, %v), want (default, nil)", perm, err)
	}

	mock.NotificationPerm = device.NotificationGranted
	if err := device.ShowNotification(mctx, "Alert", "Build finished"); err != nil {
		t.Fatalf("ShowNotification() error = %v", err)
	}
	if len(mock.Notifications) != 1 || mock.Notifications[0] != (device.ShownNotification{Title: "Alert", Body: "Build finished"}) {
		t.Fatalf("mock.Notifications = %+v, want 1 matching notification", mock.Notifications)
	}

	mock.NotificationPerm = device.NotificationDenied
	if err := device.ShowNotification(mctx, "Alert", "Nope"); !errors.Is(err, device.ErrPermissionDenied) {
		t.Fatalf("ShowNotification(denied) error = %v, want ErrPermissionDenied", err)
	}

	wantErr := errors.New("notif error")
	mock.NotificationErr = wantErr
	if _, err := device.RequestNotificationPermission(mctx); !errors.Is(err, wantErr) {
		t.Fatalf("RequestNotificationPermission() error = %v, want %v", err, wantErr)
	}
	if err := device.ShowNotification(mctx, "x", "y"); !errors.Is(err, wantErr) {
		t.Fatalf("ShowNotification() error = %v, want %v", err, wantErr)
	}

	canceled, cancel := context.WithCancel(mctx)
	cancel()
	if _, err := device.RequestNotificationPermission(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("RequestNotificationPermission(canceled) = %v, want context.Canceled", err)
	}
	if err := device.ShowNotification(canceled, "x", "y"); !errors.Is(err, context.Canceled) {
		t.Fatalf("ShowNotification(canceled) = %v, want context.Canceled", err)
	}
}

func TestShare(t *testing.T) {
	ctx := context.Background()
	data := device.ShareData{Title: "GoWebFrameWerks", Text: "Check this out", URL: "https://example.com"}

	if device.CanShare(data) {
		t.Fatal("CanShare() = true on native, want false")
	}
	if err := device.Share(ctx, data); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("Share unmocked error = %v, want ErrUnavailable", err)
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mctx := device.WithMock(ctx, mock)
	if err := device.Share(mctx, data); err != nil {
		t.Fatalf("Share() error = %v", err)
	}
	if len(mock.Shared) != 1 || mock.Shared[0] != data {
		t.Fatalf("mock.Shared = %+v, want [%+v]", mock.Shared, data)
	}

	mock.ShareSupported = false
	if err := device.Share(mctx, data); !errors.Is(err, device.ErrUnsupportedShare) {
		t.Fatalf("Share(unsupported) error = %v, want ErrUnsupportedShare", err)
	}

	wantErr := errors.New("abort")
	mock.ShareErr = wantErr
	if err := device.Share(mctx, data); !errors.Is(err, wantErr) {
		t.Fatalf("Share() error = %v, want %v", err, wantErr)
	}

	canceled, cancel := context.WithCancel(mctx)
	cancel()
	if err := device.Share(canceled, data); !errors.Is(err, context.Canceled) {
		t.Fatalf("Share(canceled) = %v, want context.Canceled", err)
	}
}

func TestFullscreen(t *testing.T) {
	ctx := context.Background()
	if device.IsFullscreen() {
		t.Fatal("IsFullscreen() = true on native, want false")
	}
	if err := device.RequestFullscreen(ctx); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("RequestFullscreen unmocked error = %v, want ErrUnavailable", err)
	}
	if err := device.ExitFullscreen(ctx); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("ExitFullscreen unmocked error = %v, want ErrUnavailable", err)
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mctx := device.WithMock(ctx, mock)

	if err := device.RequestFullscreen(mctx); err != nil {
		t.Fatalf("RequestFullscreen() error = %v", err)
	}
	if !mock.Fullscreen {
		t.Fatal("mock.Fullscreen = false, want true")
	}
	if err := device.ExitFullscreen(mctx); err != nil {
		t.Fatalf("ExitFullscreen() error = %v", err)
	}
	if mock.Fullscreen {
		t.Fatal("mock.Fullscreen = true, want false")
	}

	wantErr := errors.New("fullscreen blocked")
	mock.FullscreenErr = wantErr
	if err := device.RequestFullscreen(mctx); !errors.Is(err, wantErr) {
		t.Fatalf("RequestFullscreen() error = %v, want %v", err, wantErr)
	}
	if err := device.ExitFullscreen(mctx); !errors.Is(err, wantErr) {
		t.Fatalf("ExitFullscreen() error = %v, want %v", err, wantErr)
	}

	canceled, cancel := context.WithCancel(mctx)
	cancel()
	if err := device.RequestFullscreen(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("RequestFullscreen(canceled) = %v, want context.Canceled", err)
	}
	if err := device.ExitFullscreen(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("ExitFullscreen(canceled) = %v, want context.Canceled", err)
	}
}

func TestWakeLock(t *testing.T) {
	ctx := context.Background()
	if _, err := device.RequestWakeLock(ctx); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("RequestWakeLock unmocked error = %v, want ErrUnavailable", err)
	}

	var nilSentinel *device.WakeLockSentinel
	if err := nilSentinel.Release(ctx); err != nil {
		t.Fatalf("nilSentinel.Release() error = %v", err)
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mctx := device.WithMock(ctx, mock)

	s, err := device.RequestWakeLock(mctx)
	if err != nil {
		t.Fatalf("RequestWakeLock() error = %v", err)
	}
	if err := s.Release(mctx); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if !mock.WakeLockReleased {
		t.Fatal("mock.WakeLockReleased = false, want true")
	}
	// Second release must be an idempotent no-op.
	if err := s.Release(mctx); err != nil {
		t.Fatalf("second Release() error = %v", err)
	}

	wantErr := errors.New("not allowed")
	mock.WakeLockErr = wantErr
	if _, err := device.RequestWakeLock(mctx); !errors.Is(err, wantErr) {
		t.Fatalf("RequestWakeLock() error = %v, want %v", err, wantErr)
	}

	canceled, cancel := context.WithCancel(mctx)
	cancel()
	if _, err := device.RequestWakeLock(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("RequestWakeLock(canceled) = %v, want context.Canceled", err)
	}
	if err := (&device.WakeLockSentinel{}).Release(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("Release(canceled) = %v, want context.Canceled", err)
	}
}

func TestPermissionsAndGamepads(t *testing.T) {
	ctx := context.Background()
	if _, err := device.QueryPermission(ctx, ""); !errors.Is(err, device.ErrEmptyPermission) {
		t.Fatalf("QueryPermission(\"\") error = %v, want ErrEmptyPermission", err)
	}
	if _, err := device.QueryPermission(ctx, "geolocation"); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("QueryPermission unmocked error = %v, want ErrUnavailable", err)
	}
	if isWasmTarget() {
		if gps := device.Gamepads(); len(gps) != 0 {
			t.Fatalf("Gamepads() = %+v, want empty", gps)
		}
		return
	}

	mock := device.NewMock()
	mock.Permissions["clipboard-read"] = "granted"
	mctx := device.WithMock(ctx, mock)

	state, err := device.QueryPermission(mctx, "clipboard-read")
	if err != nil || state != "granted" {
		t.Fatalf("QueryPermission(clipboard-read) = (%q, %v), want (granted, nil)", state, err)
	}
	state, err = device.QueryPermission(mctx, "camera")
	if err != nil || state != "default" {
		t.Fatalf("QueryPermission(camera) = (%q, %v), want (default, nil)", state, err)
	}

	wantErr := errors.New("perm error")
	mock.PermissionErr = wantErr
	if _, err := device.QueryPermission(mctx, "camera"); !errors.Is(err, wantErr) {
		t.Fatalf("QueryPermission() error = %v, want %v", err, wantErr)
	}

	canceled, cancel := context.WithCancel(mctx)
	cancel()
	if _, err := device.QueryPermission(canceled, "camera"); !errors.Is(err, context.Canceled) {
		t.Fatalf("QueryPermission(canceled) = %v, want context.Canceled", err)
	}

	if gps := device.Gamepads(); len(gps) != 0 {
		t.Fatalf("Gamepads() = %+v, want empty", gps)
	}
}

func TestMockConcurrency(t *testing.T) {
	mock := device.NewMock()
	ctx := device.WithMock(context.Background(), mock)

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = device.ClipboardWriteText(ctx, "concurrent")
			_, _ = device.ClipboardReadText(ctx)
			_ = device.ShowNotification(ctx, "t", "b")
			_ = device.Share(ctx, device.ShareData{Title: "t"})
			_ = device.RequestFullscreen(ctx)
			_ = device.ExitFullscreen(ctx)
			if s, err := device.RequestWakeLock(ctx); err == nil {
				_ = s.Release(ctx)
			}
			_, _ = device.QueryPermission(ctx, "geolocation")
			_, _ = device.GetNetworkInfo(ctx)
			_, _ = device.ScreenOrientation(ctx)
			_ = device.HardwareConcurrency(ctx)
			_ = device.PreferredLanguages(ctx)
			_ = device.Vibrate(ctx, 25)
			_ = device.DownloadBlob(ctx, "out.txt", "text/plain", []byte("hi"))
		}()
	}
	wg.Wait()

	buf := bytes.NewBuffer(nil)
	f := device.NewMemoryFile("c.bin", "application/octet-stream", []byte("abc"))
	if _, err := io.Copy(buf, f.Reader()); err != nil || buf.String() != "abc" {
		t.Fatalf("io.Copy(f.Reader()) = (%q, %v), want (abc, nil)", buf.String(), err)
	}
}

func TestNetworkInfo(t *testing.T) {
	ctx := context.Background()
	if _, err := device.GetNetworkInfo(ctx); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("GetNetworkInfo unmocked error = %v, want ErrUnavailable", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := device.GetNetworkInfo(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetNetworkInfo(canceled) = %v, want context.Canceled", err)
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mock.Network = device.NetworkInfo{
		EffectiveType: "4g",
		DownlinkMbps:  10.5,
		RTTMs:         50,
		SaveData:      true,
	}
	mctx := device.WithMock(ctx, mock)

	got, err := device.GetNetworkInfo(mctx)
	if err != nil {
		t.Fatalf("GetNetworkInfo() error = %v", err)
	}
	if got != mock.Network {
		t.Fatalf("GetNetworkInfo() = %+v, want %+v", got, mock.Network)
	}

	wantErr := errors.New("network probe failed")
	mock.NetworkErr = wantErr
	if _, err := device.GetNetworkInfo(mctx); !errors.Is(err, wantErr) {
		t.Fatalf("GetNetworkInfo() error = %v, want %v", err, wantErr)
	}
}

func TestScreenOrientation(t *testing.T) {
	ctx := context.Background()
	if _, err := device.ScreenOrientation(ctx); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("ScreenOrientation unmocked error = %v, want ErrUnavailable", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := device.ScreenOrientation(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("ScreenOrientation(canceled) = %v, want context.Canceled", err)
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mock.Orientation = device.ScreenOrientationInfo{
		Type:  "landscape-primary",
		Angle: 90,
	}
	mctx := device.WithMock(ctx, mock)

	got, err := device.ScreenOrientation(mctx)
	if err != nil {
		t.Fatalf("ScreenOrientation() error = %v", err)
	}
	if got != mock.Orientation {
		t.Fatalf("ScreenOrientation() = %+v, want %+v", got, mock.Orientation)
	}

	wantErr := errors.New("orientation unavailable")
	mock.OrientationErr = wantErr
	if _, err := device.ScreenOrientation(mctx); !errors.Is(err, wantErr) {
		t.Fatalf("ScreenOrientation() error = %v, want %v", err, wantErr)
	}
}

func TestHardwareConcurrencyAndLanguages(t *testing.T) {
	ctx := context.Background()

	// Fallback must always be >= 1 on both native and Wasm.
	if got := device.HardwareConcurrency(ctx); got < 1 {
		t.Fatalf("HardwareConcurrency(unmocked) = %d, want >= 1", got)
	}
	if isWasmTarget() {
		// PreferredLanguages must not panic on Node.js Wasm.
		_ = device.PreferredLanguages(ctx)
		return
	}

	if got := device.HardwareConcurrency(ctx); got != runtime.NumCPU() {
		t.Fatalf("HardwareConcurrency(unmocked) = %d, want runtime.NumCPU() (%d)", got, runtime.NumCPU())
	}
	if langs := device.PreferredLanguages(ctx); langs != nil {
		t.Fatalf("PreferredLanguages(unmocked) = %v, want nil", langs)
	}

	mock := device.NewMock()
	mock.Cores = 8
	mock.Languages = []string{"en-US", "fr-FR"}
	mctx := device.WithMock(ctx, mock)

	if got := device.HardwareConcurrency(mctx); got != 8 {
		t.Fatalf("HardwareConcurrency(mock) = %d, want 8", got)
	}

	// Zero or negative mock cores falls back to runtime.NumCPU().
	mock.Cores = 0
	if got := device.HardwareConcurrency(mctx); got != runtime.NumCPU() {
		t.Fatalf("HardwareConcurrency(mock.Cores=0) = %d, want %d", got, runtime.NumCPU())
	}

	langs := device.PreferredLanguages(mctx)
	if len(langs) != 2 || langs[0] != "en-US" || langs[1] != "fr-FR" {
		t.Fatalf("PreferredLanguages() = %v, want [en-US fr-FR]", langs)
	}
	// Mutating returned slice must not mutate Mock.Languages.
	langs[0] = "de-DE"
	if mock.Languages[0] != "en-US" {
		t.Fatalf("PreferredLanguages returned aliased slice: mock.Languages = %v", mock.Languages)
	}

	mock.Languages = nil
	if got := device.PreferredLanguages(mctx); got != nil {
		t.Fatalf("PreferredLanguages(empty) = %v, want nil", got)
	}
}

func TestVibrate(t *testing.T) {
	ctx := context.Background()
	if device.Vibrate(ctx, 100) {
		t.Fatal("Vibrate(unmocked) = true, want false")
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if device.Vibrate(canceled, 100) {
		t.Fatal("Vibrate(canceled) = true, want false")
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mctx := device.WithMock(ctx, mock)

	if !device.Vibrate(mctx, 200, 100, 200) {
		t.Fatal("Vibrate(pattern) = false, want true")
	}
	// Negative values clamped to 0.
	if !device.Vibrate(mctx, -50, 75) {
		t.Fatal("Vibrate(negative) = false, want true")
	}
	// Empty pattern cancels vibration cleanly.
	if !device.Vibrate(mctx) {
		t.Fatal("Vibrate(empty) = false, want true")
	}
	if len(mock.Vibrations) != 3 {
		t.Fatalf("len(mock.Vibrations) = %d, want 3", len(mock.Vibrations))
	}
	if len(mock.Vibrations[0]) != 3 || mock.Vibrations[0][0] != 200 || mock.Vibrations[0][1] != 100 || mock.Vibrations[0][2] != 200 {
		t.Fatalf("mock.Vibrations[0] = %v, want [200 100 200]", mock.Vibrations[0])
	}
	if len(mock.Vibrations[1]) != 2 || mock.Vibrations[1][0] != 0 || mock.Vibrations[1][1] != 75 {
		t.Fatalf("mock.Vibrations[1] = %v, want [0 75]", mock.Vibrations[1])
	}
	if len(mock.Vibrations[2]) != 0 {
		t.Fatalf("mock.Vibrations[2] = %v, want []", mock.Vibrations[2])
	}

	mock.VibrateSupported = false
	if device.Vibrate(mctx, 50) {
		t.Fatal("Vibrate(unsupported) = true, want false")
	}
}

func TestDownloadBlob(t *testing.T) {
	ctx := context.Background()
	if err := device.DownloadBlob(ctx, "report.csv", "text/csv", []byte("a,b\n1,2\n")); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("DownloadBlob unmocked error = %v, want ErrUnavailable", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := device.DownloadBlob(canceled, "report.csv", "text/csv", []byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("DownloadBlob(canceled) = %v, want context.Canceled", err)
	}
	if isWasmTarget() {
		return
	}

	mock := device.NewMock()
	mctx := device.WithMock(ctx, mock)

	payload := []byte("hello,csv")
	if err := device.DownloadBlob(mctx, "report.csv", "text/csv", payload); err != nil {
		t.Fatalf("DownloadBlob() error = %v", err)
	}
	// Mutating caller slice must not affect recorded download data.
	payload[0] = 'X'

	// Filename sanitization edge cases + default mime type.
	cases := []struct {
		inName   string
		inMime   string
		wantName string
		wantMime string
	}{
		{inName: "../../etc/passwd", inMime: "", wantName: "passwd", wantMime: "application/octet-stream"},
		{inName: `C:\Users\me\secret:file*?.txt`, inMime: " text/plain ", wantName: "secret_file__.txt", wantMime: "text/plain"},
		{inName: "  ...  ", inMime: "", wantName: "download", wantMime: "application/octet-stream"},
		{inName: "bad\x00name\r\n.json", inMime: "application/json", wantName: "badname.json", wantMime: "application/json"},
		{inName: "", inMime: "text/plain", wantName: "download", wantMime: "text/plain"},
	}

	for _, tc := range cases {
		if err := device.DownloadBlob(mctx, tc.inName, tc.inMime, []byte("ok")); err != nil {
			t.Fatalf("DownloadBlob(%q) error = %v", tc.inName, err)
		}
	}

	if len(mock.Downloads) != 1+len(cases) {
		t.Fatalf("len(mock.Downloads) = %d, want %d", len(mock.Downloads), 1+len(cases))
	}
	if mock.Downloads[0].Filename != "report.csv" || mock.Downloads[0].MimeType != "text/csv" || string(mock.Downloads[0].Data) != "hello,csv" {
		t.Fatalf("mock.Downloads[0] = %+v, unexpected", mock.Downloads[0])
	}
	for i, tc := range cases {
		got := mock.Downloads[i+1]
		if got.Filename != tc.wantName || got.MimeType != tc.wantMime {
			t.Fatalf("case %q: got (%q, %q), want (%q, %q)", tc.inName, got.Filename, got.MimeType, tc.wantName, tc.wantMime)
		}
	}

	wantErr := errors.New("download blocked")
	mock.DownloadErr = wantErr
	if err := device.DownloadBlob(mctx, "a.txt", "text/plain", []byte("a")); !errors.Is(err, wantErr) {
		t.Fatalf("DownloadBlob() error = %v, want %v", err, wantErr)
	}
}
