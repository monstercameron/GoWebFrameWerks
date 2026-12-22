# When to Use GoWebFrameWerks

GoWebFrameWerks is built for **long-session, data-heavy, offline-first, and security-sensitive web applications** where one typed Go codebase from database to DOM matters more than minimizing the first uncached byte on a marketing page.

This guide gives an honest, engineering-first breakdown of where GoWebFrameWerks wins, where another tool is the better choice, and how the trade-offs look over a cold load versus a 30-minute session.

---

## Where GoWebFrameWerks Wins

Choose GoWebFrameWerks when your application matches several of these properties:

- **Long-session, data-heavy apps:** Admin consoles, internal operations tools, observability dashboards, financial/logistics workbenches, rich editors, and SaaS control planes where users keep the tab open for minutes or hours.
- **One Go codebase from DB → RPC → UI:** A single Go struct drives your SQL schema, binary IndexedDB codec, zero-codegen `rpc` contract, shared `validate` schema, and `virtual.List` grid columns. Renaming a field is a compile error across server and client in one pass (`fw new crud --table tasks`).
- **Strict CSP & XSS-safety-by-construction out of the box:** Production apps run under `script-src 'self' 'wasm-unsafe-eval'` with zero `eval`, zero `new Function`, zero inline event handlers, automatic URL/`srcset`/`on*`/`srcdoc` sanitization, and `http.CrossOriginProtection` CSRF checks on RPC mutations (see [docs/SECURITY_SCORECARD.md](SECURITY_SCORECARD.md) and [docs/XSS_SAFETY_PROOF.md](XSS_SAFETY_PROOF.md)).
- **100k-row lists & local-first durability:** `virtual.List` renders only the visible viewport window while `parallel` same-binary Web Workers keep filtering and sorting off the main UI thread (no `COOP`/`COEP` required for standard worker pools). `web/storage/idb` (`Collection.PutMany`), `BroadcastChannel` cross-tab sync, and `idb.OpenWithFallback` handle offline-first field apps and storage-restricted private browsing cleanly.
- **AI-assisted development with fewer broken first drafts:** Canonical [llms.txt](../llms.txt), sealed compile-checked `h` builders, zero hook-ordering rules, `fw vet`, `fw doclint`, and the loopback-hardened MCP server let coding agents generate correct Go code on the first pass (see [bench/agent-eval/README.md](../bench/agent-eval/README.md)).
- **Low-dependency operational footprint:** Zero third-party dependencies in the root `go.mod`, zero Node/npm build pipeline for UI code, and single-binary deployment for the server + embedded/precompressed assets.

---

## Where GoWebFrameWerks Does NOT Win

Use **Astro, Next.js, SvelteKit, or plain HTML + small JS** instead when any of the following dominate your requirements:

- **Public marketing landing pages & product microsites:** First-visit paint on an uncached slow-4G phone decides conversion. Shipping a standard Go Wasm runtime (~**4.07 MiB raw / 1.13 MiB gzip** for the minimal counter binary, or ~4.46 MiB raw for the benchmark bundle before Brotli/`wasm-opt` tuning) is overkill for static copy and a contact form.
- **Content blogs, documentation sites, and SEO-first editorial portals:** Static HTML generators deliver near-zero JavaScript, instant Time to First Byte, and simpler CDN hosting.
- **E-commerce storefronts sensitive to cold-start slow-4G first-visit payload:** When most shoppers arrive once on mobile, browse briefly, and bounce, paying the one-time Go Wasm download and compilation cost works against conversion.
- **Teams built around huge React npm UI ecosystems:** If your roadmap depends on dropping in dozens of complex React-specific packages (rich grid suites, third-party visual editors, React-only design systems), staying on React/TypeScript avoids wrapping overhead. GoWebFrameWerks includes `web/interop.Widget` for embedding standalone Strict-CSP JS widgets (charts, maps, editors), but it does not run React component libraries directly.
- **Ultra-constrained single-visit mobile webviews:** Because WebAssembly linear memory grows monotonically and cannot shrink back to the OS until navigation or worker termination, tiny short-lived mobile webviews with tight RAM ceilings are better served by lightweight HTML/JS.

---

## First-Load vs. 30-Minute Session Comparison

| Dimension | Cold First Load (Uncached Slow 4G) | 30-Minute Interactive Session |
| --- | --- | --- |
| **Cold start & payload** | **Weakness:** Standard Go Wasm baseline is ~4.07 MiB raw / 1.13 MiB gzip for the minimal counter binary (precompressed `.br` + `immutable` caching + streaming SSR shell mitigate repeat visits and first paint). Astro/plain HTML wins here. | **Paid once:** Subsequent navigations reuse the cached module in memory, and `router.KeepAlive()` preserves hot views without remounting. Split rare heavy areas with `router.LazyBinary`. |
| **Steady-state updates** | N/A (initial mount is competitive: `1.06x` GeoMean vs. fair `React.memo` React 19.2.4 across 7 mount scenarios in CI Chromium (`4` faster, `1` level, `2` slower); `1.47x` vs. Vanilla JS). | **Strength:** Fine-grained signals mutate bound DOM nodes directly with zero VDOM diffing — **`3.24x` GeoMean faster** than fair `React.memo` React 19.2.4 across 16 update scenarios (`16/16` faster; e.g. `14.09x` on `krause-swap-rows`). |
| **100k-row interaction latency** | Initial hydration/data load should stream or paginate (`router.Loaded`, `idb.Collection`). | **Strength:** `virtual.List` keeps only the visible viewport window in the DOM, while `parallel` Web Workers and `rx.NewDerivedList` keep row interactions flat (~31–72 ms in the [Scaling Workbench](https://monstercameron.github.io/GoWebFrameWerks/scale/)) without freezing input. |
| **Security posture by default** | Strict CSP (`'wasm-unsafe-eval'`), nonce-bearing SSR tags, and CSRF-protected RPC ship active from the first response. | Same XSS-free-by-construction guarantees hold across dynamic renders: `on*`/`srcdoc`/raw `style` are blocked (`FW-SEC-UNSAFE-ATTR`), URLs auto-sanitize (`FW-SEC-UNSAFE-URL`), and `h.RawHTML` requires `sanitize.SafeHTML`. |
| **Full-stack type safety** | One Go module builds both server and Wasm client with shared structs, `validate.Schema`, and `rpc` contracts. | Refactoring a DTO, route, or RPC signature updates client and server simultaneously with zero codegen drift and zero stale OpenAPI/JSON schemas. |
| **Offline durability** | Service worker + precompressed asset cache (`web/pwa`, `web/cache`) install once. | **Strength:** Local-first `web/storage/idb` (`PutMany`, `DeleteMany`, `idb.OpenWithFallback`), cross-tab `BroadcastChannel` sync, `storage.NewDraft`, and `pwa.MutationQueue` keep field apps working across private mode and flaky networks. |

---

## Quick Decision Checklist

1. **Will users stay in the app for 5–60+ minutes per visit and return regularly?** If yes, GWFW's cold-load cost amortizes immediately.
2. **Do you already write Go on the backend or want one language from SQL to DOM?** If yes, eliminating the Go/TypeScript boundary is a major productivity and reliability win.
3. **Is Strict CSP, XSS resistance, or low supply-chain risk (zero core npm/Go deps) a hard requirement?** If yes, GWFW delivers this by default.
4. **Is this a brochure site, blog, or anonymous-traffic mobile storefront where every 100 KB on first visit counts?** If yes, pick Astro, Next.js, SvelteKit, or plain HTML instead.

---

## Next Steps

- Understand the mental model: [00 — Core Concepts](00-concepts.md)
- Review scaling budgets & Wasm memory limits: [13 — Performance & Scaling Playbook](13-performance-and-scaling-playbook.md)
- Compare with React/Solid or GoWebComponents: [11 — Coming from React or Solid](11-coming-from-react-solid.md) · [Migrating from GoWebComponents](MIGRATING_FROM_GOWEBCOMPONENTS.md)
- Verify published benchmark claims: [docs/CLAIMS_LEDGER.md](CLAIMS_LEDGER.md)
