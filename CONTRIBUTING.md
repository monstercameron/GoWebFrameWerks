# Contributing to GoWebFrameWerks

Thank you for your interest in contributing to **GoWebFrameWerks**. Please read our [Code of Conduct](./CODE_OF_CONDUCT.md), [Compatibility Policy](./COMPATIBILITY.md), and [Engineering & Agent Guide](./AGENTS.md) before opening a pull request.

---

## 1. Prerequisites

- **Go `1.25+`** (Go `1.27+` recommended for optional `GOEXPERIMENT=simd` testing)
- **Node.js `22+`** (for `tools/gowasmexec` Wasm unit tests and Playwright browser E2E suites)
- Standard Go formatting (`gofmt`) and vetting (`go vet`)

---

## 2. Core Engineering Rules

Every contribution MUST respect GoWebFrameWerks's architectural invariants (full rules in [AGENTS.md](./AGENTS.md)):

1. **Zero External Dependencies in Root `go.mod`:** Root [go.mod](./go.mod) uses Go standard library packages only. CLI/tooling dependencies belong strictly in `cmd/fw/go.mod`.
2. **Zero Banned Imports in `js/wasm` Core:** Core and `web/*` packages compiled with `GOOS=js GOARCH=wasm` MUST NOT import `reflect`, `fmt`, `regexp`, `net/http`, `encoding/json`, `encoding/json/v2`, `html/template`, `log/slog`, or `database/sql` (except `rpc`'s documented default JSON codec allowance).
3. **Google Go Style & Coded Errors:** Format all code with `gofmt`. Every framework panic or structured error MUST use a canonical `FW-*` code registered in [internal/errcode/errcode.go](./internal/errcode/errcode.go) and documented in [docs/error-codes.md](./docs/error-codes.md).
4. **Tier-1 API Stability:** Starting at `v1.0.0`, Tier-1 core APIs (`rx`, `h`, `css`, `router`, `app`) are frozen under SemVer 2.0.0 ([COMPATIBILITY.md](./COMPATIBILITY.md)). Breaking changes require a `v2.0.0` major release.
5. **Security-by-Default:** Keep [sanitize/sanitize.go](./sanitize/sanitize.go) single-implementation pure Go with zero `unsafe`, and verify any new DOM/HTML/CSS/URL/JSON sink against [docs/XSS_SAFETY_PROOF.md](./docs/XSS_SAFETY_PROOF.md).

---

## 3. Strict SemVer-Per-Commit Rule (`AGENTS.md` §6)

Every commit landing on `main` follows **Semantic Versioning 2.0.0**:

- Bump [VERSION](./VERSION) monotonically on every commit to `main` (never reuse a published version string).
- Prefix the commit subject with the exact version (for example, `v1.0.1: fix hydration edge case` or `v1.1.0: add ...`).
- Keep [CHANGELOG.md](./CHANGELOG.md) and [notes/DEVLOG.md](./notes/DEVLOG.md) updated for notable user-facing changes, bug fixes, and verified benchmark wins.
- Keep Git tags `v<VERSION>` and `cmd/fw/v<VERSION>` synchronized on release pushes (verified by `go run ./scripts/ci verify-tag`).
- Do not leave an older release named as current in `README.md`, `llms.txt`, `docs/` or `site/`: update it, or mark a deliberately historical mention `fw:history` on the same line (`<!-- fw:history -->` in Markdown). `go run ./scripts/ci freshness` (part of `release-check`) fails on the rest, and on site benchmarks recorded on a build older than the previous minor. See [AGENTS.md](./AGENTS.md) section 6.

---

## 4. Local Development & Verification Gates

Run the relevant CI gates locally before submitting a pull request:

### Native & Wasm Core Verification

```bash
# Repository hygiene (gofmt, VERSION SemVer, zero-dep go.mod, zero stray files)
go run ./scripts/ci hygiene

# Native vet + tests (add -race on race-supported OS/arch)
go vet ./...
go test -count=1 ./...
go test -tags fwdev -count=1 ./devtools ./internal/devhook
go test -C cmd/fw -count=1 ./...

# Wasm vet, build, dependency purity, unit tests, and 10 examples
GOOS=js GOARCH=wasm go vet ./...
GOOS=js GOARCH=wasm go build ./...
go run ./scripts/ci wasm-deps
go run ./scripts/ci wasm-test
go run ./scripts/ci wasm-examples
```

### Documentation, Claims, API Freeze & Security Gates

```bash
# 5-pillar documentation linter (links, CLI flags, Go syntax, CLI commands, FW-* codes)
(cd cmd/fw && go run . doclint --json)

# Verify every Verified row in docs/CLAIMS_LEDGER.md resolves to live files & symbols
go run ./scripts/ci claims-check --ledger=docs/CLAIMS_LEDGER.md

# Verify Tier-1 frozen exported API compatibility
go run ./scripts/ci apidiff --packages=./rx,./h,./css,./router,./app --snapshot=docs/api-v1-snapshot.json

# Static framework linter (global signals, SSR effects, escape-hatch audits)
(cd cmd/fw && go run . vet --json)

# Optional: SIMD differential & Wasm simd128 check (requires Go 1.27+)
go run ./scripts/ci simd-test

# Optional: Randomized lifecycle leak soak & AST mutation checks
go run ./scripts/ci soak --iters=2000
go run ./scripts/ci mutate --pkg=./sanitize --min-score=0.80
```

---

## 5. Pull Request Checklist

Before requesting review, confirm:

- [ ] Code is formatted with `gofmt` and passes `go run ./scripts/ci hygiene`.
- [ ] All native tests, `-tags fwdev` tests, `cmd/fw` tests, `wasm-deps`, and `wasm-test` pass.
- [ ] `fw vet --json` and `fw doclint --json` report 0 diagnostics.
- [ ] If claims, metrics, or APIs changed, `docs/CLAIMS_LEDGER.md`, `CHANGELOG.md`, and `scripts/ci apidiff` are updated and passing.
- [ ] Bug fixes include a targeted regression test (or a deterministic `.fwreplay.json` test generated via `replay/`).
- [ ] Benchmark changes strictly follow [bench/vs-react/BENCHMARK_GOVERNANCE.md](./bench/vs-react/BENCHMARK_GOVERNANCE.md) (never edit benchmark harnesses in runtime optimization PRs).
