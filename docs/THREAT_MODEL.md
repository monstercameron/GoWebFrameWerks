# Security Threat Model — CSP & WebAssembly Execution Notes

For the full defense-in-depth threat matrix and operator responsibilities, see [12 — Security Threat Model](12-security-threat-model.md) and the executable [Security Scorecard](SECURITY_SCORECARD.md).

---

## Why `'wasm-unsafe-eval'` Is Required in `script-src`

GoWebFrameWerks serves a strict Content Security Policy by default:

```text
default-src 'self'; script-src 'self' 'nonce-<128-bit>' 'wasm-unsafe-eval'; style-src 'self' 'nonce-<128-bit>'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'
```

### Why it is required
WebAssembly applications compiled from Go must be compiled and instantiated at runtime by the browser's Wasm engine. Under CSP Level 3, browsers block `WebAssembly.compile*` and `WebAssembly.instantiate*` unless `script-src` includes either `'unsafe-eval'` or the narrower `'wasm-unsafe-eval'` keyword. GoWebFrameWerks uses `'wasm-unsafe-eval'` so apps work out of the box without enabling JavaScript dynamic code evaluation.

### What `'wasm-unsafe-eval'` explicitly allows
- `WebAssembly.compile()` and `WebAssembly.compileStreaming()` of fetched `.wasm` modules.
- `WebAssembly.instantiate()` and `WebAssembly.instantiateStreaming()` of fetched `.wasm` modules (or already-compiled `WebAssembly.Module` instances).

### What `'wasm-unsafe-eval'` explicitly DOES NOT allow
- `eval()`
- `new Function(...)`
- String-based timers (`setTimeout("...")`, `setInterval("...")`)
- Inline `<script>` tags or event handlers (`onclick=...`) without a matching per-request `'nonce-<n>'`
- Loading JavaScript from non-allowlisted origins

### How Wasm tampering is mitigated
1. **Strict nonce-based CSP:** Every HTML response receives a fresh 128-bit CSPRNG nonce (`'nonce-<n>'`), with zero `'unsafe-inline'` and zero `'unsafe-eval'`. Attackers cannot inject inline JavaScript or `eval()` payloads to construct arbitrary Wasm bytes at runtime.
2. **Subresource Integrity (SRI) & content-hashed manifests:** Pin immutable `sha384-...` SRI hashes on external scripts/assets (`web/interop.ScriptPolicy.Integrity`) and serve content-hashed `.wasm` bundles so tampered binaries fail integrity checks or manifest verification before instantiation.
3. **Origin isolation:** `router.ValidateLazyBinaryURL` restricts lazy Wasm binary loading to same-origin relative paths (rejecting cross-origin schemes, `//host`, and control characters). Default response headers enforce `Cross-Origin-Resource-Policy: same-origin` on `/_fw/rpc/*`, `X-Content-Type-Options: nosniff`, and `frame-ancestors 'none'`.
4. **Supply-chain provenance & reproducible builds:** Release artifacts include a CycloneDX SBOM (`sbom.cdx.json`), SHA-256 checksums (`SHA256SUMS.txt`), SLSA build provenance attestations, and `fw reprobuild` verification so deployed `.wasm` and CLI binaries match audited source commits.
