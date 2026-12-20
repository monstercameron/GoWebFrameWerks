//go:build !js || !wasm

package restaurant

import (
	"log"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
)

func domNodes() int   { return 0 }
func ownerCount() int { return devtools.ActiveOwnerCount() }

func setDocTheme(string) {}

// printPage opens the browser print dialog; there is none outside a browser.
func printPage() {}

// setLocaleCookie has nothing to write outside a browser.
func setLocaleCookie(string) {}

// onPageHide has no page to hide outside a browser.
func onPageHide(func()) {}

// reportCrash records a screen that failed to render. On the server the
// process log is the place an operator looks.
func reportCrash(err error) { log.Printf("restaurant: screen failed: %v", err) }

// markReturning has no cookie jar outside a browser.
func markReturning() {}

// docHidden reports whether the browser tab is in the background; there is no tab here.
func docHidden() bool { return false }

// dialogOpen reports whether a modal dialog is showing; there is no page here.
func dialogOpen() bool { return false }

// focusByTestID has no page to focus a control on.
func focusByTestID(string) bool { return false }
