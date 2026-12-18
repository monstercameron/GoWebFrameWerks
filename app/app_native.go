//go:build !js || !wasm

package app

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

// RPCRegistry returns the application's *rpc.Registry, initializing and storing
// a new Registry in a.rpcProv if none was configured. Implements rpc.Registrar.
func (a *App) RPCRegistry() *rpc.Registry {
	if a == nil {
		return nil
	}
	if reg, ok := a.rpcProv.(*rpc.Registry); ok && reg != nil {
		return reg
	}
	if r, ok := a.rpcProv.(rpc.Registrar); ok {
		if reg := r.RPCRegistry(); reg != nil {
			return reg
		}
	}
	reg := rpc.NewRegistry()
	a.rpcProv = reg
	return reg
}

// Mount is a no-op stub on non-Wasm targets so shared app code compiles cleanly.
func (a *App) Mount(_ string) error {
	return nil
}

// MountContext is a no-op stub on non-Wasm targets so shared app code compiles cleanly.
func (a *App) MountContext(_ context.Context, _ string) error {
	return nil
}
