# GoWebFrameWerks XSS Safety Proof ("XSS-Free By Construction")

This document presents the formal safety argument for GoWebFrameWerks's default-on Cross-Site Scripting (XSS) defenses across server-side rendering (SSR), client-side fast-mount (`template.innerHTML`), incremental DOM updates, CSSOM / `<style>` synthesis, document `<head>` / JSON-LD emission, and `<script id="__fw_boot">` hydration payloads.

---

## 1. Security Model & Claim Statement

**Claim:** Any GoWebFrameWerks application built exclusively with the standard typed APIs (`h.*`, `css.*`, `head.*`, `router.*`, `app.*`, `sanitize.HTML`) and without invoking audited escape hatches is **free of DOM, HTML, attribute, URL, CSS, JSON-LD, and inline-script XSS injection** under both SSR and `js/wasm` execution, even when every dynamic string input is attacker-controlled.

This property is achieved by **four reinforcing defense layers**:

1. **Sealed Go Type System (`internal/view`, `h`, `sanitize`, `css`):** Callers cannot pass raw `string` values to `h.RawHTML` (requires sealed `sanitize.SafeHTML`), cannot pass raw CSS strings as class lists (`h.Class(string)` does not exist), and cannot bypass structured node/attribute builders.
2. **Context-Specific Encoding & Allowlist Validation at Every Sink:** Every HTML text node, HTML attribute, URL/`srcset` attribute, SVG animation attribute, CSS declaration/custom property, `<head>` tag, JSON-LD script block, and `__fw_boot` script payload passes through a sink-specific validator or escaper on **both** SSR and Wasm fast-mount paths.
3. **Strict Content Security Policy (Strict CSP):** Default server headers enforce `script-src 'self' 'nonce-<128bit>' 'wasm-unsafe-eval'; style-src 'self' 'nonce-<128bit>'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'` with zero `eval`, zero `new Function`, and zero un-nonced inline `<script>` or `<style>` tags—verified with a live negative-enforcement probe in [bench/e2e/run-e2e.mjs](../bench/e2e/run-e2e.mjs).
4. **Continuous Multi-Sink Fuzzing & Static Auditing:** Every sink is jointly fuzzed by `TestXSSSinksClosedByConstruction`, `FuzzAllXSSSinks` ([app/xss_sink_fuzz_test.go](../app/xss_sink_fuzz_test.go)), `FuzzFastMountSerializeHTML` ([app/dom_escape_fuzz_test.go](../app/dom_escape_fuzz_test.go)), `FuzzEscapeBootJSON` ([app/ssr_fuzz_test.go](../app/ssr_fuzz_test.go)), `FuzzURL`/`FuzzIsBlockedAttr`/`FuzzHTML`/`FuzzSrcset` ([sanitize/sanitize_fuzz_test.go](../sanitize/sanitize_fuzz_test.go)), and `FuzzRawDeclAndBindProp` ([css/css_fuzz_test.go](../css/css_fuzz_test.go)). Explicit escape hatches are flagged by `fw vet`.

---

## 2. Exhaustive Sink Closure Matrix

Every browser-interpreted output sink in GoWebFrameWerks is accounted for in the table below:

| Sink Category | Entry Points | Threat Vector | Enforcing Mechanism | Proof / Implementation |
| --- | --- | --- | --- | --- |
| **HTML Text Content** | `h.T`, `h.Text`, `h.TextIf`, `h.TextInt`, `h.Int`, `h.Float` | Tag injection (`<script>`, `<img onerror=...>`) | SSR escapes `&`, `<`, `>`; fast-mount `writeFastEscapedText` escapes `&`, `<`, `>`; live Wasm updates write `nodeValue` / `textContent` directly (never `innerHTML`). | [app/dom_escape.go](../app/dom_escape.go), [app/ssr.go](../app/ssr.go), [app/xss_sink_fuzz_test.go](../app/xss_sink_fuzz_test.go) |
| **Element Tag Names** | `h.Elem(tag, ...)` | Dangerous tags (`script`, `style`, `iframe`, `object`, `embed`, `base`, `meta`, `applet`, `frame`, `frameset`) or tag breakout (`div><script>`) | Strict ASCII grammar `^[a-zA-Z][a-zA-Z0-9-]*$` + explicit blocklist (`isValidFastTag` / `isBlockedFastTag`). Panics with `FW-SEC-UNSAFE-ATTR` in dev, drops to safe no-op in `-tags production`. | [h/attrs.go](../h/attrs.go), [app/dom_escape.go](../app/dom_escape.go), [app/xss_sink_fuzz_test.go](../app/xss_sink_fuzz_test.go) |
| **Attribute Names** | `h.Attr`, `h.BindAttr`, `h.BindBoolAttr`, `h.Data`, `h.Aria` | Inline handlers (`onclick`, `\x00onerror`), `srcdoc`, inline `style`, attribute breakout (`a>b`, `id="x" onclick="1"`) | Strict ASCII grammar `^[a-zA-Z_:][a-zA-Z0-9_.:-]*$` + `sanitize.IsBlockedAttr` (strips ASCII controls before rejecting `""`, `srcdoc`, `on*`) + unconditional rejection of `style`. Panics with `FW-SEC-UNSAFE-ATTR` in dev, drops in prod. | [sanitize/sanitize.go](../sanitize/sanitize.go), [h/attrs.go](../h/attrs.go), [app/dom_escape.go](../app/dom_escape.go) |
| **Attribute Values** | All static/dynamic attribute builders | Attribute quote breakout (`" onerror="alert(1)`) | Double-quoted output with `&`, `<`, `>`, `"`, `'` escaped (`writeFastEscapedAttr` / `html.EscapeString`) on SSR and fast-mount; live Wasm uses `setAttribute(name, val)`. | [app/dom_escape.go](../app/dom_escape.go), [app/ssr.go](../app/ssr.go), [app/dom_escape_fuzz_test.go](../app/dom_escape_fuzz_test.go) |
| **URL Attributes** | `h.Href`, `h.Src`, `h.Action`, `h.FormAction`, `h.Poster`, `h.Cite`, `head.Canonical`, `h.Attr`/`h.BindAttr` on URL attrs (`xlink:href` included) | `javascript:`, `vbscript:`, `data:text/html`, whitespace/control obfuscation (`java\tscript:`, `\x01javascript:`), HTML entities | `sanitize.URL` trims leading/trailing controls (`<= 0x20`, `0x7f`), strips embedded `\t`/`\n`/`\r` (matching WHATWG browser preprocessing), rejects control bytes in schemes, allows **only** `http`, `https`, `mailto`, `tel`, and relative paths (`/`, `#`, `?`, no-colon); rewrites disallowed schemes to `"about:blank"` and logs `FW-SEC-UNSAFE-URL`. | [sanitize/sanitize.go](../sanitize/sanitize.go), [sanitize/sanitize_fuzz_test.go](../sanitize/sanitize_fuzz_test.go), [app/dom_escape.go](../app/dom_escape.go) |
| **`srcset` Attribute** | `h.Srcset`, `h.Attr("srcset", ...)`, `h.BindAttr("srcset", ...)` | Malicious candidate URLs, `data:` payload comma splitting, bogus descriptors | `sanitize.Srcset` parses comma-separated candidates, consumes `data:` URIs past payload commas, validates width/height/density descriptors (`w`/`h`/`x`), validates every candidate URL via `sanitize.URL`, and drops rejected candidates. | [sanitize/sanitize.go](../sanitize/sanitize.go), [sanitize/sanitize_fuzz_test.go](../sanitize/sanitize_fuzz_test.go), [app/dom_escape.go](../app/dom_escape.go) |
| **SVG Animation Attributes** | `values`, `to`, `from`, `by` on SVG animation elements | Animating `href` to `javascript:` / `vbscript:` / `data:` | `sanitizeFastSVGAnimValue` / `h` attribute guards inspect scalar and semicolon-delimited `values` lists (after control-byte stripping) and rewrite unsafe schemes to `"about:blank"`. | [app/dom_escape.go](../app/dom_escape.go), [h/attrs.go](../h/attrs.go) |
| **Raw HTML Injection** | `h.RawHTML(safe sanitize.SafeHTML)` | Script injection, event handlers, foreign-content mutation XSS (`<svg>`, `<math>`), unclosed raw-text tags | Type system rejects raw `string`; `sanitize.HTML` enforces a strict safe-subset tag/attr allowlist, unconditionally strips 16 forbidden/foreign tags (`script`, `style`, `iframe`, `object`, `embed`, `applet`, `base`, `meta`, `frame`, `frameset`, `svg`, `math`, `template`, `textarea`, `title`, `noscript`), strips comments & inline `style`, sanitizes URL/`srcset` attrs after HTML entity unescaping, and balances closing tags. | [sanitize/sanitize.go](../sanitize/sanitize.go), [sanitize/sanitize_fuzz_test.go](../sanitize/sanitize_fuzz_test.go) |
| **Raw HTML Fragment** | `h.RawFragment(safe sanitize.SafeHTML)` | The same payloads as `h.RawHTML`, plus markup that closes the fragment early (`</div>`), leaves an element open, starts a raw-text element (`<style>`, `<textarea>`), hides the end marker in an unclosed tag or quote (`<a title="x>`), or forges a marker comment (`<!--fw:rf-->`) | Type system takes only `sanitize.SafeHTML`. `h.RawFragment` also runs a conservative markup scan (`fragmentMarkupOK`): every `<` must start a tag, end tag or closing comment, tags must close, end tags must match open elements with none left open at the end, raw-text and document elements are refused, and a comment may not name `fw:rf`. A rejected fragment panics with `FW-SEC-UNSAFE-ATTR` in dev and renders nothing in production. The output is `<!--fw:rf-->` + markup + `<!--/fw:rf-->`; the client takes the run as the nodes between the markers. Trusted Types are handled as for `h.RawHTML`. | [h/rawfragment.go](../h/rawfragment.go), [h/rawfragment_test.go](../h/rawfragment_test.go), [h/rawfragment_dev_test.go](../h/rawfragment_dev_test.go), [h/rawfragment_fuzz_test.go](../h/rawfragment_fuzz_test.go) (`FuzzRawFragmentMarkers`: sanitizer output is never rejected, and an accepted fragment renders with exactly one start and one end marker around its unchanged markup) |
| **CSS Rules, Custom Properties & `@font-face`** | `css.Style`, `css.When`, `css.BindProp`, `css.RawDecl`, `css.FontFace`, `css.AttrSel` | `</style><script>` breakout, declaration injection (`;`, `{`, `}`), `\` CSS escape obfuscation (`\u\r\l(...)`), `url(javascript:...)`, `image-set(...)`, `expression(...)` | `css.ValidateVarName` enforces `^--[a-zA-Z0-9_-]+$`; `css.ValidateCSSValue` rejects NUL, `\`, `;`, `{`, `}`, unbalanced quotes, `</style`, `url(`, `image-set(`, `expression(` (`FW-SEC-RAW-CSS-ESCAPE`); `css.EscapeCSS` rewrites all `</` to `<\/`; `validateFontSrc` enforces strict `local()`/`url()` allowlists; SSR emits nonced `<style data-fw-css nonce="...">`. | [css/validate.go](../css/validate.go), [css/css_fuzz_test.go](../css/css_fuzz_test.go), [app/xss_sink_fuzz_test.go](../app/xss_sink_fuzz_test.go) |
| **Document `<head>` & JSON-LD** | `head.Title`, `head.Meta`, `head.Property`, `head.Canonical`, `head.JSONLD` | Tag/attribute breakout in `<title>`/`<meta>`, `</script>` and JS line-separator breakout in `<script type="application/ld+json">` | `<title>` and `<meta>` escape all HTML text/attributes; `head.Canonical` sanitizes via `sanitize.URL`; `head.JSONLD` (`escapeJSONLD`) escapes `<` -> `\u003c`, `>` -> `\u003e`, `&` -> `\u0026`, `U+2028` -> `\u2028`, `U+2029` -> `\u2029`. | [head/head.go](../head/head.go), [app/xss_sink_fuzz_test.go](../app/xss_sink_fuzz_test.go) |
| **Hydration Boot JSON (`__fw_boot`)** | `<script type="application/json" id="__fw_boot">` & streaming `data-fw-res` / `data-fw-css-chunk` | `</script><script>alert(1)</script>`, `<!--`, `U+2028`/`U+2029` breakout | `app.EscapeBootJSON` escapes `<`, `>`, `&`, `U+2028`, and `U+2029` across all JSON bytes regardless of Go JSON encoder version (`json/v1` or `json/v2`). | [app/ssr.go](../app/ssr.go), [app/ssr_fuzz_test.go](../app/ssr_fuzz_test.go), [app/xss_sink_fuzz_test.go](../app/xss_sink_fuzz_test.go) |
| **Fast-Mount `template.innerHTML`** | `app/dom_fast_wasm.go` -> `serializeFastElementHTML` | Direct `innerHTML` parsing of bulk-mounted subtrees | Every element passes through `app/dom_escape.go` (`isValidFastTag`, `isValidFastAttr`, `sanitizeFastAttrValue`, `writeFastEscapedText`, `writeFastEscapedAttr`); dynamic/raw subtrees emit `<!--$-->` anchors hydrated separately; automatic pure-`createElement` fallback when Trusted Types blocks `innerHTML`. | [app/dom_escape.go](../app/dom_escape.go), [app/dom_escape_fuzz_test.go](../app/dom_escape_fuzz_test.go), [app/xss_sink_fuzz_test.go](../app/xss_sink_fuzz_test.go) |
| **Router Redirects** | `router.SafeLocalRedirect` | Open redirect (`//evil.com`, `\/evil.com`, `https://evil.com`, `javascript:...`) | Rejects scheme prefixes, protocol-relative `//`, backslashes `\`, and control bytes, falling back safely to the caller's validated local fallback path. | [router/url.go](../router/url.go), [router/matcher_fuzz_test.go](../router/matcher_fuzz_test.go) |

---

## 3. Explicit Escape Hatches & Static Auditing (`fw vet`)

When an application intentionally needs behavior outside the closed default subset, GoWebFrameWerks provides **explicit, grep-able, statically audited escape hatches**. Using any escape hatch transfers responsibility for safety of that specific input to the application author:

| Escape Hatch | Purpose | Static Audit / Enforcement |
| --- | --- | --- |
| `sanitize.TrustedHTML(raw)` + `h.RawHTML(...)` | Embed pre-audited HTML (for example, static markdown compiled at build time or output from `golang.org/x/net/html` / browser Sanitizer API). | Sealed `sanitize.SafeHTML` constructor makes every trust boundary grep-able (`TrustedHTML(`) in code review. |
| `h.UnsafeURL(attr, raw)` | Opt out of `sanitize.URL` for trusted non-standard schemes (e.g. custom desktop app protocols). | Flagged by `fw vet` (`FW-VET-UNSAFE-URL` in [cmd/fw/internal/tools/vet.go](../cmd/fw/internal/tools/vet.go)). |
| `css.RawDecl(prop, val)` | Emit a CSS property not covered by typed `css.*` builders. | Still validated by `css.ValidateCSSValue` (blocks `;`, `{`, `}`, `\`, `</style`, `url(`, `image-set(`, `expression(`) AND flagged by `fw vet` (`FW-VET-RAW-CSS`). |
| `css.UnsafeExternalClass(name)` | Attach an external third-party CSS class name (e.g. syntax-highlighter class). | Flagged by `fw vet` (`FW-VET-RAW-CSS`). |
| `web/interop` JS bridges & `ElRef.JS()` / `Event.Raw()` | Mount third-party JS widgets (charts, maps, editors) or interact directly with `syscall/js`. | `web/interop` enforces Strict-CSP script policy validation (rejecting `javascript:`, `data:`, and unapproved cross-origin scripts by default); third-party JS code executes inside the browser origin's CSP and must be audited as trusted code. |

---

## 4. Explicit Assumptions & Boundary Conditions

This proof relies on the following stated assumptions:

1. **No Unaudited Escape Hatches:** Application code does not pass untrusted user data into `sanitize.TrustedHTML`, `h.UnsafeURL`, or raw `ElRef.JS()` `innerHTML` assignments.
2. **Standard HTML5 Browser Parsers & UTF-8:** Responses are served with `Content-Type: text/html; charset=utf-8` and `X-Content-Type-Options: nosniff` (both set by default by `app.Handler`), preventing MIME-sniffing and UTF-7/legacy charset reinterpretation attacks.
3. **Zero-`unsafe` Single-Implementation Sanitizer:** `sanitize/` intentionally uses zero `unsafe` and zero SIMD intrinsics so the URL, `srcset`, attribute, and HTML allowlist logic has a single auditable pure-Go implementation across all architectures (verified at 92.9% AST mutation kill score via `scripts/ci mutate`).
4. **No Unsanitized Foreign Namespaces in `sanitize.HTML`:** `sanitize.HTML` intentionally drops `<svg>` and `<math>` to guarantee immunity to HTML5 foreign-content mutation XSS (mXSS) without pulling an external HTML5 tree parser into the zero-dependency core module. Safe SVG UI graphics are constructed through typed `h.Svg`/`h.Path`/etc. builders instead.
5. **Strict CSP Preserved in Deployment:** Reverse proxies or CDNs fronting `app.Handler` do not strip the framework's `Content-Security-Policy` header or inject `'unsafe-inline'`/`'unsafe-eval'`.

---

## 5. Reproducing the Verification Suite

Run the full XSS sink closure tests and fuzz targets locally:

```bash
# Deterministic OWASP XSS closure suite across SSR, fast-mount, CSS, Head, JSON-LD, and Boot JSON
go test -v -run='TestXSSSinksClosedByConstruction|TestFastMountSerializeSecurity' ./app

# Multi-sink joint fuzzer
go test -fuzz='^FuzzAllXSSSinks$' -fuzztime=30s -run='^$' ./app

# Individual security fuzz targets (same set enforced in .github/workflows/security-and-fuzz.yml)
go test -fuzz='^FuzzFastMountSerializeHTML$' -fuzztime=15s -run='^$' ./app
go test -fuzz='^FuzzEscapeBootJSON$' -fuzztime=15s -run='^$' ./app
go test -fuzz='^FuzzURL$' -fuzztime=15s -run='^$' ./sanitize
go test -fuzz='^FuzzHTML$' -fuzztime=15s -run='^$' ./sanitize
go test -fuzz='^FuzzSrcset$' -fuzztime=15s -run='^$' ./sanitize
go test -fuzz='^FuzzRawDeclAndBindProp$' -fuzztime=15s -run='^$' ./css

# Static escape-hatch audit across the workspace
fw vet --json
```
