//go:build !js || !wasm

package main

func copyToClipboard(_ string, done func(ok bool)) { done(false) }

func querySelectorCount(string) int { return 0 }

func syncDocumentTheme(string) {}
