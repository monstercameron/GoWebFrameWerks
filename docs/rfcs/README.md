# GoWebFrameWerks RFCs

This directory holds lightweight **Request for Comments (RFC)** design proposals for changes that affect GoWebFrameWerks's long-term compatibility surface.

---

## When an RFC Is Required

Because Tier-1 Frozen Core packages are strictly backwards-compatible across all `v1.x` releases ([COMPATIBILITY.md](../../COMPATIBILITY.md)), any change in the following categories requires an RFC before implementation merges:

1. **New Tier-1 exported APIs or packages** (`rx`, `h`, `css`, `router`, `app`, `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit`).
2. **Promotions from Tier 2 to Tier 1** (such as stabilizing `css/tw`, `parallel`, `rpc/grpcws`, `virtual`, `anim`, `i18n`, `flags`, or `web/*` subpackages).
3. **Wire format or canonical error-code additions** (`__fw_boot` v1 JSON schema, `internal/errcode/errcode.go` `FW-*` families, or `fw` CLI `--json` envelope schema v1).
4. **Breaking changes slated for `v2.0.0`** or formal `// Deprecated:` markings on Tier-1 symbols.

Small bug fixes, internal refactors, documentation improvements, and Tier-2 additive experiments do **not** require an RFC (use a normal pull request).

---

## Proposal Workflow

1. **Check prior art:** Review [docs/v1-scope.md](../v1-scope.md), [COMPATIBILITY.md](../../COMPATIBILITY.md), and existing RFCs in this directory.
2. **Draft the RFC:** Copy the template below into `docs/rfcs/NNNN-short-title.md` (next sequential 4-digit number) and open a pull request.
3. **Verify constraints:** Confirm zero new root `go.mod` third-party dependencies, zero `reflect`/`fmt`/`regexp` leakage into core `js/wasm` packages, dual-target build parity (`js/wasm` + native SSR), and Strict CSP compliance (`script-src 'self' 'wasm-unsafe-eval'`).
4. **Review & Decision:** Maintainers review for API ergonomics, `rx.Owner` lifetime safety, `testkit` testability, and Tier-1 stability impact. Accepted RFCs update `Status: Accepted` and link the implementing PR.

---

## Lightweight RFC Template

```markdown
# RFC NNNN: <Short Descriptive Title>

- **Status:** Draft | Accepted | Rejected | Superseded
- **Author(s):** <Name or GitHub handle>
- **Target Tier:** Tier 1 (Frozen Core) | Tier 2 (Provisional)
- **Affected Packages:** <e.g., rx, h, router, app>

## Summary
One concise paragraph explaining the proposed capability and why existing primitives cannot express it cleanly.

## Motivation & Problem Statement
Concrete developer pain point or missing capability, with links to real examples or issues.

## Proposed API
Exact Go signatures, options, `Owner`/`context.Context` cleanup semantics, and canonical `FW-*` error codes (if any).

## Binary Size, GC & Security Impact
- Does it import `reflect`, `fmt`, `regexp`, `encoding/json`, or `net/http` into core `js/wasm`?
- What is the estimated `.wasm` raw/Brotli delta via `fw size`?
- Are Strict CSP, XSS sanitization (`sanitize`), and concurrent SSR isolation preserved?

## Alternatives Considered & Migration
Other designs considered and why they were rejected; deprecation/migration path if applicable.
```
