# 17 — Production Deployment Guide

This guide covers building, optimizing, serving, splitting, and sizing GoWebFrameWerks applications in production — both with the integrated Go SSR server (`app.Handler`) and with static/CDN edge hosts (`fw export`).

---

## 1. Production Build Checklist

Run these steps in CI before shipping any release:

1. **Run the verification gate (`fw check`):**
   ```bash
   fw check
   ```
   Executes `fw vet`, `fw doclint`, unit tests, and bundle size gates.
2. **Compile production Wasm (`fw release` or `go build`):**
   ```bash
   # Recommended: builds production .wasm, runs 2-pass wasm-opt -Oz (when wasm-opt
   # is in PATH), generates post-opt symbol map (.sym.json), precompresses .br (q11)
   # and .gz (L9) by default (plus optional .zst), and builds the server binary.
   fw release --out dist

   # Equivalent manual Wasm compilation flags:
   GOOS=js GOARCH=wasm GOEXPERIMENT=nojsonv2 go build -tags production -trimpath -ldflags="-s -w" -o dist/app.wasm ./client
   ```
   - **Output directories:** `fw release` and `fw build` write `app.outDir` (default `dist/`), which the server embeds. `fw dev` and `fw build --profile dev` write `.fw/dev/` instead, so a dev rebuild never replaces the release manifest. Each release prints how many files and bytes the server binary embeds and warns about every file in `dist/` that `fw-manifest.json` does not reference. Stale hashed bundles are pruned on each build; the current and the previous build are kept, and symlinks are never followed or removed.
   - **Picture variants (`images`):** `fw.json` `"images": {"widths": [640, 1280], "formats": ["avif", "webp"], "quality": {"avif": 50}, "dir": "img", "manifest": "ui/fw-images.json"}` makes `fw build` write the variants under `<outDir>/images/`, plus `<outDir>/fw-images.json`. Widths are CSS pixels, and pictures are never upscaled. Each picture also gets a full-size jpeg (png when it has alpha), so the fallback always exists. `avif` needs `avifenc` and `webp` needs `cwebp` on `PATH`; a missing encoder fails the build with `FW-IMAGE-ENCODER`. A bad source (a symlink, an undecodable file, or more than `maxPixels` pixels) fails with `FW-IMAGE-SOURCE`. Outputs are named by a hash of their bytes and are cached in `.fw/images-cache`. Nothing changes when the section is absent. Serve `<outDir>/images` at the site root, next to the Wasm bundle. The manifest copy in `ui/` is for `//go:embed`, so the app can pass it to `h.ImageFallback` on the server and in the Wasm client. EXIF orientation is honoured for jpeg sources only; PNG and WebP metadata is ignored, and WebP sources are not converted (a warning says so).
   - **Default `wasm-opt -Oz` + Brotli `.wasm.br` pipeline (`PERF-20`):** `fw.json` defaults to `"build": { "wasmOpt": "auto", "compress": ["br", "gz"] }`. In release builds, `fw release` runs Binaryen 2-pass `wasm-opt -Oz --vacuum --dce` + `--strip-debug --strip-producers` automatically whenever `wasm-opt` is on `PATH` and writes precompressed `app.<hash>.wasm.br` (Brotli quality 11) and `app.<hash>.wasm.gz` (Gzip level 9) alongside `wasm_exec.<hash>.js.{br,gz}` and `loader.<hash>.js.{br,gz}`. Set `"wasmOpt": "on"` in `fw.json` for CI/release pipelines so a missing `wasm-opt` fails the build instead of silently shipping an unoptimized `.wasm` binary (and optionally append `"zst"` to `build.compress` when `zstd` is installed).
3. **Verify compressed & raw binary budgets (`fw size`):**
   ```bash
   fw size --wasm dist/app.<hash>.wasm --json
   ```
   Confirm zero accidental heavy stdlib imports (`reflect`, `fmt`, `regexp`, `net/http`) in client `js/wasm` packages.

   **Build the server with `-tags=production`.** A plain `go build` (as many Dockerfiles run it) keeps the development checks on, so every render logs warnings such as the widgets dev warning for a full-URL `kit.Link`. `app.ListenAndServe` logs `development checks are enabled in this server build` at startup when the tag is missing:
   ```bash
   go build -tags=production -trimpath -o bin/server ./cmd/server
   ```
4. **Verify reproducible builds (`fw reprobuild`) and retain symbol maps:**
   Store `dist/app.<hash>.sym.json` (or an unstripped `.wasm`) in your CI artifact store for `fw symbolicate` — **never** deploy `.sym.json` files to public static web roots.
5. **Tune Wasm GC via `go.env` (zero `.wasm` bytes):**
   Set `go.env = { GOGC: "80", GOMEMLIMIT: "48MiB" }` in your host loader script to bound linear-memory expansion without importing `runtime/debug` (which pulls `fmt` and `reflect` into client `.wasm`).

---

## 2. Host-by-Host Configuration

Every host serving GoWebFrameWerks assets must satisfy four HTTP invariants:

1. **Exact Wasm MIME type:** `.wasm` files **must** be served with `Content-Type: application/wasm` so `WebAssembly.instantiateStreaming` succeeds.
2. **Immutable caching on hashed assets:** Content-hashed `/_fw/assets/*` files (`app.<hash>.wasm`, `wasm_exec.<hash>.js`, `loader.<hash>.js`) use `Cache-Control: public, max-age=31536000, immutable` and `Vary: Accept-Encoding`; HTML shell routes use `no-cache` or short TTLs.
3. **Strict CSP:** Allow `'wasm-unsafe-eval'` (no `'unsafe-eval'`), script/style nonces (or `'self'` for static shells), `worker-src 'self'`, `object-src 'none'`, `base-uri 'none'`, and `frame-ancestors 'none'`.
4. **Optional Cross-Origin Isolation (`COOP`/`COEP`) for `parallel.SharedRing`:** `SharedArrayBuffer` requires `Cross-Origin-Opener-Policy: same-origin` and `Cross-Origin-Embedder-Policy: require-corp` (or `credentialless`).

> **Graceful Degradation on Static Hosts Without `COOP`/`COEP`:** Standard same-binary `parallel.Pool` Web Workers and zero-copy Transferable `parallel.Bytes` require **zero** `COOP`/`COEP` headers and work out of the box on GitHub Pages, Cloudflare Pages, Netlify, and Vercel. Only `parallel.SharedRing` requires cross-origin isolation — when unavailable, `parallel.NewSharedRing` cleanly returns `FW-PARALLEL-COI-REQUIRED` so your app can fall back to `parallel.Bytes` messaging without crashing.

### Go SSR + HTTP/2+3 Server (`app.Handler`)

`app.Handler` automatically applies Strict CSP with per-request nonces, `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`, precompressed `.zst`/`.br`/`.gz` asset negotiation (priority: `zstd` &rarr; `br` &rarr; `gzip` &rarr; identity), immutable asset caching, and optional `COOP`/`COEP`. With `fw release`'s default `["br", "gz"]` sidecars, modern browsers automatically receive precompressed `app.<hash>.wasm.br` (`Content-Encoding: br`, `Content-Type: application/wasm`, `Vary: Accept-Encoding`, per-encoding `ETag`) with zero per-request CPU compression overhead — minimizing mobile cold-start transfer size (`PERF-20`):

```bash
# Verify Brotli .wasm.br delivery in staging/production:
curl -sI -H 'Accept-Encoding: br, gzip' https://app.example.com/_fw/assets/app.<hash>.wasm
# Expect: Content-Type: application/wasm, Content-Encoding: br, Vary: Accept-Encoding
```

```go
package deployguide

import (
	"context"
	"io/fs"
	"log"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
)

func ServeProduction(ctx context.Context, a *app.App, distFS fs.FS) {
	handler := a.Handler(
		app.WithAssets(distFS),
		app.WithSSRMode(app.SSRStream),
		app.WithPreWasmStreamSwap(),
		app.WithHealthChecks("/healthz", "/readyz"),
		app.WithCrossOriginIsolation(app.COEPRequireCorp), // enables parallel.SharedRing
		app.WithTrustedOrigins("https://app.example.com"),
		app.WithPayloadHandling(),
		app.WithHTTP3AltSvc(443, 24*time.Hour),
	)
	if err := app.ListenAndServeContext(ctx, ":8080", handler, app.WithHTTP2()); err != nil {
		log.Fatal(err)
	}
}
```

### Previewing a dropped or pasted image

`h.Image` and `h.Src` reject `blob:` and `data:` strings, and that does not change. To show an image the user dropped or pasted, turn the file into a sealed `h.PreviewURL` and render it with `h.ImagePreview`:

<!-- docsnippets:skip fragment: file is a signal declared by the application -->

```go
h.OnDrop(func(ev h.Event) { file.Set(&ev.Files()[0]) }, h.Prevent())
// in a scope that owns the preview (an h.If branch, a component):
h.ImagePreview(file.Peek().PreviewURL(ctx), "Your photo")
```

The URL is made once with `URL.createObjectURL` and revoked when the `rx.Owner` of `ctx` is disposed. On native targets, and without an owner, it is the zero value and no `src` is rendered. A page with the framework's default Content-Security-Policy blocks the image, because that policy has no `img-src`. Add `app.WithImagePreviews()` to `a.Handler(...)`, which appends `img-src 'self' blob:`. If your server or proxy writes its own policy, add the same `img-src 'self' blob:` directive there.

### Showing a file the app holds as bytes

An app that keeps files itself, for example encrypted in IndexedDB, has `[]byte` and no browser file. `device.PreviewBytes` makes the same sealed preview from bytes, and `device.OpenBlob` shows a picture or a PDF in a new tab:

<!-- docsnippets:skip fragment: loadBill and message are declared by the application -->

```go
h.OnClick(func(h.Event) {
	app.Go(ctx, func(ctx context.Context) {
		data, err := loadBill(ctx) // read from storage after the press
		if err == nil {
			err = device.OpenBlob(ctx, "bill.pdf", "application/pdf", data)
		}
		if errors.Is(err, device.ErrBlocked) {
			message.Set("The browser blocked the new tab. Press the button again.")
		}
	})
})
```

- **Types.** A blob URL has the app's own origin, so both functions take only types that browsers draw and never run: `image/png`, `image/jpeg`, `image/gif`, `image/webp` and `image/avif`, and `application/pdf` for `OpenBlob`. The type must match exactly, without parameters, capitals or spaces, and the first bytes must belong to it. For anything else `OpenBlob` returns `device.ErrUnsupportedType` and `PreviewBytes` returns the zero value, which `IsZero` reports.
- **Memory files.** `device.NewMemoryFile(name, type, data).PreviewURL(ctx)` follows the rules of `PreviewBytes`.
- **Timing.** Browsers allow a new tab for a few seconds after a press, and the limit differs between browsers. After that `OpenBlob` returns `device.ErrBlocked`, so let the person press again.
- **Policy.** `PreviewBytes` needs `app.WithImagePreviews()`, like every preview. `OpenBlob` works with the default policy.
- **Lifetime.** The new tab has no `window.opener`. Its URL stays valid until the tab is closed or the app's page goes away. A browser without a PDF viewer downloads the PDF instead.

### Static & Edge Hosts (`fw export --target <host>`)

Generate ready-to-deploy static bundles and host config files with `fw export`:

```bash
fw export --target cloudflare --precompressed-edge --out dist-static
```

#### Nginx

```nginx
server {
  listen 443 ssl http2;
  root /var/www/app;

  add_header Content-Security-Policy "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'" always;
  add_header X-Content-Type-Options "nosniff" always;
  # Optional for parallel.SharedRing:
  add_header Cross-Origin-Opener-Policy "same-origin" always;
  add_header Cross-Origin-Embedder-Policy "require-corp" always;

  location /_fw/assets/ {
    types { application/wasm wasm; application/javascript js; text/css css; }
    brotli_static on;
    gzip_static on;
    add_header Cache-Control "public, max-age=31536000, immutable";
    add_header Vary "Accept-Encoding";
    add_header Cross-Origin-Resource-Policy "same-origin";
  }

  location / {
    try_files $uri $uri/ /index.html;
  }
}
```

#### Caddy

```caddyfile
app.example.com {
  root * /var/www/app
  file_server {
    precompressed br gzip
  }
  header {
    Content-Security-Policy "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
    X-Content-Type-Options "nosniff"
    # Optional for parallel.SharedRing:
    Cross-Origin-Opener-Policy "same-origin"
    Cross-Origin-Embedder-Policy "require-corp"
  }
  @assets path /_fw/assets/*
  header @assets Cache-Control "public, max-age=31536000, immutable"
  header @assets Vary "Accept-Encoding"
}
```

#### Cloudflare Pages & Netlify (`_headers`)

`fw export --target cloudflare` (and `--target netlify`) emits `_headers` (never set `Content-Encoding` on raw `.wasm`; use `--precompressed-edge` on Cloudflare Pages Functions to serve `.wasm.br` safely):

```text
/*
  Content-Security-Policy: default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'
  X-Content-Type-Options: nosniff
  Cross-Origin-Opener-Policy: same-origin
  Cross-Origin-Embedder-Policy: require-corp

/_fw/assets/*.wasm
  Content-Type: application/wasm
  Cache-Control: public, max-age=31536000, immutable

/_fw/assets/*.js
  Content-Type: application/javascript; charset=utf-8
  Cache-Control: public, max-age=31536000, immutable
```

#### Vercel (`vercel.json`)

```json
{
  "headers": [
    {
      "source": "/(.*)",
      "headers": [
        { "key": "Content-Security-Policy", "value": "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'" },
        { "key": "Cross-Origin-Opener-Policy", "value": "same-origin" },
        { "key": "Cross-Origin-Embedder-Policy", "value": "require-corp" }
      ]
    },
    {
      "source": "/_fw/assets/(.*)\\.wasm",
      "headers": [
        { "key": "Content-Type", "value": "application/wasm" },
        { "key": "Cache-Control", "value": "public, max-age=31536000, immutable" }
      ]
    }
  ],
  "rewrites": [{ "source": "/(.*)", "destination": "/index.html" }]
}
```

#### Public files, cache rules and host config

`fw export` copies the public folder (`app.publicDir`) to the export root. The generated host config for nginx, caddy, cloudflare, netlify and vercel also carries cache rules, and the s3 `upload-plan.json` records the same values:

| Content | `Cache-Control` |
| --- | --- |
| Fingerprinted framework assets under `/_fw/assets/` | `public, max-age=31536000, immutable` |
| Public files (root files one by one, each top-level folder as one rule) | `public, max-age=3600, must-revalidate` |
| `/` and `/index.html` | `no-cache` |

A public path with characters outside `A-Z a-z 0-9 . _ -` gets no rule, and the export warns about it.

A host config file in the public folder (`_headers`, `vercel.json`, `nginx.conf`, `Caddyfile`) is yours: it wins, the framework does not merge into it, skips the file it would have generated for that target and prints a warning. Copy the asset, isolation and cache rules you need into your file. `_redirects` and other files the framework never generates are copied as they are.

Any other generated file (`404.html`, `upload-plan.json`, `functions/_middleware.js`) that shares a path with a public file fails the export with `FW-EXPORT-COLLISION`, naming both paths. Rename or remove the public file.

#### GitHub Pages

Run `fw export --target github-pages --out docs` (or deploy to `gh-pages`). GitHub Pages automatically serves `.wasm` as `application/wasm` and Brotli/Gzip transparently, and `fw export` generates a `404.html` redirect (or pair with `router.WithHashMode()` for deep links). Because GitHub Pages cannot emit custom `COOP`/`COEP` response headers, `parallel.Pool` + `parallel.Bytes` run normally in Web Workers while `parallel.SharedRing` returns `FW-PARALLEL-COI-REQUIRED` cleanly.

---

## 3. Lazy-Binary Route Splitting (`router.LazyBinary`)

Standard Go `js/wasm` links all imported packages into one `.wasm` file. Use `router.LazyBinary` to split heavy, infrequently visited product areas (analytics workbenches, admin portals, CAD/canvas editors) into separate Go `main` `.wasm` binaries:

| Decision Criterion | Keep in Main `app.wasm` | Split with `router.LazyBinary` |
| --- | --- | --- |
| **Visited by most users on landing** | Yes — instant SPA navigation | No — adds a full document load |
| **Heavy exclusive dependencies** (large parsers, complex charts, heavy grid) | No — inflates initial download for everyone | Yes — isolated `.wasm` only downloaded when entered |
| **Memory spike / high-water mark** | Dangerous on mobile tabs | Safe — navigating away frees 100% of the previous Wasm instance's linear memory |

```go
package deployguide

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func WireLazyWorkbench(mux *router.Mux) {
	mux.Handle("/workbench", router.LazyBinary(router.LazyBinaryConfig{
		EntryURL:   "/workbench/",
		WasmURL:    "/workbench/workbench.wasm",
		HandoffKey: "fw:handoff:workbench",
		OnHandoff: func(_ context.Context, rc *router.Context) map[string]string {
			return map[string]string{"filter": rc.PeekQuery("q")}
		},
		Loading: func(_ context.Context, _ *router.Context) h.Node {
			return h.P(h.T("Loading workbench..."))
		},
	}))
}
```

Hover-prefetch the secondary binary with `router.PrefetchBinary("/workbench/workbench.wasm")` and restore handoff state on boot with `router.ConsumeHandoff(ctx, "fw:handoff:workbench")`. See [13 — Performance & Scaling Playbook](13-performance-and-scaling-playbook.md) for full details.

---

## 4. Memory & GC Guidance

1. **Wasm linear memory never shrinks:** `WebAssembly.Memory.grow` is strictly monotonic. Returning objects to Go's GC reuses spans internally without shrinking tab RSS until navigation or worker termination.
2. **Keep large datasets off the UI heap:** Store 10k–1M row datasets inside `parallel` Web Workers (as pointer-free value slices or flat `[]byte` arenas) or IndexedDB (`web/storage/idb`), and ship only the visible viewport window via `parallel.Bytes`.
3. **Terminate heavy one-shot workers:** Use `web/workers.Spawn` for transient heavy tasks (PDF export, codecs) and call `w.Terminate()` immediately on completion to release 100% of worker linear memory.
4. **Watch `HeapObjects` and `LastPauseNs`:** Sample `runtime.ReadMemStats` (zero `fmt`/`reflect` cost) against mobile (`<= 8 MiB` `HeapAlloc`) and desktop (`<= 16 MiB` `HeapAlloc`) budgets.

---

## 5. Rolling Deploys, Canary Rollouts, Safe Rollbacks & Additive-Only IndexedDB

Long-lived admin consoles and internal tools stay open for hours across deploys. GoWebFrameWerks coordinates server and client versions explicitly:

### Rolling & Canary Rollout Sequence

1. **Keep previous hashed assets mounted:** Pass `app.WithPreviousAssets(prevDistFS)` on the new server release so open tabs running build `N-1` can still fetch lazy assets or reload cleanly while replicas roll.
2. **Declare build tolerance:** Configure `app.WithBuildVersion(buildB)` and `app.WithToleratedBuildVersions(buildA)` so RPC calls from build `A` keep succeeding during the grace window while the server attaches `X-FW-Build: buildB` and `X-FW-Reload-Max` headers.
3. **Handle version mismatch on the client (`app.EnableUpdatePrompt`):** Subscribe via `app.EnableUpdatePrompt` (backed by `rpc.OnBuildUpdate`). When the client detects a newer `X-FW-Build` (or receives HTTP `426 Upgrade Required` once an old build ages out), it saves unsaved local draft state via `sessionStorage` (`SaveState` / `RestoreUpdateState`), shows an accessible Strict-CSP **"Update available — Reload"** banner (or fires a cancelable `fw:update-available` event), and restores state after reload.
4. **Tie canary feature flags to build versions:** Gate risky UI flows behind `flags` keys scoped per build/cohort so you can disable a canary feature without rolling binaries immediately.

### Safe Rollback & The Additive-Only IndexedDB Rule

Rolling a server binary back from `vN` to `vN-1` introduces two constraints every team must plan for:

- **Client build tolerance during rollback:** Include `vN` in `vN-1`'s tolerated build list (or trigger a graceful client reload via `X-FW-Build` + `426`) so tabs already on `vN` reload cleanly onto `vN-1` rather than failing silently on RPCs.
- **Additive-only IndexedDB migrations:** Browsers strictly forbid opening an IndexedDB database at a lower schema version than already stored on disk (opening `v1` against a `v2` database fails with `VersionError`). Follow the **Additive-Only Rule**:
  1. Never drop or rename an existing object store or index in the same release that introduces its replacement — wait at least `N+2` releases.
  2. Encode records with `idb.RecordCodec` / `idb.VersionedCodec` so older decoders ignore unknown trailing fields and newer decoders supply safe defaults for missing fields.
  3. Keep schema version bumps additive so rolled-back code can continue reading existing stores safely.

---

## 6. Production Telemetry (`app.WithTelemetry`) & Fatal Crash Beacons

Enable zero-external-dependency observability on your Go server with `app.WithTelemetry`:

- **Prometheus metrics (`/_fw/metrics`):** Exposes `fw_http_requests_total`, `fw_http_request_duration_seconds` histograms, `fw_rpc_calls_total`, `fw_rpc_duration_seconds`, `fw_client_crashes_total`, and `fw_web_vitals_total` in standard Prometheus text exposition format (`Cache-Control: no-store`).
- **OTLP/HTTP JSON traces:** When an endpoint is supplied (`app.WithTelemetry("http://otel-collector:4318")`), batched W3C `resourceSpans` are exported asynchronously over a bounded non-blocking queue without pulling external SDK dependencies into `go.mod`.
- **Client Web Vitals & fatal Wasm crash beacons (`POST /_fw/telemetry`):** SSR emits `<meta name="fw-telemetry" content="/_fw/telemetry">`. Both `web/vitals` measurements and `LoaderJS`'s fatal `go.exit` / Wasm OOM handler send lightweight `navigator.sendBeacon` payloads so silent production crashes and OOMs show up immediately in logs, Prometheus counters, and `WithOnClientCrash` hooks.

---

## 7. Server-Side Sizing, Concurrency & CDN Egress Economics

### Server-Side SSR & Cache Sizing

| Resource | Rule of Thumb | Configuration Lever |
| --- | --- | --- |
| **Per-request SSR memory** | ~1–3 MiB transient peak per concurrent SSR render | Cap concurrent SSR renders at the reverse proxy (the framework has no inflight-limit option; `64–128` per vCPU is a starting point) |
| **SSR / Micro-cache RAM** | `maxEntries * avgHTMLBytes` (e.g. `2,000 * 32 KiB ≈ 64 MiB`) | `app.NewMicroCache(app.MicroCacheConfig{MaxEntries, MaxBodyBytes})` explicit entry & byte caps |
| **Container `GOMEMLIMIT`** | Set to `80%` of container cgroup memory (e.g. `400MiB` on a `512 MiB` container) | Env var `GOMEMLIMIT=400MiB` in `Dockerfile` / `fly.toml` |

### CDN Egress Math for 4–6 MiB Wasm Binaries

On the wire, `fw release` ships Brotli-compressed `.wasm.br` (~1.1–1.5 MiB for typical apps) with `Cache-Control: public, max-age=31536000, immutable`. Returning users pay **0 bytes** for `.wasm` until a new build hash deploys:

| Scale (MAU) | Deploys / Month | Transfer per Cold Fetch (`.wasm.br`) | Monthly Wasm Egress (100% cold per deploy) | Typical CDN Egress Cost (Cloudflare Pages/R2 vs. AWS CloudFront ~$0.085/GB) |
| --- | ---: | ---: | ---: | --- |
| 1,000 MAU | 4 (weekly) | 1.3 MiB | ~5.1 GiB | `$0` (Cloudflare) / `~$0.43` (CloudFront) |
| 10,000 MAU | 4 (weekly) | 1.3 MiB | ~50.8 GiB | `$0` (Cloudflare) / `~$4.32` (CloudFront) |
| 100,000 MAU | 4 (weekly) | 1.3 MiB | ~508 GiB | `$0` (Cloudflare) / `~$43.18` (CloudFront) |

For multi-product suites where only a subset of users visit heavy admin or analytics modules, split those routes with `router.LazyBinary` so casual users never download the heavier binary.

---

## 8. One-Command Deploy (`fw deploy`) & Hardened `FROM scratch` Dockerfiles

- **Hardened `FROM scratch` container (`fw release --docker`):** Emits a two-stage `Dockerfile` running as unprivileged `USER 65534:65534`, copying built `dist/` assets (or embedding via `//go:embed dist/*`), and declaring `HEALTHCHECK CMD ["/server", "--healthcheck"]` (zero shell/`curl` required inside `FROM scratch`).
- **One-command deploy (`fw deploy`):**
  ```bash
  # Inspect generated config and deploy commands without credentials:
  fw deploy --target fly --dry-run
  fw deploy --target cloudflare --dry-run
  fw deploy --target github-pages --dry-run

  # Deploy live (requires flyctl / wrangler / git remote):
  fw deploy --target fly
  fw deploy --target cloudflare --app my-app
  fw deploy --target github-pages --branch gh-pages
  ```

---

**Previous:** [&larr; 16 — Cookbook](16-cookbook.md) &middot; **Next:** [18 — Troubleshooting &amp; FAQ &rarr;](18-troubleshooting.md) &middot; **Up:** [Documentation Index](README.md)
