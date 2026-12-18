// Package conformance contains cross-ecosystem behavioral conformance test
// suites that verify GoWebFrameWerks against upstream reference semantics and
// the normative contracts in spec.md.
//
// The test suite is organized into three groups:
//
//   - SolidJS reactivity conformance (solid_reactivity_test.go): signals,
//     glitch-free diamond memos, deferred effects, intrusive Owner disposal
//     and scoped context DI, O(1) Selector fanout, and async Resource/Action
//     cancellation semantics (spec.md reactivity contract).
//   - SolidJS control-flow conformance (solid_control_flow_test.go): lazy
//     h.If/h.IfElse/h.Unless/h.Maybe mounting and disposal, h.Switch branching,
//     keyed h.For/rx.KeyedList LIS minimal DOM moves, h.ErrorBoundary,
//     h.Suspense, and h.Portal behavior (spec.md view & control-flow contract).
//   - React and @testing-library/react conformance
//     (react_testing_library_test.go): accessible queries (ByRole, ByLabel,
//     ByTestID, ByText), controlled form bindings and validate.Schema/Form
//     synchronization, SSR/hydration round-trip and mismatch recovery, leak
//     assertions, and URL/HTML/attribute XSS sanitization guarantees (spec.md
//     SSR, testing, and security contracts).
package conformance
