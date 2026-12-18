# Experimental Go 1.27+ & Go 1.28-Ready APIs (`-tags fwexp`)

GoWebFrameWerks keeps its root [`go.mod`](../go.mod) pinned at **`go 1.25.0`** so default library installs, CI matrices, and downstream applications retain broad Go toolchain compatibility with zero breaking changes to the Tier-1 frozen API surface.

To adopt newer Go language and standard library capabilities today without raising the module baseline, GoWebFrameWerks ships opt-in Go 1.27+ features behind the **`fwexp`** build tag (and matching `GOEXPERIMENT` flags where required by the Go toolchain).

## Enabling Experimental APIs

### Via the `fw` CLI

Pass `--experimental` to `fw build`, `fw release`, `fw test`, or `fw check` (which appends `fwexp` cleanly to Go's `-tags` list alongside `production`, `fwdev`, and any custom tags without duplication):

```bash
fw build --experimental
fw release --experimental
fw test --experimental
fw check --experimental
```

### Via `fw.json` or Environment Variable

Enable `build.experimental` persistently in `fw.json`:

```json
{
  "schemaVersion": 1,
  "build": {
    "experimental": true
  }
}
```

Or override it per environment:

```bash
FW_BUILD_EXPERIMENTAL=true fw build
```

For hardware SIMD HTML/CSS/URL scanning acceleration, combine with `--simd` (`build.simd` / `FW_BUILD_SIMD=true`):

```bash
fw build --simd --experimental
```

### Via Direct `go` Commands

```bash
go test -tags fwexp -count=1 ./rx/... ./rpc/... ./auth/... ./app/...
GOOS=js GOARCH=wasm go build -tags fwexp ./rx/... ./rpc/... ./auth/... ./app/...
GOEXPERIMENT=runtimesecret go test -tags fwexp -count=1 ./auth/...
```

## Feature Matrix

| Package | Build Constraint | API / Feature | Target | Purpose |
| --- | --- | --- | --- | --- |
| `rx` | `fwexp && go1.27` | `Signal.Map`, `Signal.Derive`, `Memo.Map`, `Memo.Derive`, `Store.Select`, `KeyedList.MapSlice` | Native & Wasm | Go 1.27 generic methods for concise reactive projections and memoized derivations |
| `rpc` | `(!js \|\| !wasm) && fwexp && go1.27` | `JSONv2Codec`, `UsingJSONv2()` | Server / Native only | Faster native `encoding/json/v2` server marshaling & unmarshaling with zero Wasm bundle cost |
| `app` | `(!js \|\| !wasm) && fwexp && go1.27` | `UsingUUIDv7RequestIDs()` | Server / Native only | Time-ordered RFC 9562 `uuid.NewV7()` correlation IDs for `X-FW-Request-ID` |
| `auth` | `(!js \|\| !wasm) && fwexp && go1.27` | `MLDSASigner`, `NewMLDSASigner`, `NewMLDSASigner44`, `NewMLDSASigner65`, `NewMLDSASigner87`, `NewMLDSASignerFromSeed`, `VerifyMLDSA` | Server / Native only | FIPS 204 `crypto/mldsa` post-quantum ML-DSA-44/65/87 signing & verification |
| `auth` | `(!js \|\| !wasm) && fwexp && goexperiment.runtimesecret` | `SecretZeroizationEnabled()` | Server / Native only | `runtime/secret` register, stack, and temporary heap zeroization around AES-GCM cookie operations |
| `internal/simdfast` | `GOEXPERIMENT=simd` (`fw build --simd`) | `FindHTMLEscapeText`, `FindHTMLEscapeAttr`, `FindCSSUnsafeByte`, `FindURLSpecialByte`, `CountMatchingUint8`, `SumUint32` | AMD64 AVX2, ARM64 NEON, Wasm `simd128` | Opt-in SIMD kernels verified differentially against portable scalar fallbacks |

### 1. `rx` Generic Methods (`fwexp && go1.27`)

When built with `-tags fwexp` on Go 1.27+, reactive primitives gain ergonomic generic methods without altering any existing Go 1.25 package-level helpers:

- `(*Signal[T]).Map[U any](fn func(T) U) Getter[U]` — lazy tracked projection over a signal.
- `(*Signal[T]).Derive[U any](ctx context.Context, fn func(T) U) *Memo[U]` — memoized derivation bound to `ctx`'s owner.
- `(*Memo[T]).Map[U any](fn func(T) U) Getter[U]` — lazy tracked projection over a memo.
- `(*Memo[T]).Derive[U any](ctx context.Context, fn func(T) U) *Memo[U]` — memoized derivation bound to `ctx`'s owner.
- `(*Store[T]).Select[U any](ctx context.Context, get func(T) U) *Memo[U]` — memoized field projection over a store record.
- `(*KeyedList[K, T]).MapSlice[U any](ctx context.Context, fn func(T) U) *Memo[[]U]` — zero-copy version-tracked slice mapping over a keyed list.

### 2. `rpc` Native `encoding/json/v2` Codec (`(!js || !wasm) && fwexp && go1.27`)

Switches server-side RPC JSON marshaling and unmarshaling to Go 1.27's native `encoding/json/v2` via `JSONv2Codec` and reports activation with `rpc.UsingJSONv2() bool`. Because it is constrained to `!js || !wasm`, Wasm client bundles remain completely unaffected and keep `GOEXPERIMENT=nojsonv2` in `fw build --profile release`.

### 3. `app` RFC 9562 `uuid.NewV7()` Request/Correlation IDs (`(!js || !wasm) && fwexp && go1.27`)

Generates time-ordered, sortable RFC 9562 UUIDv7 values for `X-FW-Request-ID` correlation headers using Go 1.27's stdlib `uuid.NewV7()`. Inspect activation at runtime with `app.UsingUUIDv7RequestIDs() bool`.

### 4. `auth` FIPS 204 `crypto/mldsa` Post-Quantum Signer (`(!js || !wasm) && fwexp && go1.27`)

Provides post-quantum digital signatures using Go 1.27's standard library `crypto/mldsa` across all three FIPS 204 parameter sets:

- `NewMLDSASigner()` (defaults to ML-DSA-65, NIST Level 3)
- `NewMLDSASigner44()` (NIST Level 2)
- `NewMLDSASigner65()` (NIST Level 3)
- `NewMLDSASigner87()` (NIST Level 5)
- `NewMLDSASignerFromSeed(params mldsa.Parameters, seed []byte)`
- `(*MLDSASigner).Sign`, `(*MLDSASigner).SignDeterministic`, `(*MLDSASigner).Verify`, `(*MLDSASigner).PublicKeyBytes`
- `VerifyMLDSA(params mldsa.Parameters, pubKeyBytes, message, sig []byte)`

### 5. `auth` `runtime/secret` Forward-Secrecy Zeroization (`(!js || !wasm) && fwexp && goexperiment.runtimesecret`)

Wraps cryptographic AES-GCM cookie operations in `runtime/secret.Do(...)` so registers, stack slots, and temporary heap allocations used for secret key material are wiped automatically after execution. Check availability via `auth.SecretZeroizationEnabled() bool`.

### 6. `GOEXPERIMENT=simd` (`fw build --simd`)

Enables opt-in `simd/archsimd` acceleration kernels in `internal/simdfast` for HTML escaping scans, CSS/URL byte scanning, and numeric reductions across ARM64 NEON, AMD64 AVX2, and WebAssembly `simd128` (automatically adding `--enable-simd` to Binaryen `wasm-opt`). Default builds continue to use portable scalar code.

### 7. Go 1.28 Preview Readiness

GoWebFrameWerks stays ready for upcoming Go 1.28 language and runtime improvements:

- Compatible with inferred composite literals (`{}`) in future Go 1.28 code without breaking Go 1.25 syntax in the repository.
- Clean of legacy `string(int)` conversions flagged by stricter Go 1.28 checks.
- Ready to adopt native SIMD standard library APIs once graduated out of `GOEXPERIMENT=simd`.

## CI Coverage

The `experimental-go-apis` job in [`.github/workflows/ci.yml`](../.github/workflows/ci.yml) runs on `ubuntu-latest` with Go `stable` on every pull request and push to `main`:

- `go test -tags fwexp -count=1 ./rx/... ./rpc/... ./auth/... ./app/...`
- `GOOS=js GOARCH=wasm go build -tags fwexp ./rx/... ./rpc/... ./auth/... ./app/...`
- `GOEXPERIMENT=runtimesecret go test -tags fwexp -count=1 ./auth/...`

Because experimental files carry `go1.27` / `goexperiment.runtimesecret` build constraints, passing `-tags fwexp` on Go 1.25 or Go 1.26 compiles cleanly as a no-op without breaking older toolchains.

## Stability Guarantee

APIs gated behind `-tags fwexp` are **experimental (Tier-3 / pre-freeze)** and may evolve before Go 1.28 GA or GoWebFrameWerks `v2.0.0`. Default builds without `-tags fwexp` remain 100% frozen Tier-1 Go 1.25.0 compatible under the SemVer contract documented in [`COMPATIBILITY.md`](../COMPATIBILITY.md).
