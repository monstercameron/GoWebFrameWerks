//go:build !js || !wasm

package main

func copyToClipboard(string) {}

func querySelectorCount(string) int { return 0 }

func syncDocumentTheme(string) {}
