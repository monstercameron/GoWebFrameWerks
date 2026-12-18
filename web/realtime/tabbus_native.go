//go:build !js || !wasm

package realtime

import "context"

type tabBusPlatform struct {
	bus *BroadcastBus
}

func (b *TabBus[T]) initPlatform(ctx context.Context, channel string) {
	hub := BroadcastHubFromContext(ctx)
	if hub == nil {
		hub = defaultHub
	}
	bus, err := OpenChannelWithHub(ctx, hub, channel)
	if err != nil {
		b.transport = TabTransportMemory
		return
	}
	bus.OnMessage(func(raw []byte) {
		b.handleIncomingRaw(raw)
	})
	b.platform.bus = bus
	b.transport = TabTransportBroadcast
}

func (b *TabBus[T]) sendPlatform(raw []byte) error {
	b.mu.Lock()
	closed := b.closed
	bus := b.platform.bus
	b.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if bus == nil {
		return nil
	}
	return bus.Post(raw)
}

func (b *TabBus[T]) closePlatform() {
	b.mu.Lock()
	bus := b.platform.bus
	b.platform.bus = nil
	b.mu.Unlock()

	if bus != nil {
		_ = bus.Close()
	}
}
