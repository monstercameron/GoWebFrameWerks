//go:build go1.28 && (!js || !wasm)

package main

import "net/http"

// enableExtendedConnect advertises SETTINGS_ENABLE_CONNECT_PROTOCOL on server
// through the public HTTP/2 configuration added in Go 1.28.
func enableExtendedConnect(server *http.Server) error {
	server.HTTP2 = &http.HTTP2Config{EnableConnectProtocol: true}
	return nil
}
