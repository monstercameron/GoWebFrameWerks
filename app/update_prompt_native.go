//go:build !js || !wasm

package app

type platformUpdatePrompt struct{}

func newPlatformUpdatePrompt(_ string) *platformUpdatePrompt {
	return &platformUpdatePrompt{}
}

func dispatchUpdateAvailableEvent(_ BuildUpdateInfo) bool {
	return true
}

func (u *platformUpdatePrompt) show(_ string, _ func()) {}

func (u *platformUpdatePrompt) close() {}

func triggerUpdateReload() {}
