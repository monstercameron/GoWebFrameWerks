// Package db provides a zero-codegen, zero-reflection, compile-time typed
// database/sql query layer that bridges SQL queries directly into GoWebFrameWerks
// typed RPC contracts (rpc.QueryDef / rpc.ActionDef) on native server builds.
//
// On GOOS=js GOARCH=wasm builds, this package intentionally compiles as an empty
// stub so database/sql is never pulled into browser WebAssembly bundles.
package db
