package wrongrequest

import (
	"context"
	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

func invalid(c *grpcws.Client, method grpcws.Method[string, string]) {
	_, _ = grpcws.UnaryMethod(context.Background(), c, method, 42)
}
