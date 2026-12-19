//go:build !js || !wasm

// Package rpcssr provides end-to-end integration tests covering rpc Query,
// Action, and Stream procedures inside SSR Suspense, streaming SSR, client
// hydration, optimistic updates, tag invalidation, stream resumption, and
// CSRF enforcement.
package rpcssr
