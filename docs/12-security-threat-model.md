# 12 — Security Threat Model

GoWebFrameWerks is engineered around **defense-in-depth by default**: unsafe HTML, URLs, attributes, CSS injections, cross-origin mutations, open redirects, and zip-bomb payloads are blocked at compile time or at framework trust boundaries without requiring third-party sanitization libraries.

For vulnerability disclosure instructions, see [SECURITY.md](../SECURITY.md). For line-anchored audit checkpoints, see [notes/CRITICAL_PATH_AUDIT.md](../notes/CRITICAL_PATH_AUDIT.md).

---

## 1. Defense-in-Depth Threat Matrix (In Scope)

| Threat Class | Attack Vector | Framework Defenses | Error / Vet Codes & Verification |
| --- | --- | --- | --- |
| **Reflected / Stored / DOM XSS** | Injecting `<script>`, `on*` handlers, `srcdoc`, `javascript:`/`vbscript:`/`data:` URLs, or mXSS via SVG/MathML | Sealed `h.Item` interface prevents raw string injection; `h.Elem`/`h.Attr` enforce ASCII tag/attr grammar and reject `on*`, `srcdoc`, and raw `style`; `sanitize.URL` and `sanitize.Srcset` strip control bytes and block unsafe schemes on `href`/`src`/`action`/`formaction`/`poster`/`cite`/`xlink:href`; `h.RawHTML` requires `sanitize.SafeHTML` from `sanitize.HTML` (strict allowlist dropping `script`, `style`, `iframe`, `svg`, `math`, `template`, etc.); `app/dom_escape.go` guards the fast-mount `template.innerHTML` serialization path; `head.JSONLD` and `app.EscapeBootJSON` escape `<`, `>`, `&`, `U+2028`, and `U+2029`. | `FW-SEC-UNSAFE-URL`, `FW-SEC-UNSAFE-ATTR`, `FW-VET-UNSAFE-URL`; continuous fuzz targets (`FuzzSanitizeHTML`, `FuzzSanitizeURL`, `FuzzSrcset`, `FuzzFastMountSerializeHTML`, `FuzzSSRRender`). |
| **CSS Injection & Style Exfiltration** | Breaking out of `<style>` tags (`</style>`) or injecting `url(https://evil/...)`, `;`, `{`, `}` into custom properties or utility classes | `css` and `css/tw` emit deterministic content-hashed `@layer` stylesheets with zero inline `style="..."` attributes; `css/validate.go` validates custom property names (`^--[a-zA-Z0-9_-]+$`) and rejects NUL, `\`, `;`, `{`, `}`, unbalanced quotes, `</style`, `url(`, `image-set(`, and `expression(`. | `FW-SEC-RAW-CSS-ESCAPE`, `FW-VET-RAW-CSS`. |
| **CSP Bypass & Trusted Types Violations** | Inline script execution, `eval`, `new Function`, un-nonced styles, or raw `innerHTML` under `require-trusted-types-for 'script'` | Production apps target `default-src 'self'; script-src 'self' 'wasm-unsafe-eval' 'nonce-<n>'; style-src 'self' 'nonce-<n>'; worker-src 'self'; object-src 'none'; base-uri 'none'`. On `js/wasm`, `probeTemplateHTML` detects Trusted Types enforcement and automatically falls back to DOM `createElement`/`setAttribute` APIs with zero `innerHTML` writes. | `FW-SEC-CSP-VIOLATION`; verified in real Chromium by [bench/e2e/run-e2e.mjs](../bench/e2e/run-e2e.mjs), including a negative proof that un-nonced inline `<script>` injection is blocked. |
| **CSRF on State-Changing Mutations** | Cross-site forged form or `fetch` POSTs to `/_fw/rpc/*` | `rpc.Action` endpoints require `POST`, enforce Go's `net/http.CrossOriginProtection` (checking `Sec-Fetch-Site` and `Origin` against same-origin or explicit `app.WithTrustedOrigins`), and block `rpc.Action` execution during SSR `GET` renders. Session helpers pair naturally with `HttpOnly`, `SameSite=Lax` (or `Strict`), and `Secure` cookies via `rpc.SetCookie`. | `FW-RPC-CSRF`, `FW-RPC-ACTION-IN-SSR`. |
| **HTTP / RPC / WebSocket DoS** | Oversized request bodies, compressed zip bombs, unbounded ETag cache memory growth, slowloris connections, or gRPC-WS frame floods | `app.NewServer`/`app.ListenAndServe` set bounded `ReadHeaderTimeout` and `IdleTimeout`; `rpc` enforces `http.MaxBytesReader` (`rpc.WithMaxBodyBytes`) and execution timeouts (`rpc.WithTimeout`); `app.WithPayloadHandling` caps both compressed (`DefaultMaxCompressedBytes` 2 MiB) and decompressed (`DefaultMaxDecompressedBytes` 4 MiB) `gzip`/`deflate` streams (`413` on overflow); static asset ETag hashing uses a bounded ring cache (`4,096` entries); `rpc/grpcws` enforces strict Origin scheme+host+port validation, per-connection concurrent stream caps (`WithMaxConcurrentStreams`), max message byte limits (`WithServerMaxMessageBytes`), bounded queues, and write deadlines. | `FW-RPC-TOO-LARGE`, `FW-RPC-TIMEOUT`, `FW-RPC-BAD-REQUEST`, `FW-RPC-INTERNAL`; `FuzzRPCDecode`. |
| **Open Redirect & Cross-Origin Binary Hijack** | Attacker-controlled `?next=https://evil.com` or `//evil.com` redirect parameters on auth guards or lazy route splits | `router.SafeLocalRedirect(target, fallback, status)` guarantees redirects stay on same-origin local paths and enforces a max redirect depth of 8. `router.ValidateLazyBinaryURL` (used by `router.LazyBinary` and `router.PrefetchBinary`) allows only same-origin relative paths (`/`, `./`, `../`) and rejects schemes, protocol-relative `//host`, backslashes, spaces, and control characters. | `FW-ROUTER-REDIRECT-LOOP`, `FW-SEC-UNSAFE-URL`. |
| **Malicious Third-Party JS Widget Loading** | Loading arbitrary script URLs or evaluating inline script strings when integrating charts/maps/editors | `web/interop.ValidateScriptPolicy` and `web/interop.LoadScript` allow same-origin relative paths by default, permit external `https://` URLs **only** when their normalized origin matches `ScriptPolicy.AllowedOrigins` (rejecting `http:`, `javascript:`, `data:`, `blob:`, wildcards, and `//host`), support SRI `Integrity` hashes and CSP `Nonce`s, and never evaluate inline script bodies. `web/interop.Widget` also blocks dangerous host tags (`script`, `style`, `iframe`, `object`, `embed`, etc.). | `FW-SEC-CSP-VIOLATION`, `FW-SEC-UNSAFE-URL`, `FW-SEC-UNSAFE-ATTR`. |
| **Local Dev Server & MCP Control-Plane Compromise** | DNS rebinding, cross-origin browser pages calling MCP tools, path traversal, or unverified AI edits | `fw dev` and `fw mcp` bind **loopback-only** (`127.0.0.1`, `localhost`, `[::1]`) and reject DNS-rebinding `Host` headers and cross-origin `Origin` headers with `403`. Browser reload tokens and MCP bearer tokens are **separate 256-bit CSPRNG secrets** (split-token isolation). Mutating MCP tools require an exclusive **write-lease** (`fw_lease_acquire`). All file reads and writes are confined to the module root via Go's `os.Root` with symlink-escape checks, and AST edits verify dual-target compilation (`go vet -overlay`) before touching disk. | `FW-MCP-AMBIGUOUS-TARGET`, `FW-MCP-AST-VERIFY`. |

---

## 2. Hardening Examples

### Strict-CSP External Widget Script Allowlist (`web/interop`)

```go
package secguide

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func VerifiedChartHost(ctx context.Context) h.Node {
	return interop.Widget[[]float64](ctx, interop.WidgetConfig[[]float64]{
		Name: "telemetry-chart",
		Script: &interop.ScriptPolicy{
			Src:       "/assets/vendor-chart.min.js",
			Integrity: "sha384-replace-with-real-sri-hash",
		},
		Mount: func(_ context.Context, _ *h.ElRef, _ []float64) (any, error) {
			return struct{}{}, nil
		},
	})
}
```

### Safe Redirects & Hardened HTTP Server Wiring

```go
package secguide

import (
	"net/http"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func GuardedRoute(nextParam string) router.GuardResult {
	// Rejects https://evil.com, //evil.com, and javascript: and falls back to "/".
	return router.SafeLocalRedirect(nextParam, "/", http.StatusSeeOther)
}

func HardenedHandler(a *app.App) http.Handler {
	return a.Handler(
		app.WithTrustedOrigins("https://app.example.com"),
		app.WithPayloadHandling(),
		app.WithStreamTimeout(5*time.Second),
		app.WithHealthChecks("/healthz", "/readyz"),
	)
}
```

---

## 3. Out-of-Scope Threats & Operator Responsibilities

No web framework can protect against misconfigured infrastructure or flawed application business logic. Operators and application authors remain explicitly responsible for the following boundaries:

| Threat / Boundary | Why It Is Out of Framework Scope | Operator / Application Responsibility |
| --- | --- | --- |
| **TLS Termination & Certificate Lifecycle** | GoWebFrameWerks serves HTTP/1.1, HTTP/2 (`h2`/`h2c`), and optional HTTP/3, but production deployments typically sit behind cloud load balancers, Envoy, Caddy, or Nginx. | Terminate TLS 1.2+/1.3 with valid certificates, enforce HSTS (`Strict-Transport-Security`), and ensure `X-Forwarded-Proto` is stripped/rewritten by trusted proxies only so `Secure` cookies cannot be downgraded. |
| **Edge / Reverse-Proxy Rate Limiting & Volumetric DDoS** | In-process body/stream caps protect Go memory, not network bandwidth or connection exhaustion at L3/L4/L7. | Place a WAF, CDN, or reverse-proxy rate limiter (e.g., per-IP and per-account token buckets on `/_fw/rpc/auth.login` and public endpoints) in front of the Go server. |
| **Authentication & Authorization Business Logic** | `rpc.WithMiddleware` and `router.WithGuard` provide execution hooks, not your domain's RBAC/ABAC rules or credential storage. | Verify session identity and per-resource ownership inside server-side RPC middleware and handlers (never trust client-supplied user IDs or roles); hash passwords with `auth.HashPassword` (Argon2id, native builds) or another vetted hash, and inject a persistent `SESSION_SECRET` from a secret manager. |
| **SQL / NoSQL / Shell Command Injection** | GoWebFrameWerks has zero database drivers in its core module. | Always use parameterized SQL queries (`db.QueryContext(ctx, "SELECT ... WHERE id = $1", id)`), validate file paths with `os.Root`, and never pass user input to shell interpreters. |
| **Explicitly Audited Escape Hatches** | Escape hatches exist for rare, pre-audited integrations and intentionally bypass default sanitization. | Avoid `h.RawHTML(sanitize.TrustedHTML(...))`, `h.UnsafeURL`, `css.RawDecl`, and `css.UnsafeExternalClass` whenever possible; review every `fw vet` warning (`FW-VET-UNSAFE-URL`, `FW-VET-RAW-CSS`) in code review before merging. |
| **Compromised Third-Party Scripts & Supply Chain** | Once a browser loads a third-party script you allowlisted via `web/interop.ScriptPolicy` or `<script src>`, that script shares the page's JS execution origin. | Self-host vendored JS libraries under `'self'`, pin immutable hashes with Subresource Integrity (`ScriptPolicy.Integrity`), audit upstream packages, and run `govulncheck` on server modules. |
| **Client-Side Secrets & Tampering** | Everything compiled into `app.wasm` runs in the user's browser and can be inspected or modified in DevTools. | Never embed API keys, HMAC secrets, or private algorithms inside `js/wasm` code; keep all secrets strictly in `//go:build !js || !wasm` server packages. |

---

**Previous:** [&larr; 11 — Coming from React 19 or SolidJS](11-coming-from-react-solid.md) &middot; **Next:** [13 — Performance &amp; Scaling Playbook &rarr;](13-performance-and-scaling-playbook.md) &middot; **Up:** [Documentation Index](README.md)
