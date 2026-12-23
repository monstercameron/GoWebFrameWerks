# 06 — Browser Platform, Motion & i18n

Every optional subsystem in GoWebFrameWerks is **zero-cost-when-unused**: if your app does not import `web/*`, `anim`, `virtual`, `i18n`, or `flags`, those packages add **0 bytes** to your client `.wasm`. Every package shares one portable Go API across `js/wasm` (real browser APIs) and `!wasm` (thread-safe in-memory mocks/fallbacks for SSR and headless `testkit` tests) with zero `reflect`, `fmt`, or `regexp`.

---

## Browser Platform Suite (`web/*`)

All 18 `web/*` packages live under `github.com/monstercameron/GoWebFrameWerks/web/...`:

| Package | Browser APIs Wrapped | Native / SSR & Test Parity |
| --- | --- | --- |
| `web/storage` | `localStorage` (`LocalSignal`), `sessionStorage` (`SessionSignal`), cookies (`CookieSignal`, and the functions `Cookie`/`SetCookie`/`DeleteCookie`), OPFS (`ReadFile`/`WriteFile`/`ListFiles`/`RemoveFile`). Zero-reflect `StorageCodec[T]` (`StringCodec`, `IntCodec`, `Float64Codec`, `BoolCodec`) + schema `WithVersion` migration. | `storage.NewMemoryStorage()` + `storage.WithStorage(ctx, s)` |
| `web/storage/idb` | IndexedDB (`idb.Open`, versioned `Migration`s, stores/indexes, transactional `Fut[T]` + `Then` chains: `TxGet`, `TxPut`, `TxDelete`, `TxCount`, `TxByIndex`, `TxPutIndex`). | `idb.NewMemoryManager()` + `idb.WithManager(ctx, m)` |
| `web/storage/idb/sync` (`package idbsync`) | Local-first sync engine (`idbsync.New`, `idbsync.NewCollection`), durable IndexedDB outbox + pull cursor, Hybrid Logical Clocks (`NewClock`, `LastWriteWinsHLC`, `FieldMerge`), single-leader tab sharing, and peer presence. Imports directly alongside stdlib `"sync"` without an alias. | Shared `idb.NewMemoryManager()` + `realtime.NewBroadcastHub()` |
| `web/cache` | Cache Storage API (`window.caches`: `CacheNames`, `DeleteCache`, cache strategies). | Thread-safe in-memory cache store via `cache.WithStorage` |
| `web/pwa` | Service Worker `Register` with `State(t)` and `ApplyUpdate`, reactive `Online(ctx)`, `Install(ctx)` prompt, `ClearUserCaches`, durable `MutationQueue[T]` with conflict handling, and server-side `ManifestJSON`/`ServiceWorkerJS` (wired via `app.WithPWA`). | `pwa.NewController()` + `pwa.WithController(ctx, c)` |
| `web/realtime` | `DialWebSocket` (exponential `BackoffDelay` + jitter reconnect), `OpenEventSource` (SSE with `LastEventID`), and `OpenChannel` (`BroadcastBus` cross-tab pub/sub, `TypedChannel`, `LeaderElection`, `Presence`). | `realtime.NewBroadcastHub()` + `OpenChannelWithHub` |
| `web/observers` | Reactive `ObserveIntersection` (every element observer takes the `*h.ElRef` from `h.OnMount`; a value that cannot be observed is reported in the browser console, and on standard error in native tests), `ScrollSpy(ctx, sectionIDs, fn)` (calls `fn` with the id of the section in the top 40% of the viewport), `ObserveResize`, `ObserveMutation`, `MediaQuery`, `ReducedMotion`, `PrefersDark`, `PrefersHighContrast`, `ViewportSize`, `VisualViewport` (the part of the page that a person sees; its `Covered` is how far a fixed bar must move up to stand above the on-screen keyboard), `WindowFocused`, `PageVisibility`, `OnBeforeUnload`, `OnPageHide`. | `observers.NewMocks()` + `observers.WithMocks(ctx, m)` |
| `web/device` | Clipboard text & images (``ClipboardReadText`/`ClipboardWriteText`, `ClipboardWriteTextAsync` (the portable copy for a click handler: it reports a failure such as `ErrPermissionDenied` or `ErrUnavailable` to a callback and records on the Mock), `ReadClipboardImage`/`WriteClipboardImage`), Geolocation (`CurrentPosition`, `WatchPosition`), Pointer Lock (`RequestPointerLock`, `ExitPointerLock`, `PointerLocked`), rich Notifications (`ShowNotification`, `ShowNotificationWithOptions`, `RequestNotificationPermission`), App Badging (`SetAppBadge`, `ClearAppBadge`), Web Share (`Share`/`CanShare`), Fullscreen, Permissions, Wake Lock, Gamepads, `Network`, `ScreenOrientation`, `HardwareConcurrency`, `PreferredLanguages`, `Vibrate`, `DownloadBlob`, printing (`Print`, `PrintWithOptions`), `PreviewBytes` and `OpenBlob` (show a picture or a PDF the app holds as bytes; only types a browser never runs), `OpenFile`/`SaveFile`, `BindFiles`, `File.Shrink` (a smaller, upright copy of a picture, made in the browser before its bytes enter Wasm memory), and `ResizeImage` (the same for a picture the app holds as bytes; always drops metadata such as the place a photo was taken). | `device.NewMock()` + `device.WithMock(ctx, m)`; `device.WithImageResizeProvider(ctx, p)` for `ResizeImage` |
| `web/media` | Camera/microphone capture (`UserMedia`), chunked recording (`NewRecorder`, `IsTypeSupported`), and OS media controls (`SetMediaSession`, `SetPlaybackState`) with automatic `rx.Owner` cleanup. | `media.WithProvider(ctx, p)` / `media.SetProvider` |
| `web/push` | Client `PushManager` subscriptions (`Subscribe`, `Subscription`, `Unsubscribe`, `Supported`) plus zero-dependency server-side RFC 8291 (`aes128gcm`) `EncryptPayload`, RFC 8292 `GenerateVAPIDKeys` / `BuildVAPIDHeader`, and `Send`. | `push.NewClientController()` + `push.WithClientController` & `DecryptPayloadForTest` |
| `web/vitals` | Real-User Core Web Vitals (`Observe` for LCP, INP, CLS, FCP, TTFB), official Google thresholds (`Rate`), W3C session-window `CLSAccumulator`, and P98 `INPAccumulator`. | `vitals.NewReporter()` + `vitals.WithReporter(ctx, r)` |
| `web/scheduler` | Cooperative main-thread yielding (`Yield`), Prioritized Task Scheduling (`PostTask` with `user-blocking` / `user-visible` / `background`), `RequestIdle`, and chunked slice processing (`ForEachChunked`). | Lightweight Go scheduler primitives on `!wasm` |
| `web/locks` | Cross-tab Web Locks API (`Request`, `Query`, `Supported`, `ModeExclusive`/`ModeShared`) backed by `navigator.locks` with graceful fallback. | `locks.NewManager()` + `locks.WithManager(ctx, m)` |
| `web/graphics` | Shared `FrameScheduler` (`NewRAF`, `MaxFrameDeltaMs = 50.0`), typed WAAPI `Animate`, `StartViewTransition`, and `Canvas2D`. | Deterministic `FrameScheduler` stepping for unit tests |
| `web/crypto` | Web Crypto API (`SHA256`, `SHA384`, `SHA512`, `HMACSHA256`, `RandomBytes`, `RandomUUID`, `ConstantTimeEqual`). | Go stdlib `crypto/*` with identical outputs |
| `web/intl` | Browser `Intl` (`FormatNumber`, `FormatCurrency`, `FormatDateTime`, `FormatRelativeTime`, CLDR `PluralRule`, Collator `Compare`/`SortStrings`, `FormatList`, and `Segment` grapheme/word/sentence segmentation). | Deterministic Go stdlib formatting, collation, list, segmentation, and CLDR plural rules |
| `web/workers` | Low-level Dedicated Workers (`Spawn`), `SharedWorker` (`SpawnShared`), `MessagePort`, `SelfPort`, and Transferable `Uint8Array` messaging (ideal for separate-binary worker artifacts). | `workers.NewMockWorkerPair()` loopback pair |
| `web/interop` | First-class Strict-CSP third-party JS widget adapter (`Widget[P]`, `WidgetConfig[P]`, `ScriptPolicy`, `ValidateScriptPolicy`, `LoadScript`, `JSGlobal`, `Call`) with zero `eval` and deterministic `rx.OnCleanup` teardown (see [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md)). | `interop.WithScriptLoader`, `interop.SetMockGlobal` |

### Choosing Between `parallel` and `web/workers` on Static Hosting

- **Same-binary multi-core compute (`parallel`):** Reuses your already-compiled `WebAssembly.Module` via `window.__FW_LOADER__` with **zero extra `.wasm` downloads** and **no `COOP`/`COEP` headers required** on static hosting (GitHub Pages, S3, Netlify). Check active worker state at runtime via `pool.IsUsingWebWorkers()`, `pool.WorkerCount()`, and `pool.FallbackReason()` (dev builds emit `FW-PARALLEL-FALLBACK` if Web Workers are unavailable). Only `parallel.SharedRing` (`SharedArrayBuffer`) requires cross-origin isolation. See [05 — RPC, gRPC-WS & Multi-Core Parallelism](05-rpc-grpcws-parallel.md).
- **Separate-binary engines (`web/workers`):** Use `web/workers.Spawn` to lazy-load heavy, infrequently used engines (PDF generators, SQLite/DuckDB, media transcoders) in a separate worker binary and call `w.Terminate()` afterward to reclaim 100% of that worker's Wasm linear memory. See [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md).

### Persistent Signals & Offline IndexedDB Example

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func setupOfflineState(ctx context.Context) (*storage.StoredSignal[string], *idb.DB, error) {
	theme := storage.LocalSignal(ctx, "ui.theme", "light", storage.WithCodec(storage.StringCodec))

	db, err := idb.Open(ctx, "notes-db", idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: "notes"})
				},
			},
		},
	})
	if err != nil {
		return nil, nil, err
	}

	_ = pwa.Online(ctx)
	return theme, db, nil
}
```

See [examples/08-offline-pwa-idb/ui.go](../examples/08-offline-pwa-idb/ui.go) for a complete offline-first PWA using `storage.LocalSignal`, `idb`, and `pwa.MutationQueue`.

### Cookies (`storage.Cookie`, `storage.SetCookie`, `storage.DeleteCookie`, `storage.CookieSignal`)

`web/storage` exposes three cookie functions, all taking a context:

- `storage.Cookie(ctx, name) (string, error)` returns the value, or `ErrNotFound`.
- `storage.SetCookie(ctx, name, val, storage.CookieOptions{...})` writes it. Options cover `Path`, `Domain`, `MaxAge`, `Expires`, `Secure`, and `SameSite`.
- `storage.DeleteCookie(ctx, name)` expires it.

`storage.CookieSignal` is the reactive form. It is a `*storage.StoredSignal[T]` backed by one cookie, with the same codecs and `Err(t)` as `LocalSignal`:

```go
theme := storage.CookieSignal(ctx, "theme", "light", storage.CookieOptions{Path: "/", MaxAge: 60 * 60 * 24 * 365})
theme.Set("dark")   // writes document.cookie in the browser
theme.Remove()      // expires the cookie and resets the signal to "light"
```

On the server, cookies belong to the request. During SSR, a `CookieSignal` or `Cookie` call reads the visitor's cookies, and a `Set` stays in that render. To send a cookie to the browser with the SSR response, call `rpc.SetCookie` (see [04 — Routing, SSR & HTTP](04-routing-ssr-http.md#reading-the-request-during-ssr-appcookie-appheader-rpccookie)).

### Printing the Page (`device.Print`, `device.PrintWithOptions`)

`device.Print(ctx)` opens the browser's print window and returns when it has closed. Updates made before the call are in the DOM first, so a page can show a version meant for paper, print it, and go back:

```go
paper := rx.New(false) // the page shows its paper version while true
notice := rx.New("")

h.Button(h.T("Print or save as PDF"), h.Click(func() {
	paper.Set(true)
	app.Go(ctx, func(ctx context.Context) {
		err := device.PrintWithOptions(ctx, device.PrintOptions{Title: "Invoice 2026-041"})
		paper.Set(false)
		if errors.Is(err, device.ErrUnavailable) {
			notice.Set("This browser cannot print the page.")
		}
	})
}))
```

- **It blocks.** Call it from `app.Go`, not directly in an event handler or an effect, and pass the component's context so that it can find the pending renders.
- **`Title`** replaces `document.title` while printing, because browsers offer it as the name of the PDF file. The old title comes back on success, on an error and on cancellation. A title the page itself sets in the meantime stays.
- **Closing.** Desktop browsers stop the page until the window closes. Mobile browsers return at once, so there the call waits for `afterprint`. Some send that event early or never. Without it, the call returns when the user is back on the page, and after two minutes on a visible page at the latest.
- **`ErrUnavailable`** means that no print window opened: on a server, or in a browser that ignores `window.print` (sandboxed frames, some in-app browsers). A `nil` result does not say that the user printed; browsers do not report that.
- **Tests.** `device.NewMock()` records calls in `Prints`, returns `PrintErr`, and calls `OnPrint` with the page as it would be printed. Headless Chrome opens no window and never sends `afterprint`, so replace `window.print` in browser tests.

### Notifications That Open an Address (`device.NotificationOptions.URL`)

Set `URL` to say where a press on a notification leads:

```go
_, err := device.ShowNotificationWithOptions(ctx, device.NotificationOptions{
	Title: "Reminder",
	Body:  "Your order is ready",
	URL:   "/notifications?open=7",
})
if err != nil {
	log.Print(err) // no permission, or an address of another origin
}
```

- It works through the `Notification` constructor and through the service worker that `pwa.ServiceWorkerJS` makes (served by `app.WithPWA`). The service worker also opens the address when the page has been closed since. A press on a push notification does the same with the `url` of its payload (`push.PushMessage.URL`).
- A press focuses an open window of the app, and the router takes it to the address without a full load. If the router has no such route, or the page does not answer, the address is loaded in that window. A new window opens only when there is none. Without a `URL`, a press on a notification from the service worker focuses the open window where it is, or opens the start of the app.
- Only addresses of the app's own origin are accepted. `ShowNotificationWithOptions` returns `ErrInvalidNotificationURL` for any other, and the service worker checks again, because a push payload is not trusted.
- With a base path (`<base href="/repo/">`, as `fw export --base` writes), `/notifications` opens `/repo/notifications`. The service worker uses its scope as the base path for push payloads. In a hash-mode app, write `#/notifications`.
- **The service worker cannot call `OnClick` or `OnClose`:** it runs without the page. It shows the notification on Android Chrome, which refuses the constructor, and whenever `Actions` are set. The callbacks are then dropped without an error, so use `URL` for a press that must lead somewhere. Setting a callback also makes a desktop browser use the constructor, whose notification does not outlive the page.
- `Data` stays a plain string in the browser's `Notification.data`, unless `URL` is set. Then it is the object `{url, data}`.

In native tests, `mock.TriggerNotificationClick(i)` adds the address to `mock.OpenedURLs`.

### Starting Without a Network, and Updates in One Piece (`pwa.ServerConfig`, `Registration.State`)

`app.WithPWA` serves `/sw.js`, a service worker that keeps one version of the app on the device. For an app whose router works in the browser, name the page that starts it, the program, and the addresses that belong to the server:

```go
// buildHash must change with every deploy.
func offlineApp(buildHash, wasmGzipSHA256 string) app.HandlerOption {
	return app.WithPWA(pwa.ServerConfig{
		Name:      "My App",
		BuildHash: buildHash,
		CacheName: "myapp-",
		Shell:     "/index.html",
		Network:   []string{"/api/", "/console/"},
		Files: []pwa.File{
			{URL: "/app.wasm", From: "/app.wasm.gz", SHA256: wasmGzipSHA256},
		},
	})
}
```

- **`Shell` answers every navigation**, also to an address that was never visited, from the store of the running version. List in `Network` every path prefix whose pages, downloads or sign-in callbacks come from the server: the worker does not touch requests under them. A navigation to an address in `Files`, or under `/_fw/`, does not get the shell either.
- **Files are stored all or none.** The installation fails, and the running version stays, when a file does not answer 200, is redirected, arrives as an HTML page in place of another type (a login page), does not match its `SHA256`, or does not fit on the disk. `PrecacheURLs` get the same checks without a digest.
- **`SHA256` is that of the file at `From` as it is on the server**, so for `app.wasm.gz` what `sha256sum app.wasm.gz` prints. Give one for each file that a deploy can change while a browser is installing, the shell too: list its URL in `Files`.
- **A `From` that ends in `.gz` is stored compressed** and unpacked each time it is served, with the content type of `URL`. The server must send it without `Content-Encoding`; otherwise the browser unpacks it on the way, and the installation fails and says so. This saves space, not time: the page gets an answer that the worker builds, and a browser may then compile the program at every start instead of keeping the compiled code. Leave `From` out when a fast start matters more.
- **A version that waits also takes over when every tab of the app is closed.** Browsers do this without asking. `ApplyUpdate` only makes it happen sooner.
- **Two versions never share a store.** The cache is named `CacheName` + `fw-precache-` + `BuildHash` + a digest of the worker. On activation the worker deletes only the caches of its own app that carry another version. Give each app on one origin its own `CacheName`. `pwa.ClearUserCaches` keeps these caches.
- **Visited pages are not stored**, because a page rendered for somebody who is signed in would stay on the device. HTML is stored only for the addresses you name in `Shell`, `Files` and `PrecacheURLs`, which must be the same for everybody. A page that the server marks `private` or `no-store` fails the installation, unless its `SHA256` is given. An offline navigation to any other page gets a short "You are offline" page with status 503.

Without `Shell`, for an app whose pages come from the server, navigations go to the network, and a page in `PrecacheURLs` is the fallback offline. A stored file is then answered without asking the network only if its address belongs to one version: a hash in the name, as `fw build` writes, or an answer marked `immutable`. Any other file is asked from the network first, because the page may already be of a newer version.

`Registration.State(t)` tells what the newest worker does, and `ApplyUpdate` returns when it controls the page, which is the moment to reload:

```go
func updateBar(ctx context.Context, reg *pwa.Registration, reload func()) h.Node {
	return h.Div(
		h.Text(func(t *rx.Track) string {
			switch s := reg.State(t); s.Phase {
			case pwa.WorkerWaiting:
				return "A new version is ready."
			case pwa.WorkerFailed:
				return "The update could not be stored: " + s.Reason
			}
			return ""
		}),
		h.Button(h.T("Update"), h.Click(func() {
			app.Go(ctx, func(ctx context.Context) {
				ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				if err := reg.ApplyUpdate(ctx); err == nil {
					reload()
				}
			})
		})),
	)
}
```

`ApplyUpdate` waits, so call it in `app.Go` or `rx.Action`. Called directly in an event handler with the component's `ctx`, it asks the worker to take over and returns an error at once; with a context that does not come from the app it would block the page. Other open tabs are taken over too and see `WorkerActive`. In native tests, `Controller.SetWorkerState` simulates each phase.

### Server-Side Storage Is Per Request (`web/storage`)

On the server, `web/storage` never shares state between requests. Each SSR render gets its own store, seeded with the request's cookies. Local storage, session storage and cookies written during the render are discarded when it ends, and no other request can read them. A context with no store gets a new empty store on each call. A signal keeps its own writes, but no other signal, cookie call or request sees them. Tests and CLI code that need shared state should attach one store with `storage.WithStorage(ctx, storage.NewMemoryStorage())` and pass that context to every call.

```go
st := storage.NewMemoryStorage()
ctx = storage.WithStorage(ctx, st)
storage.LocalSignal(ctx, "mode", "").Set("dark")
```

---

## Stateful Motion (`anim`) & 10k-Row Virtualization (`virtual`)

### Physics Springs, Reversible Presence & 4-Phase WAAPI `ForFLIP` (`anim`)

Package `anim` builds GPU-composited, interruptible animations that automatically respect `prefers-reduced-motion` (`anim.MotionPreference(ctx)`):

- **`anim.NewSpringSignal(ctx, cfg, target)`:** Damped harmonic oscillator implementing `rx.Read[float64]`. Clamps frame deltas to `<= 50 ms`, idles at 0% CPU when settled, and snaps immediately under reduced motion. Drive strict-CSP transforms with `css.BindPx("--x", spring.Get)`.
- **`anim.Presence(when, tr, render)`:** Keeps exiting nodes mounted during their WAAPI exit animation and reverses smoothly if toggled back before completion.
- **`anim.ForFLIP(list, opts, render)`:** 4-phase batched FLIP list reordering (First, Last, Invert, Play) over `*rx.KeyedList[K, T]` using Web Animations API transforms.
- **Delays:** `Transition.Delay`, or `anim.WithDelay(d)` on a preset, waits before the enter animation and shows its first keyframe meanwhile. `ExitDelay` and `anim.WithExitDelay(d)` wait before the exit. Give each item its own delay to start them one after the other. `graphics.AnimOptions.Delay` does the same for a single `graphics.Animate` call.

```go
package example

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var sliderStyle = css.Style(
	css.Width(css.Px(48)),
	css.Height(css.Px(48)),
	css.Radius(css.Px(12)),
	css.Bg("#2563eb"),
	css.Transform("translateX(var(--x, 0px))"),
)

func springBox(ctx context.Context, targetX *rx.Signal[float64], visible *rx.Signal[bool]) h.Node {
	x := anim.NewSpringSignal(ctx, anim.SpringDefault, targetX.Get)
	fade := anim.Transition{
		Enter:    []anim.Keyframe{{"opacity": "0"}, {"opacity": "1"}},
		Exit:     []anim.Keyframe{{"opacity": "1"}, {"opacity": "0"}},
		Duration: 180 * time.Millisecond,
		Easing:   "ease-out",
	}

	return h.Div(
		h.Div(sliderStyle, css.BindPx("--x", x.Get)),
		anim.Presence(visible.Get, fade, func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
			return h.P(h.T("Animated panel"))
		}),
	)
}
```

### Windowed Virtual List (`virtual.List`)

Render 10,000+ rows smoothly by mounting only the visible viewport plus overscan rows, driven by `web/observers.ObserveResize` and strict-CSP `css.BindPx`:

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

func virtualRows(ctx context.Context, list *rx.KeyedList[int, string]) h.Node {
	return virtual.List(ctx, list, virtual.Options{
		ItemHeight:     44,
		Overscan:       5,
		ViewportHeight: 352,
	}, func(_ context.Context, item rx.Read[string], idx rx.Read[int]) h.Node {
		return h.Div(h.TextInt(idx.Get), h.T(" — "), h.Text(item.Get))
	})
}
```

#### Rows whose height is only known once drawn (`Measure`)

Chat messages, comments, wrapped log lines and cards with pictures have no height until the browser lays them out. Set `Measure`, and `ItemHeight` or `ItemHeightFn` becomes the first guess:

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

func chat(ctx context.Context, messages *rx.KeyedList[int, string]) h.Node {
	ctrl := virtual.NewScrollController()
	list := virtual.List(ctx, messages, virtual.Options{
		Measure:    true,
		StickToEnd: true,
		ItemHeight: 72, // the first guess
		Height:     css.Vh(80),
		Controller: ctrl,
	}, func(_ context.Context, text rx.Read[string], _ rx.Read[int]) h.Node {
		return h.P(h.Text(text.Get))
	})
	ctrl.ScrollToEnd() // open at the latest message
	return list
}
```

- Rows are in normal flow, so a wrong guess never makes two rows overlap. Each row is wrapped in a `div`, and margins inside it count as height.
- The rows the reader sees stay in place when rows above them turn out taller or shorter, when the width changes, and when items are added, removed or moved. The correction is made before the browser paints.
- A row keeps its first guess until it is measured, and its last height after it leaves the window.
- `StickToEnd` stays at the end while content is added or grows there, and stops when the reader scrolls up. A list that is empty or fits its container is at its end. A longer one starts at the top, so call `Controller.ScrollToEnd()` to open it at the end.
- `Controller.ScrollToIndex` keeps its row at the top while the rows around it are measured.
- The row with the focus stays drawn when it is scrolled out of view, and so do drawn rows with selected text.
- The server renders the first rows with the guessed heights. Hydration keeps them, and keeps the place of a reader who scrolled before the client ran.
- Static content of your own above the rows belongs outside the container: the list takes scroll offset 0 as the top of row 0.

`web/observers.ObserveResizeGroup` is the observer behind it: it watches many elements with one `ResizeObserver` and reports all changes of a frame together.

See [examples/07-animations-flip-virtual/ui.go](../examples/07-animations-flip-virtual/ui.go) for a complete showcase of `SpringSignal`, `Presence`, `ForFLIP`, and a 10,000-row `virtual.List`.

---

## Internationalization (`i18n`) & Feature Flags (`flags`)

### Reactive CLDR `i18n` with RTL Support

`intl.DateTimeOptions` also takes the `Year`, `Month`, `Day` and `Weekday` component fields of `Intl.DateTimeFormat`, for formats no date style produces. When one is set, `DateStyle`, `TimeStyle` and `HourCycle` are ignored. Name a locale and a `TimeZone` so server and client print the same text; native builds carry component layouts for `en`, `en-GB`, `es`, `es-MX`, `ar`, `ar-EG`, `de`, `fr`, `it`, `nl`, `pl`, `pt`, `ja`, `ko` and `zh`.

```go
t := time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC)
intl.FormatDateTime("es", t, intl.DateTimeOptions{Month: intl.FieldShort, TimeZone: "UTC"})                          // jun
intl.FormatDateTime("en", t, intl.DateTimeOptions{Month: intl.FieldShort, Day: intl.FieldNumeric, TimeZone: "UTC"}) // Jun 15
intl.FormatDateTime("es", t, intl.DateTimeOptions{Month: intl.FieldLong, Year: intl.FieldNumeric, TimeZone: "UTC"}) // junio de 2026
```

Package `i18n` pairs SSR locale negotiation (URL prefix, cookie, `Accept-Language` quality weights) with reactive per-request/per-app getters (`i18n.Locale(ctx)`, `i18n.SetLocale`, `i18n.BindDir`), `{name}` interpolation, CLDR plural forms (`i18n.Plural` / `i18n.BindPlural`), and `web/intl` formatting (`BindNumber`, `BindCurrency`, `BindDateTime`, `BindRelativeTime`):

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func newLocalizedApp() *app.App {
	bundle := i18n.NewBundle("en")
	bundle.AddMessages("en", map[string]string{"welcome": "Welcome, {name}"})
	bundle.AddMessages("ar", map[string]string{"welcome": "مرحبا، {name}"})
	bundle.AddPlurals("en", map[string]i18n.PluralForms{
		"items": {One: "{count} item", Other: "{count} items"},
	})

	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		count := rx.New(3.0)
		return h.Main(
			h.BindAttr("dir", i18n.BindDir(ctx)),
			h.H1(h.Text(i18n.BindT(ctx, "welcome", i18n.Str("name", "Gopher")))),
			h.P(h.Text(i18n.BindPlural(ctx, "items", count.Get))),
			h.Button(h.Type("button"), h.Click(func() { i18n.SetLocale(ctx, "ar") }), h.T("Arabic (RTL)")),
		)
	})

	return app.New(mux, app.WithI18n(i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "ar"},
		CookieName:    "fw_locale",
		Bundle:        bundle,
	}))
}
```

**Locale from the URL only.** A site that serves each language at its own path (`/` and `/es/encores`) sets `NoAcceptLanguage: true` (and `NoCookie: true` if it never uses the cookie). Negotiation then ignores the browser's `Accept-Language` header and the cookie, so an unprefixed route gets `DefaultLocale` and `<html lang>` cannot disagree with the content. Outer middleware that binds a locale on the request context with `i18n.WithLocale` also sets the route's `lang` and `dir`, because the SSR document follows `i18n.BoundLocale(r.Context())` before any header negotiation. Build links with `i18n.Path(ctx, "/encores")`, which returns `/es/encores` in Spanish and `/encores` in the default locale; `i18n.WithDefaultLocale(ctx, def)` changes which locale stays unprefixed when it is not `en`.

Audit missing translations across locales at test or CI time using `bundle.MissingKeys(locale)` or the MCP tool `fw_i18n_audit`. See [examples/04-i18n-rtl-dashboard/ui.go](../examples/04-i18n-rtl-dashboard/ui.go).

**Several plural sources.** A catalog has one `Plurals` map, so a library's plural forms and the application's are combined with `i18n.MergePlurals(kit.Plurals(l), appPlurals)`. When a key appears in more than one source, the later source wins and its whole `PluralForms` replaces the earlier one; categories are not merged across sources. Nil sources are skipped, and the result never shares storage with the inputs.

**Plurals as flat messages.** When no plural table holds a key, `i18n.Plural` looks for the CLDR-suffixed message keys `key.<category>` and then `key.other`, so `"commits.one"` and `"commits.other"` work without a `PluralForms` entry. Plural tables are checked first. Within a locale the category is tried before `other`, and the fallback chain moves to a parent locale or the default locale only after the current locale has no match.

### Context-Scoped Feature Flags (`flags`)

Wire a `flags.Provider` (such as `flags.NewStatic(bools, variants)`) into `app.WithFlags(provider)` and read flags deterministically without global state:

- `flags.Enabled(ctx, "new_checkout")`
- `flags.Variant(ctx, "pricing_tier")`
- `flags.Snapshot(ctx)`
- `flags.DeterministicBucket(userID, "beta_rollout")` (stable FNV-1a bucket `0..99`)

---

**Previous:** [&larr; 05 — RPC, gRPC-WS &amp; Multi-Core Parallelism](05-rpc-grpcws-parallel.md) &middot; **Next:** [07 — CLI, MCP, Testing &amp; Security &rarr;](07-cli-mcp-testing-security.md)
