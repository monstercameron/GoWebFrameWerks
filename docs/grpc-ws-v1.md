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

The [browser probe](../rpc/grpcws/browserprobe/) runs a Chromium WebSocket
through a TLS HTTP/2 `UpstreamProxy` and checks a complete RPC. It records the
browser-to-edge handshake and proxy-to-backend request separately. The test
passes only when the first hop is HTTP/2 CONNECT with
`:protocol=websocket` and the second is an HTTP/2 gRPC POST. Run it with
`npm ci` and `npm run probe` from that directory after
`npx playwright install chromium`. Set `PLAYWRIGHT_CHROMIUM_EXECUTABLE` to
probe a separately installed Chromium build.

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
CONNECT. `TestDrain` runs the same messaging, cancellation and drain scenarios
over both Upgrade and Extended CONNECT for the server and proxy.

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
