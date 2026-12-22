//go:build !js || !wasm

package app

import "github.com/monstercameron/GoWebFrameWerks/internal/clientmount"

func init() {
	clientmount.Register(func(app any) clientmount.Config {
		a, _ := app.(*App)
		if a == nil {
			return clientmount.Config{}
		}
		return a.clientConfig()
	})
}
