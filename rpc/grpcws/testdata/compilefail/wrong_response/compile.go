package wrongresponse

import "github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"

func invalid(method grpcws.Method[string, string]) grpcws.Method[string, int] {
	return method
}
