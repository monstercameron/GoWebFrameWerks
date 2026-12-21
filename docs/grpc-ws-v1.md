# grpc-ws.v1 tunnel

This document describes the current `rpc/grpcws` wire and HTTP behavior. The
WebSocket subprotocol is `grpc-ws.v1`; this is an HTTP/1.1 WebSocket Upgrade
protocol and does not imply HTTP/2 Extended CONNECT.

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

The compatibility handshake is HTTP/1.1 GET + Upgrade + 101. On Go 1.28,
`Server` and `UpstreamProxy` also accept RFC 8441 Extended CONNECT when the
owning `http.Server` enables `HTTP2Config.EnableConnectProtocol`. The handler
checks HTTP/2 CONNECT, `:protocol=websocket`, same-origin policy and the
`grpc-ws.v1` offer before returning HTTP 200 with the selected subprotocol.
The HTTP/2 stream carries the same WebSocket frames and is included in drain
tracking. The Go `Dial` client still uses HTTP/1.1 Upgrade; this server support
does not change the client's transport. Configure and verify each proxy hop
independently. Ordinary Upgrade or HTTP/1.1 fallback is not evidence of
Extended CONNECT success.

`TestExtendedConnectServerRoundTrip` exercises a real TLS HTTP/2 peer with
Extended CONNECT enabled, a typed OPEN/DATA/HALF_CLOSE call, response DATA and
terminal TRAILERS. Go versions before 1.28 can continue building the package;
the test discovers the optional HTTP/2 setting reflectively and fails with a
clear message when the installed runtime cannot enable it.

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
