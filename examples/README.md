# Runnable Examples

Every example server (`examples/01-*` through `examples/14-*`) builds and serves its own `js/wasm` client bundle automatically through [examples/internal/assets](internal/assets/assets.go), wiring `app.WithAssets(...)`, a Strict-CSP loader (`loader.<hash>.js` with `window.__FW_LOADER__` Web Worker support), SHA-384 SRI hashes, `wasm_exec.<hash>.js`, and `fw-manifest.json` into each example's gitignored `dist/` directory.

## Why `examples/internal/assets` Instead of `fw.json` + `//go:embed all:dist`

Two repository constraints prevent in-repo examples from using the standalone `fw new` scaffold directly:

1. `cmd/fw/internal/devserver/upstream.go` gates both client Wasm compilation and upstream server startup on a local `go.mod` in `projectDir`, which packages inside the root module do not have.
2. The root `.gitignore` ignores `dist/`, so `//go:embed all:dist` would fail `go test ./examples/...` on a fresh checkout.

Using `examples/internal/assets` keeps zero extra `go.mod` files, zero committed binaries, and a single command to build and run any example.

## Run Any Example

From the repository root:

```powershell
go run ./examples/01-counter/server
```

Replace `01-counter` with any example directory (`01-counter` through `14-islands-auto-derived`). On the first run (or after editing the example's Go source files), the server compiles `./examples/<dir>/client` for `GOOS=js GOARCH=wasm` into `./examples/<dir>/dist/` and starts serving on `http://localhost:8080` (`:8089` for `09-enterprise-1k-grid`).

Examples also work from inside their directory:

```powershell
cd examples/01-counter
go run ./server
```

### Environment Variables

| Variable | Effect |
| --- | --- |
| `ADDR` | Override HTTP listen address (e.g. `127.0.0.1:9000`). Falls back to `PORT` and then the example default. |
| `PORT` | Override listen port when `ADDR` is unset (e.g. `9000` -> `:9000`). |
| `FW_REBUILD=1` | Force rebuilding `dist/` even if it appears newer than the example's `.go` files (useful after editing framework packages). |
| `FW_ASSETS_DIR` | Serve prebuilt assets from the given directory without invoking `go build`. |
| `ASSETS_DIR` | Example 11 (`11-fullstack-crud-app`) override used by its Dockerfile; skips auto-building when set. |

## Headless Chromium Smoke Test

`examples/smoke.mjs` uses zero-dependency Node.js + Chrome DevTools Protocol (`WebSocket`) to launch every example (01–14), verify the `Content-Security-Policy` header, confirm the `.wasm` client returns HTTP 200 (`application/wasm`) and hydrates, check for zero console errors and zero `securitypolicyviolation` events, and execute one real DOM interaction per example:

```powershell
node examples/smoke.mjs          # run all 14 examples
node examples/smoke.mjs 01 14    # run selected examples by prefix
```

Set `FW_CHROME_BIN` if Chromium/Chrome/Edge is installed in a non-standard location.

## Tests & Wasm Build Check

```powershell
go test -count=1 ./examples/...
$env:GOOS='js'; $env:GOARCH='wasm'; go build ./examples/...
Remove-Item Env:GOOS, Env:GOARCH
```
