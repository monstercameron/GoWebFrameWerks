//go:build js && wasm

package rx

// SSR boot recording is server-only; the client build keeps these as no-ops so
// no encoder closure or Runtime state is retained.

func bootEncoder[T any](*resourceConfig[T]) func(T) ([]byte, error) { return nil }

func (r *Resource[T]) recordBoot(T) {}

func (r *Resource[T]) forgetBoot() {}

func (rt *Runtime) enableBootRecording() {}

func (rt *Runtime) drainBootRecords() map[string][]byte { return nil }
