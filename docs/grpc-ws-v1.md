# grpc-ws.v1 tunnel

This document describes the current `rpc/grpcws` wire and HTTP behavior. The
WebSocket subprotocol is `grpc-ws.v1`; it can use HTTP/1.1 WebSocket Upgrade or
RFC 8441 Extended CONNECT over HTTP/2.

## Binary frames

Each WebSocket binary message contains one tunnel frame. The fixed 10-byte
header is `streamID:uint32 BE | type:uint8 | flags:uint8 | payloadLength:uint32
BE`, followed by exactly `payloadLength` bytes. Stream IDs are nonzero for
stream frames. Types are OPEN=1, DATA=2, HALF_CLOSE=3, TRAILERS=4, RESET=5.
DATA payloads carry standard gRPC LPM records: compression flag (0 or 1),
four-byte big-endian message length, then message bytes. Metadata and trailers
are encoded by the package's length-prefixed metadata codec; status trailers
carry the canonical gRPC code and message. Frame flag bits are currently
preserved by the decoder and have no defined semantics.

The default maximum message and per-stream receive queue are each 4 MiB; the
default active-stream limit is 128. Configured frame/message limits apply at
the decoder and stream layer. A malformed frame, invalid transition, queue
overflow, or oversized payload fails the affected stream where possible;
connection-level WebSocket/protocol failures terminate the connection.

## Stream lifecycle

OPEN creates a stream and carries its initial metadata. DATA is valid while
the sending side is open. HALF_CLOSE ends only the sender's DATA direction;
the peer may continue sending until it half-closes or sends TRAILERS. TRAILERS
end the RPC and report final status. RESET aborts the stream with a status
payload. Frames for unknown streams, duplicate OPEN, DATA after half-close,
or terminal frames after completion are invalid. There is no tunnel-level
deadline frame: deadlines are conveyed as gRPC metadata and enforced from the
request context. Cancellation resets the stream; connection close terminates
all remaining streams. A transport failure may prevent delivery of trailers.

## Subprotocol selection

The native client offers exactly `grpc-ws.v1`. A server accepts that token,
selects it in the 101 response, rejects a nonempty offer without that token,
and currently accepts an omitted offer but omits the response selection. The
native and browser clients both require the response to select `grpc-ws.v1`
and reject an omitted or different selection, so an omitted offer is a
server-side compatibility path only, not a supported client negotiation.

HTTP/1.1 GET + Upgrade + 101 remains the default. On Go 1.28, `Server` and
`UpstreamProxy` accept RFC 8441 Extended CONNECT when the owning
`http.Server` enables `HTTP2Config.EnableConnectProtocol`. The handler checks
HTTP/2 CONNECT, `:protocol=websocket`, same-origin policy and the `grpc-ws.v1`
offer before returning HTTP 200 with the selected subprotocol. The HTTP/2
stream carries the same WebSocket frames and is included in drain tracking.

Native Go callers can opt in with `grpcws.Dial(ctx, url,
grpcws.WithExtendedConnect(true))`. This option requires Go 1.28 or newer and a
TLS HTTP/2 endpoint that advertises Extended CONNECT. It errors when HTTP/2 or
the `grpc-ws.v1` selection is absent; it never retries as HTTP/1.1. The default
`Dial` call and browser client behavior remain unchanged. Toolchains before
Go 1.28 continue to build the package, but return an explicit error if native
Extended CONNECT is selected.

The [browser probe](../rpc/grpcws/browserprobe/) drives an installed Chromium
through a TLS HTTP/2 `UpstreamProxy` to a backend. It runs the same messaging,
cancellation and drain fixtures in two lanes: `extended-connect`, where the
endpoint advertises `SETTINGS_ENABLE_CONNECT_PROTOCOL`, and `upgrade`, where the
endpoint is HTTP/1.1 only. Each lane passes only when its browser-to-edge hop
has the protocol it names: HTTP/2 `CONNECT` with `:protocol=websocket`, or
HTTP/1.1 `GET` with `Upgrade: websocket`. An HTTP/1.1 fallback in the first
lane fails it. The proxy-to-backend hop must be HTTP/2 gRPC `POST`, and Chromium's
NetLog must contain a HEADERS frame with `:protocol=websocket` in the first lane.

Run it from the repository root with Go 1.28 and a Chromium binary:

```
FW_CHROME=/usr/bin/google-chrome-stable GOTOOLCHAIN=go1.28rc1 go run ./rpc/grpcws/browserprobe
```

The probe needs no npm packages. It prints one JSON object per lane with each
observed hop, the page's fixture results and the NetLog count. Recorded run:
Chromium 159.0.8154.112, Go 1.28rc1, linux/arm64, both lanes passed. The
`extended-connect` lane recorded 6 NetLog `:protocol` headers. The
`upgrade` lane recorded none, as expected. The proxy-to-backend hop used HTTP/2 in both.

Go source evidence, taken from the 1.27.5 and 1.28rc1 trees: in Go 1.27.5,
`net/http/internal/http2` keeps `disableExtendedConnectProtocol = true` and
advertises no `ENABLE_CONNECT_PROTOCOL` setting unless the process starts with
`GODEBUG=http2xconnect=1`. That is a process-wide switch read at init, with no
per-server API. Go 1.28rc1 adds the public `http.HTTP2Config.EnableConnectProtocol`
for each server and passes `:protocol` through to the handler. The client
transport sends `:protocol` when a request carries that header and waits for
the peer's setting. Go 1.28 therefore supports the server and client paths
used here. Before 1.28, Werks builds the Upgrade path only, and the native
Extended CONNECT dial returns an explicit error.

Extended CONNECT support depends on the selected browser and every ingress or
proxy hop. Each hop must advertise and preserve RFC 8441; TLS termination must
be configured for HTTP/2. Browsers can choose HTTP/1.1 Upgrade when an endpoint
does not advertise the extension. The probe records that case as a failure,
even if the WebSocket RPC itself succeeds. Go builds older than 1.28 can serve
and dial the existing Upgrade path only. Validate the exact browser, Go and
ingress versions deployed; success on one pair does not establish support for
another.

Go's `GODEBUG=http2server=0` and `GODEBUG=http2client=0` disable the HTTP/2
server and client respectively, so either setting prevents this path. They do
not enable Extended CONNECT; configure `HTTP2Config.EnableConnectProtocol` on
the server and use a Go 1.28 client instead.

`TestExtendedConnectServerRoundTrip` and
`TestExtendedConnectNativeClientRoundTrip` exercise TLS HTTP/2 Extended
CONNECT. No third-party ingress was tested. The only ingress is the in-repo
`UpstreamProxy`. `TestDrain` runs the same messaging, cancellation and drain scenarios
over both Upgrade and Extended CONNECT for the server and proxy.

## Client inventory <!-- fw:history -->

Each client below was checked in source at this tree, the `v1.19.0` tag, and
the Wire `v0.3.0` and Widgets `v0.15.3` tags. Widgets has no tunnel client.

| Client | Source | Offers | Notes |
| --- | --- | --- | --- |
| Native `Dial` | `rpc/grpcws/conn_native.go`, `client.go` | `grpc-ws.v1` over HTTP/1.1 Upgrade by default | `WithExtendedConnect(true)` selects RFC 8441 on Go 1.28. It never falls back to HTTP/1.1, and it rejects a 101 or 200 response that omits `grpc-ws.v1`. |
| Wasm `Dial` | `rpc/grpcws/conn_wasm.go` | `grpc-ws.v1` through the browser `WebSocket` | Rejects a response that does not select `grpc-ws.v1`. It returns an error for Extended CONNECT. |
| Browser page | `rpc/grpcws/browserprobe/page.html` | `grpc-ws.v1` through the browser `WebSocket` | Speaks the frames directly from JavaScript. It is a probe, not a library client. |
| `UpstreamProxy` | `rpc/grpcws/proxy_native.go` | Browser edge only. It calls the backend with gRPC over HTTP/2 POST. | Accepts Extended CONNECT on the edge when the owning server enables it. |
| Wire `interop/ingress/browserwasm` | Wire `v0.3.0` | Wasm `Dial` to `wss://.../ws` | Runs in Wire's own interop harness. Not run here. |
| Wire `interop/native`, `interop/ingress` | Wire `v0.3.0` | Native `Dial` and `UpstreamProxy`; its own Extended CONNECT ingress | Wire's ingress is third-party code to this repository. Not run here, and not installed here. |

## Previous-release Wasm compatibility <!-- fw:history -->

`TestWasmClientPreviousReleaseCompatibility` builds the `v1.19.0` server and
Wasm client from the local git objects at test time. It does not commit
binaries. It runs each combination of previous and current server and Wasm
client over the upgrade tunnel. The Wasm client runs under Node.js, whose
`WebSocket` global is the one the Wasm client uses. The test runs messaging
(a unary echo), cancellation (a server stream reset by the client), and drain
(an in-flight stream that finishes during `Drain`, followed by a refused new
connection). It skips with a message when the tag, git, Node.js or the Go root
is missing. Set `FW_REQUIRE_RELEASE_COMPAT=1` to fail instead. The `test-native`
job in `.github/workflows/ci.yml` sets that variable and fetches full history.

This test does not use Chrome, and it does not cover the Extended CONNECT path.
The browser probe above covers Chromium over Extended CONNECT.

## Ingress captured

Only the in-repo `grpcws.UpstreamProxy` was captured. No third-party ingress was
installed, configured or tested. Wire's `interop/ingress` contains its own
Extended CONNECT ingress, and its results are not evidence for this tree.

## Golden vectors

| Frame | Header and payload (hex) |
| --- | --- |
| empty OPEN stream 1 | `00000001010000000000` |
| DATA stream `0x01020304`, flags 2, payload `00ff` | `0102030402020000000200ff` |
| HALF_CLOSE stream 7 | `00000007030000000000` |
| TRAILERS stream 9, four zero bytes | `0000000904000000000400000000` |
| RESET stream 11, status 1 | `0000000b05000000000400000001` |

These vectors and decoder fuzz seeds are maintained in `wire_vectors_test.go`
and `wire_frames_fuzz_test.go`.
