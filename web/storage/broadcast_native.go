//go:build !js || !wasm

package storage

import "context"

type channelPlatform struct{}

// OpenChannel opens a cross-tab BroadcastChannel bound to ctx and its BroadcastHub.
// Returns ErrInvalidKey if name is empty.
func OpenChannel(ctx context.Context, name string) (*Channel, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if name == "" {
		return nil, ErrInvalidKey
	}
	hub := broadcastHubFromContext(ctx)
	ch := &Channel{
		name: name,
		hub:  hub,
	}
	hub.register(ch)
	registerChannelCleanup(ctx, ch)
	return ch, nil
}

func (c *Channel) postImpl(msg string) error {
	c.mu.Lock()
	hub := c.hub
	closed := c.closed
	c.mu.Unlock()
	if closed || hub == nil {
		return ErrChannelClosed
	}
	hub.post(c, msg)
	return nil
}

func (c *Channel) closePlatform() {}
