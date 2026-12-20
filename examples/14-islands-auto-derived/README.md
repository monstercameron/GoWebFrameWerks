# Example 14: Islands, `ModeAuto`, `rx.NewDerivedList`, `rx.Transition`, `h.Static`, and `virtual.List`

A 2,000-item product catalogue that exercises the v1.3 feature set together: <!-- fw:history -->

- **Derived list (`rx.NewDerivedList`)**: one derived view over a 2,000-item `rx.KeyedList` using `Filter`, `Compare`, and `Deps`.
- **Transitions (`rx.Transition` + `rx.TransitionPending`)**: both search (`SetQuery`) and sort (`SetSort`) update through `rx.Transition`, keeping `InputQuery` urgent and showing an `Updating...` badge while pending.
- **Virtualization (`virtual.List`)**: windows the derived list instead of rendering all 2,000 rows in SSR or the DOM.
- **Static skipping (`h.Static`)**: header and footer carry `data-fw-static="1"` so client hydration skips them in O(1).
- **Auto mode (`app.ModeAuto`)**: wraps the catalogue in `data-fw-mode="auto"`, emits `<script src="/_fw/auto_bridge.js" nonce="..." defer="defer">`, and backs `POST /_fw/auto` with a real server handler that re-renders the filtered/sorted catalogue markup (`catalog.RenderCatalogue`).
- **Partial island (`//fw:island name=cart-counter`)**: `CartCounterIsland` is registered in `app.NewIslandRegistry()` and mounted with `app.MountIslands`.

## Build and Run

From the repository root, run the server directly — it auto-builds `./examples/14-islands-auto-derived/client` for `GOOS=js GOARCH=wasm` into its gitignored `dist/` directory via `examples/internal/assets`:

```powershell
go run ./examples/14-islands-auto-derived/server
```

Open `http://localhost:8080`.

Environment variables:

- `ADDR` / `PORT` — override the listen address (default `:8080`).
- `FW_REBUILD=1` — force rebuilding `dist/` after framework changes.
- `FW_ASSETS_DIR` / `ASSETS_DIR` — serve prebuilt assets from a custom directory (for example, output from `fw build` using `fw.json`) without invoking `go build`.

## What You Should See

- **Before Wasm finishes loading (SSR + Auto bridge):**
  - The static header/footer and the first windowed page of the 2,000-item catalogue render immediately from SSR (`2000 items`).
  - The page includes `<link rel="preload" as="fetch" href="/_fw/assets/app.<hash>.wasm">`, `wasm_exec.<hash>.js`, `loader.<hash>.js`, and the CSP-nonced `/_fw/auto_bridge.js`.
  - Submitting **Apply** or clicking **Reset** intercepts via `AutoBridgeScript`, posts `{component: "catalogue", action: "filter"|"reset", formData: {q, sort}}` to `POST /_fw/auto`, and swaps in the server-rendered catalogue fragment matching that query and sort.
- **After Wasm boots and hydrates (`window.__FW_WASM_READY__ === true`):**
  - The virtual list spacer renders at full height (`96000px` for 2,000 rows × `48px`) with zero CSP violations and zero console errors.
  - Typing in **Search** (`Lighting`) filters locally to `250 items` with zero requests to `/_fw/auto`.
  - Changing **Sort** (`price-desc`) updates via `rx.Transition` and reorders the first row (`product-row-1020` → `product-row-1868`).

## Known issues at this commit

None. `node examples/smoke.mjs 14` passes in headless Chromium, and that check is a hard failure.

The `cart-counter` island mounts from the app's `WithOnMount` hook (`mountCartIslands` in `ui.go`). `app.Mount` blocks, so calling `app.MountIslands` after it never ran. The smoke test verifies that `+` and `-` change the count and that `Reset` restores it to `0`.

Previously reported Chromium issues that are now **fixed**:
- Auto bridge click hijacking inside `<form data-fw-action>` (search box now focuses and filters locally).
- `window.__FW_WASM_READY__` not being set after Wasm boot.
- CSP inline-style violation from `css.BindPx` leaving the virtual list at height `0`.
- `rx.Transition` dropping earlier queued transitions (both `SetQuery` and `SetSort` now use `rx.Transition`).
- `h.Static` wrapper workaround around the island placeholder (removed).
- The `cart-counter` island never mounted because `app.MountIslands` ran after the blocking `Mount` call (fixed by mounting from `WithOnMount`).

## Verify

```powershell
node examples/smoke.mjs 14
go test -v -count=1 ./examples/14-islands-auto-derived/...
go vet ./examples/14-islands-auto-derived/...
$env:GOOS='js'; $env:GOARCH='wasm'; go vet ./examples/14-islands-auto-derived/...; go build ./examples/14-islands-auto-derived/...
```
