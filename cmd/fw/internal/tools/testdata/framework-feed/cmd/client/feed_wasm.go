//go:build js && wasm

package main

// Browser bindings consume the same shared contract used by the server.
type FeedClient interface {
	List() ([]shared.Item, error)
	Publish(shared.Publish) (shared.Item, error)
}
