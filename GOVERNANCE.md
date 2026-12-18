# Governance, Stability & Continuity Policy

This document defines how **GoWebFrameWerks** is maintained, how changes are reviewed and released, how API stability and long-term support work across major versions, and how the project guards against bus-factor risk.

It complements [CONTRIBUTING.md](CONTRIBUTING.md), [COMPATIBILITY.md](COMPATIBILITY.md), [SUPPORT.md](SUPPORT.md), [SECURITY.md](SECURITY.md), [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md), and [docs/API_DESIGN_POLICY.md](docs/API_DESIGN_POLICY.md).

---

## 1. Maintainer Model & Decision Making

GoWebFrameWerks currently operates under a **core maintainer model** with a transparent path to co-maintainership:

- **Core Maintainer(s):** Hold merge and release responsibility for `main`, version tags, security advisories, and Tier-1 API stewardship.
- **Area Reviewers:** Contributors who demonstrate sustained, high-quality work in a package area (for example, `rx`, `h`, `css/tw`, `a11y`, `router`, `rpc`, `parallel`, `web/*`, or `cmd/fw`) are invited to review PRs and co-own designs in that area.
- **Public Proposals (RFCs):** Changes that add or modify Tier-1 public APIs, promote a Tier-2 package to Tier 1, or alter wire schemas (`__fw_boot`, `rpc`, `FW-*` codes) follow the lightweight RFC process in [docs/rfcs/README.md](docs/rfcs/README.md).
- **Code of Conduct:** All contributors, reviewers, and maintainers are bound by [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

---

## 2. Pull Request Review & Merge Discipline (`ECO-7`)

To keep `main` continuously shippable and minimize review latency and merge conflicts:

- **One focused PR at a time:** Each pull request should address a single cohesive change (one bug fix, one feature slice, or one documentation update). Avoid bundling unrelated refactors, formatting sweeps, or harness edits with runtime changes.
- **CI green between merges:** Every required gate in [.github/workflows/ci.yml](.github/workflows/ci.yml) MUST pass before merge — including native tests, `-tags fwdev` tests, `-tags fwexp` checks (`experimental-go-apis` job for Tier 3), `GOOS=js GOARCH=wasm` vet/build/tests, `scripts/ci wasm-deps`, `scripts/ci apidiff`, `scripts/ci hygiene`, `fw vet --json`, and `fw doclint --json`. Re-run or rebase if `main` advances in a way that could interact with the change.
- **Tier placement & `REL-4` enforcement:** Starting with `v1.4+`, PRs introducing new features MUST land them in **Tier-2 packages** or behind **`-tags fwexp` (Tier 3)** for at least one full minor release before any Tier-1 promotion (via RFC). Direct additions to frozen Tier-1 packages require explicit maintainer approval, zero breaking changes, and a documented `REL-4` rationale.
- **No benchmark harness edits in optimization PRs:** Performance PRs follow [bench/vs-react/BENCHMARK_GOVERNANCE.md](bench/vs-react/BENCHMARK_GOVERNANCE.md).
- **Regression tests required:** Bug fixes ship with a targeted Go test or deterministic `.fwreplay.json` regression test generated via `replay/`.

### Contributor Onboarding Path (`ECO-1`)

New contributors can ramp up in four steps:

1. **Setup:** Verify your Go `1.25+` and Node `22+` environment using `fw doctor` (see [CONTRIBUTING.md](CONTRIBUTING.md)).
2. **Start small:** Pick a self-contained documentation fix, test case, `fw vet` rule, or Tier-2 package bug fix. Run the local verification commands listed in [CONTRIBUTING.md](CONTRIBUTING.md).
3. **Earn trust:** Consistent PRs that satisfy GoWebFrameWerks invariants (zero external deps in root `go.mod`, zero banned imports in `js/wasm` core, canonical `FW-*` error codes, 0 `fw doclint` diagnostics) lead to triage and review privileges.
4. **Co-maintainership:** Regular contributors who steward an area across multiple minor releases may be invited as co-maintainers with commit and release-review responsibilities.

---

## 3. Tier-1 vs. Tier-2 vs. Tier-3 API Stability & Go Minimum Version (`REL-4`, `API-9`)

GoWebFrameWerks enforces three explicit stability tiers (full inventory and footprint notes in [COMPATIBILITY.md](COMPATIBILITY.md) and [docs/v1-scope.md](docs/v1-scope.md)):

| Tier | Packages / Scope | Stability & Enforcement |
| --- | --- | --- |
| **Tier 1 — Frozen Core** | `rx`, `h`, `css`, `router` *(excluding `LazyBinary`)*, `app`, `rpc`, `sanitize`, `validate`, `head`, `a11y`, `testkit`, the `__fw_boot` v1 wire schema, and canonical `FW-*` error codes | Strictly backwards-compatible across all `v1.x` releases. Mechanically enforced in CI by `go run ./scripts/ci apidiff` against `docs/api-v1-snapshot.json`. |
| **Tier 2 — Standard Ecosystem (Provisional / Maturing)** | `auth`, `db`, `fwerr` *(zero-`fmt`/zero-`reflect` public error codes)*, `fwlog` *(opt-in client `slog.Handler`, 0 bytes when unused)*, `css/tw`, `parallel`, `rpc/grpcws`, `sim`, `web/*`, `router.LazyBinary`, `anim`, `virtual`, `i18n`, `flags`, `devtools`, `replay`, `cmd/fw` | Shipped and CI-tested. Breaking changes permitted only in minor releases (`v1.y.0`) with explicit migration notes in [CHANGELOG.md](CHANGELOG.md). |
| **Tier 3 — Experimental (`-tags fwexp`)** | Opt-in Go 1.27+ / Go 1.28-ready APIs and `GOEXPERIMENT=simd` kernels documented in [docs/EXPERIMENTAL_GO_APIS.md](docs/EXPERIMENTAL_GO_APIS.md) | Explicitly experimental and excluded from `docs/api-v1-snapshot.json`. May change or be removed before promotion or `v2.0.0`. |

### Promotion Rule (`REL-4`)

While `v1.3.0` added backwards-compatible convenience helpers directly into existing Tier-1 packages (`rx`, `h`, `app`, `a11y`, `rpc`, `css`) and Tier-2 `virtual`, starting with **`v1.4+`** every new feature or major new API surface **MUST spend at least one full minor release cycle in Tier 2 or behind `-tags fwexp` (Tier 3)** before graduating to Tier-1 freeze. Graduation requires:

- Documented real-world usage and tests (unit, Wasm, and browser E2E where applicable),
- Zero unresolved API-ergonomics blockers against [docs/API_DESIGN_POLICY.md](docs/API_DESIGN_POLICY.md),
- An updated `docs/api-v1-snapshot.json` verified by `scripts/ci apidiff`.

### Go Minimum Version Policy (`API-9`)

- All **`v1.x`** releases maintain a minimum toolchain floor of **Go `1.25.0`** declared in [go.mod](go.mod).
- CI and maintainers support the **two most recent major Go releases** (matching upstream Go's security support window) without forcing users onto unreleased language proposals.
- Optional newer-toolchain features (for example, `GOEXPERIMENT=simd` via `fw build --simd` on Go `1.27+`) remain strictly opt-in so standard `v1.x` builds stay clean on Go `1.25+`.
- Any API redesign that requires breaking `go 1.25.0` compatibility is deferred to a future major module path (`/v2`).

---

## 4. Release Cadence & LTS Support Window

GoWebFrameWerks follows **Semantic Versioning 2.0.0**:

| Release Type | Typical Cadence | Contents & Guarantees |
| --- | --- | --- |
| **Patch (`v1.y.z`)** | As needed for bugs or security fixes | Backwards-compatible bug fixes, security hardening, perf fixes, and doc updates. Zero new exported Tier-1 APIs (enforced by `scripts/ci apidiff`). |
| **Minor (`v1.(y+1).0`)** | Feature-driven (roughly every 4–8 weeks when active) | Additive-only Tier-1 features, new Tier-2 packages/APIs, and Tier-2 → Tier-1 graduations. Zero breaking Tier-1 removals. |
| **Major (`v2.0.0`)** | Rare; only when justified by accumulated breaking improvements | Published under a new Go module path (`github.com/monstercameron/GoWebFrameWerks/v2`) with a written migration guide. |

### Support & Security Patch Window per Major Version

- **`v1.x` backward compatibility guarantee:** Every Tier-1 exported symbol, signature, and normative contract remains backwards-compatible throughout the entire `v1.x` series. Symbols slated for removal in `v2.0.0` carry a `// Deprecated:` GoDoc notice for at least one full minor release cycle before removal.
- **Active maintenance window:** The **current minor release** (`v1.y.x`) receives bug fixes, security patches, and additive updates. The **previous minor release** (`v1.(y-1).x`) receives critical security patches and an upgrade path.
- **Major-version transition (LTS):** When `v2.0.0` ships, the final `v1.x` minor line receives **at least 6 months of critical security patches** so production teams can migrate on a predictable schedule. See [SUPPORT.md](SUPPORT.md) for current release line status.

---

## 5. Security Disclosure Process

Security issues are **never** discussed in public issues or pull requests.

1. Report vulnerabilities privately via **GitHub Security Advisories**, following [SECURITY.md](SECURITY.md):
   `https://github.com/monstercameron/GoWebFrameWerks/security/advisories/new`
2. Maintainers aim to **acknowledge reports within 72 hours**, triage severity and affected packages, and coordinate a fix before public disclosure.
3. Security fixes may tighten validation in a patch release (see the security exception in [COMPATIBILITY.md](COMPATIBILITY.md)) and are documented in [CHANGELOG.md](CHANGELOG.md) and [SECURITY.md](SECURITY.md).

---

## 6. Continuity & Bus-Factor Policy

GoWebFrameWerks is structured so the community or any fork can continue maintaining, auditing, and releasing it cleanly even if current maintainers become unavailable:

- **Permissive Open-Source License:** Distributed under the [MIT License](LICENSE) with zero CLA barriers, allowing forks, commercial use, and independent security patching without relicensing ambiguity.
- **Public CI & Release Automation:** All build, test, API-freeze, hygiene, documentation, benchmark, and GitHub Pages deployment gates live publicly in [.github/workflows/](.github/workflows/) and [scripts/ci/](scripts/ci/) — zero private build servers or secret-only code generators.
- **Reproducible Builds & Zero Core Dependencies:** The root `go.mod` depends solely on the Go standard library, eliminating external supply-chain abandonment risk. Deterministic Wasm release verification is built into `fw reprobuild`.
- **Self-Verifying Documentation & Specifications:** Architecture contracts ([spec.md](spec.md), [docs/API_DESIGN_POLICY.md](docs/API_DESIGN_POLICY.md)), quantitative claims ([docs/CLAIMS_LEDGER.md](docs/CLAIMS_LEDGER.md)), error codes ([docs/error-codes.md](docs/error-codes.md)), and the frozen Tier-1 API snapshot ([docs/api-v1-snapshot.json](docs/api-v1-snapshot.json)) are committed directly in Git and checked automatically by CI.
- **Co-Maintainer Succession:** If the primary maintainer is unreachable for 60 consecutive days after good-faith outreach on GitHub, active co-maintainers or verified area reviewers may coordinate under the MIT License to maintain a community continuation fork and publish clear migration notices.
