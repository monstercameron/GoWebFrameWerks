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
   - **Default `wasm-opt -Oz` + Brotli `.wasm.br` pipeline (`PERF-20`):** `fw.json` defaults to `"build": { "wasmOpt": "auto", "compress": ["br", "gz"] }`. In release builds, `fw release` runs Binaryen 2-pass `wasm-opt -Oz --vacuum --dce` + `--strip-debug --strip-producers` automatically whenever `wasm-opt` is on `PATH` and writes precompressed `app.<hash>.wasm.br` (Brotli quality 11) and `app.<hash>.wasm.gz` (Gzip level 9) alongside `wasm_exec.<hash>.js.{br,gz}` and `loader.<hash>.js.{br,gz}`. Set `"wasmOpt": "on"` in `fw.json` for CI/release pipelines so a missing `wasm-opt` fails the build instead of silently shipping an unoptimized `.wasm` binary (and optionally append `"zst"` to `build.compress` when `zstd` is installed).
3. **Verify compressed & raw binary budgets (`fw size`):**
   ```bash
   fw size --wasm dist/app.<hash>.wasm --json
   ```
   Confirm zero accidental heavy stdlib imports (`reflect`, `fmt`, `regexp`, `net/http`) in client `js/wasm` packages.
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
			return map[string]string{"filter": rc.Query("q")}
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

**Previous:** [&larr; 16 — Cookbook](16-cookbook.md) &middot; **Next:** [18 — Troubleshooting &amp; FAQ &rarr;](18-troubleshooting.md) &middot; **Up:** [Documentation Index](README.md)
