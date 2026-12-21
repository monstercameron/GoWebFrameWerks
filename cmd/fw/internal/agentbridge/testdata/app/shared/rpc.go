package shared

import "github.com/monstercameron/GoWebFrameWerks/rpc"

// Greeting is the reply of the hello procedure.
type Greeting struct {
	Message string `json:"message"`
}

// HelloRequest names who to greet.
type HelloRequest struct {
	Name string `json:"name"`
}

// Registry holds the fixture's procedures.
var Registry = rpc.NewRegistry()

// Hello greets a name.
var Hello = rpc.Query[HelloRequest, Greeting](Registry, "hello")
