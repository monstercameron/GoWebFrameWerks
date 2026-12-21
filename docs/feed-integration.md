# Feed integration roadmap

This roadmap tracks a proposed end-to-end integration across GoWebFrameWerks
(Werks), GoWebFrameWidgets (Widgets), and GoWebFrameWire (Wire). It describes
work planned by the linked issues; it is not a claim that the complete feed
flow exists or has passed its acceptance checks.

## Ownership and dependency direction

The dependency direction is one way:

```text
Widgets UI and interaction ──depends on──> Werks reusable RPC/rendering/CLI hooks
Wire deployment, application policy, and providers ──depends on──> Werks hooks
Application-owned Go request/response/event contract ──shared by clients and server
```

Werks owns reusable RPC, rendering, and CLI extension points. Widgets owns
presentation and interaction, including form behavior. Wire owns deployment,
application policy, and provider implementations. The application owns the Go
contract types and shares those types directly across Wasm and native clients;
transport encoding remains an implementation detail. Werks must not depend on
Widgets or Wire, and Widgets must not absorb Wire deployment or provider policy.
Wire remains a design-stage consumer in this sequence.

The feed scaffold is available through `fw new <name> --template=feed`. It
pins released Werks, Widgets, and Wire module versions, generates one shared
typed RPC contract, and includes an accessible Widgets form plus a Wasm
client. Its starter server keeps posts in process memory. It demonstrates the
consumer boundary; it does not claim durable multi-instance delivery,
authentication, delegated access, or production deployment acceptance. Use
Wire's SQL adapters and an explicitly shared database for a multi-instance
deployment.

## Issue sequence and expected Werks surface

Items are ordered as the tracking issue groups them. Each linked issue owns its
acceptance checks. This tracking brief gives issue titles and capability goals,
but does not include the child issues' full specifications. The expectations
below therefore describe the smallest Werks capability implied by the brief;
they do not invent exported names or signatures. Any API listed as expected is
proposed work, not an existing or released API.

### 1. Correctness and reproducible failures

1. **#83 — missing gRPC status.** Expected Werks addition: `rpc/grpcws`
   terminal-status propagation and access for native calls, including failures
   returned after a stream has started.
2. **#84 — concurrent RPC delivery.** Expected Werks addition: correctly
   correlated concurrent calls in the native gRPC/WebSocket RPC transport, so
   replies reach the matching caller.
3. **#85 — consumer regression fixture.** Expected Werks addition: a
   consumer-facing regression fixture for the RPC behavior, usable without
   importing Widgets or Wire.
4. **#86 — stale streamed suggestions.** Expected Werks addition: stream
   delivery, cancellation, or sequencing support sufficient for a consumer to
   detect a suggestion that arrives after a local edit. Widgets owns the
   editing decision and UI.

### 2. Same contract from browser and native clients

5. **#87 — shared typed contract.** Expected Werks addition: RPC transport
   support for application-owned Go request, response, and event types to be
   used directly by browser and native clients.
6. **#88 — independent protobuf interoperability.** Expected Werks addition:
   a protobuf-compatible transport capability for `rpc/grpcws`, validated
   against an independently generated peer.
7. **#89 — per-call policy.** Expected Werks addition: a per-call policy hook
   in the reusable RPC call path, without putting application policy in
   Widgets.
8. **#94 — WebSocket handshake.** Expected Werks addition: handshake support
   or a testable handshake hook for the relevant `rpc/grpcws` hop.

The Go 1.28 Wire experiment stays isolated from Werks' supported compiler
floor. It does not change Werks' root module toolchain requirement.

### 3. Multiple instances and rendering behavior

9. **#90 — subscriber delivery and dependency failures.** Expected Werks
   addition: stream/subscriber behavior that supports independent slow and
   fast consumers and reports dependency failure through the RPC boundary.
10. **#92 — guarded server-rendered routes.** Expected Werks addition: the
    reusable router/SSR integration needed to apply the same guard behavior
    during server rendering.
11. **#91 — rolling restart and loaded Wasm tab.** Expected Werks addition:
    client/server RPC or rendering compatibility hooks needed for an already
    loaded client to recover across a rolling restart.
12. **#93 — reconnect draft safety.** Expected Werks addition: reconnect and
    retry semantics that let the application avoid duplicate writes and keep
    a pending client draft. Widgets remains responsible for draft interaction.

### 4. Repeatable compatibility evidence

13. **#96 — consumer CI.** Expected Werks addition: CLI or test integration
    hooks that let a clean consumer validate against published modules and a
    Wire reference site. The exact CI workflow is consumer-owned.
14. **#95 — compatibility record.** Expected Werks addition: CLI/reporting
    support, if required by the issue, for recording exact tested versions and
    available native, Wasm, browser, and ingress checks. The tracking brief
    does not specify a new API name or output schema.

## End-to-end acceptance

The sequence is complete only after a clean consumer generates the feed,
renders and hydrates it, signs in, reads through the browser tunnel, and calls
the same service natively. A real Widgets form must handle a deterministic
streamed suggestion while the user edits, reject stale output, support local
undo, and allow final review. A delegated read-only caller must not publish.
After one approved post, a second instance must resume and retry after a lost
reply without creating duplicate posts, events, or jobs. SSR, RPC, and the
explicitly selected agent tool must enforce the same resource checks. Both
instances must drain and roll, a loaded tab must remain usable, workers must
not leak, and a sanitized trace plus tested version tuple must be saved.

A successful site build establishes documentation compatibility only. It does
not close runtime acceptance.

## Related Widgets work

The existing Widgets issues #82 (typed input recovery), #65 (editing
shortcuts), #69 and #22 (testkit), #32 (type-aware migrations), and #34
(general scaffolding) retain their original scope. This roadmap does not
redefine them.
