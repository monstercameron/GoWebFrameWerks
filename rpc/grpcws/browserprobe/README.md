# grpcws Chromium Extended CONNECT probe

This isolated Playwright package starts a Go 1.28 TLS HTTP/2 proxy with a TLS
HTTP/2 upstream, then uses Chromium's browser `WebSocket` API to make an RPC.
The probe succeeds only when it observes both:

- Chromium → edge: HTTP/2 `CONNECT`, `:protocol=websocket`, and selected
  `grpc-ws.v1`.
- Proxy → backend: HTTP/2 `POST` to the gRPC method.

It reports the two hops as JSON. A successful RPC over HTTP/1.1 Upgrade does
not pass the check.

Run `npm ci`, `npx playwright install chromium`, then `npm run probe`. The Go
toolchain is set to `go1.28rc1` for the probe build because Extended CONNECT is
not exposed by older Go server APIs. Set `PLAYWRIGHT_CHROMIUM_EXECUTABLE` to
test an existing Chromium build. The probe uses a temporary Go executable and
removes it when finished.

Browser support does not imply ingress support. A deployed ingress must
advertise RFC 8441 to Chromium and carry Extended CONNECT on each hop that
needs WebSockets over HTTP/2. The result is specific to the tested Chromium,
Go and proxy versions; repeat it against the production ingress and its TLS
configuration.
