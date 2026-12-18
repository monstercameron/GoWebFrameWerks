# Security Policy

## Supported Versions

GoWebFrameWerks is currently in **`0.x` pre-1.0 development** (`v0.1.0`). Security fixes are applied to the latest `0.x` release on the `main` branch.

| Version | Supported |
| ------- | --------- |
| `0.1.x` | Yes       |
| `< 0.1` | No        |

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public GitHub issues.**

Instead, please report them privately via:
- **GitHub Security Advisories:** [https://github.com/monstercameron/GoWebFrameWerks/security/advisories/new](https://github.com/monstercameron/GoWebFrameWerks/security/advisories/new)

Include as much of the following as possible:
- Affected package(s) (e.g., `sanitize`, `h`, `css`, `app`, `rpc`, `rpc/grpcws`, `cmd/fw/internal/mcpserver`)
- Minimal reproduction input or Go test case
- Build target (`js/wasm`, native server, or `fw dev` / `fw mcp`)
- Impact assessment (XSS, CSP bypass, CSRF, SSRF, DoS, path traversal, privilege escalation)

We aim to acknowledge reports within 72 hours and publish a fix or mitigation promptly.

## Security Architecture & Threat Model

GoWebFrameWerks enforces defense-in-depth across four explicit trust boundaries:

1. **HTML, URL, Attribute & CSS Sanitization (`sanitize`, `h`, `css`, `head`, `app`):**
   - `sanitize.HTML` uses an allowlist parser stripping dangerous tags (`script`, `style`, `iframe`, `object`, `embed`, `svg`, `math`, etc.), `on*`/`srcdoc`/`style` attributes, and unsafe URL schemes (`javascript:`, `vbscript:`, `data:`).
   - `h.Elem` and `h.Attr` enforce strict ASCII tag/attribute identifier validation and block raw dangerous tags, `on*`, `srcdoc`, and `style` attributes.
   - `app/dom_escape.go` guards the fast-mount `template.innerHTML` serialization boundary and is continuously fuzzed via `FuzzFastMountSerializeHTML` (alongside `FuzzSanitizeHTML`, `FuzzSanitizeURL`, `FuzzSrcset`, `FuzzSSRRender`, `FuzzRouterVsServeMux`, and `FuzzRPCDecode`).
   - `head.JSONLD` escapes `<`, `>`, `&`, U+2028, and U+2029; SSR boot payloads use `app.EscapeBootJSON`.
2. **Strict Content Security Policy (`app`):**
   - Production apps target `script-src 'self' 'wasm-unsafe-eval'` with zero `eval`, zero `new Function`, and zero inline event handlers.
   - Verified in real Chromium by [bench/e2e/run-e2e.mjs](./bench/e2e/run-e2e.mjs) across all routes, including an explicit negative self-check proving un-nonced inline `<script>` injection is blocked by Chromium's CSP engine.
3. **RPC, gRPC-over-WebSockets & HTTP Transport (`rpc`, `rpc/grpcws`, `app`):**
   - Mutations default to `POST` with `http.CrossOriginProtection` CSRF enforcement, `http.MaxBytesReader` body limits (including compressed-stream zip-bomb protection), and sanitized 5xx errors that never leak internal details.
   - `rpc/grpcws` enforces strict Origin scheme+host+port checks, per-connection stream/queue caps, single-`Close` teardown, and write deadlines.
4. **Local Dev Server & MCP Control Plane (`cmd/fw`):**
   - `fw dev` and `fw mcp` bind **loopback-only** (`127.0.0.1` / `localhost` / `[::1]`) and reject DNS-rebinding `Host`/`Origin` headers.
   - Browser reload tokens and MCP bearer tokens are **separate 256-bit CSPRNG secrets** so browser sessions cannot invoke MCP mutation tools.
   - All MCP filesystem reads/writes are confined to the module root via `os.Root` with symlink-escape checks; mutating tools require an explicit write-lease (`SupportsDryRun` strictly gated per tool), and AST edits verify dual-target compilation via `go vet -overlay` before touching disk.
   - `fw` refuses untrusted `-toolexec` or arbitrary flag injection.
