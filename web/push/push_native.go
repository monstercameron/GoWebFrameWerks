//go:build !js || !wasm

package push

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"sync"
)

type clientControllerCtxKey struct{}

// ClientController provides injectable client PushManager state for isolated
// native unit and testkit tests.
type ClientController struct {
	mu        sync.Mutex
	supported bool
	denied    bool
	sub       *PushSubscription
}

var (
	defaultSupportedMu sync.RWMutex
	defaultSupported   bool
)

// NewClientController creates a new isolated native ClientController with
// Web Push support enabled for testing.
func NewClientController() *ClientController {
	return &ClientController{supported: true}
}

// WithClientController attaches c to ctx for native Subscribe, GetSubscription,
// and Unsubscribe calls.
func WithClientController(ctx context.Context, c *ClientController) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, clientControllerCtxKey{}, c)
}

func clientControllerFromContext(ctx context.Context) *ClientController {
	if ctx != nil {
		if c, ok := ctx.Value(clientControllerCtxKey{}).(*ClientController); ok && c != nil {
			return c
		}
	}
	return nil
}

// SetNativeSupported sets the return value of Supported() on native builds
// (primarily for unit tests).
func SetNativeSupported(supported bool) {
	defaultSupportedMu.Lock()
	defaultSupported = supported
	defaultSupportedMu.Unlock()
}

// SetSupported configures whether PushManager is reported as supported on this controller.
func (c *ClientController) SetSupported(supported bool) {
	c.mu.Lock()
	c.supported = supported
	c.mu.Unlock()
}

// SetDenied configures whether Subscribe returns ErrPushDenied.
func (c *ClientController) SetDenied(denied bool) {
	c.mu.Lock()
	c.denied = denied
	c.mu.Unlock()
}

// SetSubscription installs a specific PushSubscription on this controller.
func (c *ClientController) SetSubscription(sub *PushSubscription) {
	c.mu.Lock()
	if sub == nil {
		c.sub = nil
	} else {
		cp := *sub
		c.sub = &cp
	}
	c.mu.Unlock()
}

// Supported reports whether Web Push is supported in the current native runtime
// (false by default unless overridden via SetNativeSupported).
func Supported() bool {
	defaultSupportedMu.RLock()
	v := defaultSupported
	defaultSupportedMu.RUnlock()
	return v
}

// Subscribe creates or returns a simulated PushSubscription when a
// ClientController is attached to ctx; otherwise it returns ErrPushUnsupported
// (after validating ctx and vapidPublicKeyBase64URL).
func Subscribe(ctx context.Context, vapidPublicKeyBase64URL string) (*PushSubscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := decodeVAPIDPublicKey(vapidPublicKeyBase64URL); err != nil {
		return nil, err
	}
	ctrl := clientControllerFromContext(ctx)
	if ctrl == nil {
		return nil, ErrPushUnsupported
	}

	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if !ctrl.supported {
		return nil, ErrPushUnsupported
	}
	if ctrl.denied {
		return nil, ErrPushDenied
	}
	if ctrl.sub == nil {
		priv, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		auth := make([]byte, 16)
		if _, err := rand.Read(auth); err != nil {
			return nil, err
		}
		ctrl.sub = &PushSubscription{
			Endpoint: "https://push.example.test/v1/" + encodeBase64URL(auth),
			P256DH:   encodeBase64URL(priv.PublicKey().Bytes()),
			Auth:     encodeBase64URL(auth),
		}
	}
	cp := *ctrl.sub
	return &cp, nil
}

// GetSubscription returns the active PushSubscription from the native
// ClientController attached to ctx, or ErrPushUnsupported when unavailable.
func GetSubscription(ctx context.Context) (*PushSubscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctrl := clientControllerFromContext(ctx)
	if ctrl == nil {
		return nil, ErrPushUnsupported
	}
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if !ctrl.supported {
		return nil, ErrPushUnsupported
	}
	if ctrl.sub == nil {
		return nil, nil
	}
	cp := *ctrl.sub
	return &cp, nil
}

// Unsubscribe clears the active PushSubscription on the native ClientController
// attached to ctx.
func Unsubscribe(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	ctrl := clientControllerFromContext(ctx)
	if ctrl == nil {
		return false, ErrPushUnsupported
	}
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if !ctrl.supported {
		return false, ErrPushUnsupported
	}
	if ctrl.sub == nil {
		return false, nil
	}
	ctrl.sub = nil
	return true, nil
}
