# GoWebFrameWerks Conformance Suites

This directory contains the **Jest-compatible real-browser JS/Wasm conformance suite** adapted from the canonical SolidJS, React, and `@testing-library/react` test suites, paired with the fast Go-native conformance suite in [`testkit/conformance`](../../testkit/conformance).

## 1. Go-Native Conformance Suite (`testkit/conformance/`)

Runs headlessly in pure Go without a browser:

```sh
go test -v -count=1 ./testkit/conformance
```

Covers:
- `solid_reactivity_test.go`: signals, memos (diamond glitch-freedom, lazy pull, early cutoff, dynamic conditional deps, cycle detection, write-guard), effects, LIFO cleanups, cascading owners, batches, DI context, O(1) `Selector[K]`, `Resource`, and `Action` concurrency modes.
- `solid_control_flow_test.go`: `If`/`IfElse`/`Unless`/`Maybe`, `Switch`/`Case`/`CaseAny`/`Default`, `For` + `KeyedList` structural mutations & identity, `ErrorBoundary` isolation & reset, `Suspense` + concurrent `Await`, and `Portal`.
- `react_testing_library_test.go`: accessible Testing-Library queries (`ByRole`, `ByLabel`, `ByText`, `ByTestID`, placeholder & selector `QueryAll`), DOM & event bubbling/`StopPropagation`, controlled forms + `validate.Schema`/`Form`, SSR/hydration round-trip & mismatch recovery (`NewRoot` + `AssertNoLeaks`), and security sanitization.

## 2. Jest-Compatible Browser Suite (`tests/browser/`)

### Build the Wasm test app

```sh
GOOS=js GOARCH=wasm go build -tags production -trimpath -ldflags="-s -w" -o tests/browser/conformance.wasm ./tests/browser/conformance-app
```

(Also ensure `wasm_exec.js` from `$(go env GOROOT)/lib/wasm/wasm_exec.js` is copied next to `conformance.wasm` — `solid-react.test.mjs` auto-copies and builds both if missing.)

### Run with the zero-dependency Jest-compatible runner

```sh
node --experimental-vm-modules tests/browser/run-jest.mjs
```

Or via `npm test` inside `tests/browser/`:

```sh
cd tests/browser
npm test
```

### Run with upstream Jest (optional)

If you install `jest` (`npm install` in `tests/browser/`):

```sh
cd tests/browser
npx jest
```
