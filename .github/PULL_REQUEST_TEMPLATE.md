## Summary

Briefly describe the motivation, design, and user-facing impact of this pull request.

## Related Issues

Closes #

## Change Category

- [ ] Bug fix (backwards-compatible `PATCH`)
- [ ] New feature / additive API (backwards-compatible `MINOR`)
- [ ] Performance or Wasm size optimization
- [ ] Security hardening or fuzzing
- [ ] Documentation / specs / tests

## Verification Checklist

Run the applicable gates from [CONTRIBUTING.md](../CONTRIBUTING.md) before marking ready for review:

- [ ] `go run ./scripts/ci hygiene` (`gofmt`, `VERSION` SemVer bump, zero external deps in root `go.mod`)
- [ ] `go vet ./...` and `go test -count=1 ./...` (plus `-race` on supported hosts)
- [ ] `GOOS=js GOARCH=wasm go vet ./...` and `go run ./scripts/ci wasm-deps`
- [ ] `go run ./scripts/ci wasm-test` and `go run ./scripts/ci wasm-examples`
- [ ] `fw vet --json` and `fw doclint --json` (0 diagnostics)
- [ ] `go run ./scripts/ci claims-check --ledger=docs/CLAIMS_LEDGER.md` (if claims or docs changed)
- [ ] `go run ./scripts/ci apidiff` (confirms zero breaking changes to Tier-1 frozen APIs)
- [ ] Updated [CHANGELOG.md](../CHANGELOG.md) and [notes/DEVLOG.md](../notes/DEVLOG.md) where appropriate
- [ ] Confirmed [bench/vs-react/BENCHMARK_GOVERNANCE.md](../bench/vs-react/BENCHMARK_GOVERNANCE.md) compliance (runtime optimization PRs do not modify `bench/vs-react/*`)
