//go:build !js || !wasm

package main

func querySelectorCount(string) int { return 0 }

func syncDocumentTheme(string) {}
