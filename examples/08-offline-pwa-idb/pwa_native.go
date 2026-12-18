//go:build !js || !wasm

package offlinepwa

import "github.com/monstercameron/GoWebFrameWerks/web/pwa"

// PWAConfig returns the server-side manifest and service worker configuration.
func PWAConfig() pwa.ServerConfig {
	return pwa.ServerConfig{
		Name:            "GoWebFrameWerks Offline Notes",
		ShortName:       "OfflineNotes",
		StartURL:        "/",
		Display:         "standalone",
		ThemeColor:      "#0f172a",
		BackgroundColor: "#ffffff",
		PrecacheURLs:    []string{"/"},
		BuildHash:       appBuildHash,
	}
}
