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
native client tolerates an omitted response selection for compatibility, but
rejects a different selected token. The browser client requires the browser's
selected protocol to equal `grpc-ws.v1`; therefore an omitted offer is not a
supported browser negotiation. New clients should offer the token and require
the matching selection.

The handshake is HTTP/1.1 GET + Upgrade + 101. RFC 8441 Extended CONNECT is a
separate transport. Go's current standard library does not provide a portable
WebSocket Extended CONNECT client/server API for the framework's minimum Go
version; a Go 1.28 evaluation must be isolated and must verify negotiated
HTTP/2 on every hop. Browser, proxy, ingress, and Go support vary, so ordinary
Upgrade or HTTP/1.1 fallback is not evidence of Extended CONNECT success.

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
