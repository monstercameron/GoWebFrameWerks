# Example 14: Islands, `ModeAuto`, `rx.NewDerivedList`, `rx.Transition`, `h.Static`, and `virtual.List`

A 2,000-item product catalogue that exercises the v1.3 feature set together:

- **Derived list (`rx.NewDerivedList`)**: one derived view over a 2,000-item `rx.KeyedList` using `Filter`, `Compare`, and `Deps`.
- **Transitions (`rx.Transition` + `rx.IsPending`)**: search input updates `InputQuery` urgently and commits `Query` inside `rx.Transition`, showing an `Updating...` badge while pending.
- **Virtualization (`virtual.List`)**: windows the derived list instead of rendering all 2,000 rows in SSR or the DOM.
- **Static skipping (`h.Static`)**: header and footer carry `data-fw-static="1"` so client hydration skips them in O(1).
- **Auto mode (`app.ModeAuto`)**: wraps the catalogue in `data-fw-mode="auto"`, emits `<script src="/_fw/auto_bridge.js" nonce="..." defer="defer">`, and backs `POST /_fw/auto` with a real server handler that re-renders the filtered/sorted catalogue markup (`catalog.RenderCatalogue`).
- **Partial island (`//fw:island name=cart-counter`)**: `CartCounterIsland` is registered in `app.NewIslandRegistry()` and mounted with `app.MountIslands`.

## Build and Run

1. Build the client Wasm bundle (`dist/app.<hash>.wasm`, `dist/wasm_exec.<hash>.js`, `dist/loader.<hash>.js`, and `dist/fw-manifest.json` — gitignored via `dist/`):

   ```powershell
   # From the repository root:
   Push-Location cmd\fw
   go build -o (Join-Path $env:TEMP 'fw.exe') .
   Pop-Location
   Push-Location examples\14-islands-auto-derived
   & (Join-Path $env:TEMP 'fw.exe') build
   Pop-Location
   ```

   ```bash
   # Linux/macOS equivalent:
   (cd cmd/fw && go build -o /tmp/fw .)
   (cd examples/14-islands-auto-derived && /tmp/fw build)
   ```

2. Run the SSR + Auto + asset server (automatically discovers `dist/fw-manifest.json`, or pass `ASSETS_DIR`):

   ```powershell
   go run ./examples/14-islands-auto-derived/server
   ```

   Open `http://localhost:8080`.

   > Note: Because the root `.gitignore` ignores `dist/`, `server/main.go` serves assets via `os.DirFS(assetsDir)` (matching `examples/11-fullstack-crud-app/server/main.go`) instead of `//go:embed all:dist` so fresh checkouts without built artifacts still compile and pass `go test`.

## What You Should See

- **Before Wasm finishes loading (SSR + Auto bridge):**
  - The static header/footer and the first windowed page of the 2,000-item catalogue render immediately from SSR (`2000 items`).
  - The page includes `<link rel="preload" as="fetch" href="/_fw/assets/app.<hash>.wasm">`, `wasm_exec.<hash>.js`, `loader.<hash>.js`, and the CSP-nonced `/_fw/auto_bridge.js`.
  - Submitting **Apply** or clicking **Reset** intercepts via `AutoBridgeScript`, posts `{component: "catalogue", action: "filter"|"reset", formData: {q, sort}}` to `POST /_fw/auto`, and swaps in the server-rendered catalogue fragment matching that query and sort.
- **After Wasm boots and hydrates:**
  - Typing in **Search** updates the input immediately while filtering/sorting through `rx.Transition` and flashing `Updating...` (`rx.IsPending`) when pending.
  - Changing **Sort** updates the derived list order immediately (see TODO in `catalog.go`).
  - The `cart-counter` island mounts from `app.NewIslandRegistry()` via `app.MountIslands` with working `+`, `-`, and `Reset` buttons.

## Known issues at this commit

Assets, loader scripts, and the CSP-nonced Auto bridge are served and unit tests pass, but in Chromium at `8213fec` the page is not yet interactive because of four upstream framework bugs being fixed on separate branches:

1. The Auto bridge hijacks any click inside `<form data-fw-action>`, so the search box cannot be focused.
2. `window.__FW_WASM_READY__` is never set after Wasm boots.
3. The `cart-counter` island never mounts.
4. A CSP inline-style violation from `css.BindPx` in the client mount path leaves the virtual list at height `0`.

## Current Framework Workarounds

- `catalog.go` keeps `SetSort` synchronous (`TODO(rx)`) until `fix/transition-lost-update` stops `rx.Transition` from dropping an earlier queued transition in the same scope.
- `ui.go` wraps the island SSR placeholder in `h.Static` (`TODO(island)`) until `fix/auto-handoff-island-hydration` skips `data-fw-island` boundaries during `app.Mount` hydration and sets `window.__FW_WASM_READY__` for automatic `ModeAuto` handoff.

## Verify

```powershell
go test -v -count=1 ./examples/14-islands-auto-derived/...
go vet ./examples/14-islands-auto-derived/...
$env:GOOS='js'; $env:GOARCH='wasm'; go vet ./examples/14-islands-auto-derived/...; go build ./examples/14-islands-auto-derived/...
```
