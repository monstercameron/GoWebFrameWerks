//go:build !js && !go1.28

package grpcws

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func dialExtendedConnect(context.Context, string, dialOptions) (wsConn, error) {
	return nil, errcode.New(errcode.RPCBadRequest, "grpcws: extended CONNECT requires Go 1.28 or newer", nil)
}
