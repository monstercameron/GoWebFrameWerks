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

## Status of the end-to-end acceptance (#97)

The acceptance test in #97 has four steps. Each step is split into claims
below. Each claim names the test or run that proves it. "Pass" means the test
ran in this checkout, or the run was done here by hand (marked "local run").
Nothing here has passed on GitHub Actions yet.

Commands assume the repository root. The `cmd/fw` module is a separate Go
module, so its tests use `go test -C cmd/fw`.

| # | Claim | Proof | How to run | Result |
|---|-------|-------|------------|--------|
| 1.1 | A clean consumer generates the feed | `TestScaffoldFeedTemplateBuildsNativeAndWasm` (generates, builds, runs the generated tests, builds the Wasm client, checks a contract edit) | `go test -C cmd/fw ./internal/tools -run TestScaffoldFeed` | Pass. It adds a test-only `replace` to this checkout. |
| 1.2 | The page renders on the server and hydrates in a browser | `scripts/downstream/browser -scenario feed` | start a generated server, then `go run ./scripts/downstream/browser -scenario feed -chrome PATH -base URL -token TOKEN` | Pass, local run. Hydrated, two server-rendered nodes kept, no page problems. |
| 1.3 | Sign in: the page and RPC need the session | `TestFeedPagesAndRPCNeedTheSession`, `scripts/downstream/feed-smoke.sh` | the scaffold test above; `bash scripts/downstream/feed-smoke.sh BASE TOKEN` | Pass. Test and local run: 401 without the session, 204 with it. |
| 1.4 | The browser reads and publishes through the Wasm client | `scripts/downstream/browser -scenario feed` | as 1.2 | Pass, local run. The grpc-ws tunnel is checked by claim 4.3 and the cancel run, not here. |
| 1.5 | The same service is called from a native client | generated `cmd/feedctl`, run by the feed job in `.github/workflows/downstream-compat.yml` | `FEED_URL=URL FEED_TOKEN=TOKEN go run ./cmd/feedctl "text"` in a generated app | Pass, local run. Not yet run on GitHub. No Go test runs the binary. |
| 2.1 | A stale streamed result is rejected after an edit (Werks part) | `TestCancelInsideCallback`, `TestStreamFeedOutcomes` (messages after a cancel or end are not delivered) | `go test ./rpc -run 'TestCancelInsideCallback\|TestStreamFeedOutcomes'` | Pass. The decision to reject belongs to the form. |
| 2.2 | A Widgets form streams, takes edits, rejects stale output, undoes and reviews | none here | none | Open. Widgets owns the form. |
| 2.3 | A read-only delegated caller cannot publish | none | none | Open. The feed has one operator role for status only. Wire owns delegation. |
| 3.1 | Approve a post, then resume on the other instance | `TestReconnectToSecondInstanceResumesAfterApplicationCursor` (two Werks servers) | `go test ./rpc/grpcws -run TestReconnectToSecondInstance` | Pass at the Werks level. The feed's store is in process memory, so the feed itself is not proven. |
| 3.2 | A retry after a lost reply commits once | `TestFeedPublishRetryCommitsOnce` (same `Idempotency-Key` twice gives one post; a new key still publishes) | run the scaffold test above | Pass. Mutation check: without the idempotency middleware the test fails with the post listed twice. Per process only. |
| 3.3 | One committed post, one event, one job | none | none | Open. The template has no event or job. Wire owns durable storage and jobs. |
| 3.4 | SSR, RPC and the selected tool enforce the same checks | `TestFeedPagesAndRPCNeedTheSession` covers SSR and RPC. The tool example is disabled in `shared/fw_tools_gen.go`. | the scaffold test above | SSR and RPC pass. The tool is open: no tool runtime exists. Wire owns agent tools. |
| 4.1 | Drain and roll both instances | `TestDrain` (`rpc/grpcws`, checks goroutines settle); `TestShutdownRefusesNewRequests` (feed: 503 after shutdown) | `go test ./rpc/grpcws -run 'TestDrain$'`; the scaffold test | Pass for drain in one process. Rolling two live instances is open. It needs a deployment. |
| 4.2 | Recover from a cursor | `TestSubscribeResume`, `TestDuplicateWindow`, `TestReconnectToSecondInstanceResumesAfterApplicationCursor` | `go test ./rpc -run 'TestSubscribeResume\|TestDuplicateWindow'` | Pass at the Werks level. |
| 4.3 | An old client keeps working with the new server | `TestWasmClientPreviousReleaseCompatibility` (Node.js, grpc-ws tunnel, v1.19.0 against the current tree: messages, cancel, drain) | `go test ./rpc/grpcws -run TestWasmClientPreviousReleaseCompatibility` (set `FW_REQUIRE_RELEASE_COMPAT=1` to fail instead of skip) | Pass, three pairs. Not a browser tab on a previous feed build. That stays open. |
| 4.4 | No leaked workers | `TestDrain` (`assertSettled`) | as 4.1 | Pass for the Werks server. The feed has no streams, so no feed-level test was added. |
| 4.5 | Save the trace and the tested version tuple, with sensitive content removed | the feed job writes `browser.json`, `cancel.json`, `feedctl.txt` and the tuple to the job summary | `Downstream Compatibility` workflow | Open. No run on GitHub yet. No redaction rule or test exists. The only credential is a fixed CI value (`downstream-ci-token`), and the local outputs do not contain it. |
| #94 | Subprotocol agreement on the handshake | `TestSubprotocolServerSelection`, `TestNativeClientRequiresSelectedSubprotocol` | `go test ./rpc/grpcws -run 'TestSubprotocolServerSelection\|TestNativeClientRequiresSelectedSubprotocol'` | Pass. RFC 8441 (Extended CONNECT) is open, see below. |

### Local runs in this pass

These were run by hand, not in CI. The feed used the published Widgets and Wire
versions that `fw new --template=feed` pins, with this Werks checkout through a
`go.work` file. The server ran on a free local port.

- `fw new app --template=feed`, `go mod tidy`, `fw build`, server and Wasm build: ok.
- `feed-smoke.sh`: seven checks ok (health, 401, 204, SSR, list, publish, list after publish).
- `browser -scenario feed`: passed.
- `streamcancel` with `browser -scenario cancel`: passed. The page selected `grpc-ws.v1`. The lane does not record which HTTP version carried the socket.
- `feedctl`: published a post and listed it.

### Still open, and why

- **Shared state across instances (3.1, 3.2, 3.3, 4.1).** The starter server keeps posts in memory, so two copies do not share data. The fix is Wire's SQL provider with a shared database, plus a shared idempotency store. Wire owns both, and Wire has no runtime yet.
- **Delegated read-only callers and agent tools (2.3, 3.4).** The feed has no principal model beyond the status operator. Wire owns delegation and tool exposure.
- **Widgets form behaviour (2.2).** Streaming, edit-while-streaming, undo and review are Widgets features. Widgets needs its own form test against a deterministic stream.
- **Real browser on an old build (4.3).** The current compatibility test uses Node.js. A real tab needs a generated app built from a previous tag, driven in Chrome. It is not done here.
- **Rolling deployment (4.1).** Needs a deployment with two live instances. Only one process was run here.
- **Trace and redaction (4.5).** No rule defines what is sensitive, and no test checks the summary. The first GitHub run must be checked before any claim is made.
- **RFC 8441 (#94).** The lane does not prove Extended CONNECT. That needs a browser and an ingress that support it.
- **GitHub runs.** The `feed` job, including the new feedctl step, has not run on GitHub. Until it passes, no compatibility claim is made.

### Changes in this pass

- `fw new --template=feed` publishes through an idempotency middleware keyed by `Idempotency-Key`. The store is per process.
- The generated server's tests cover the session gate for the page, a query and an action, and a retried publish.
- The feed downstream job calls `cmd/feedctl` after the native smoke test, and it fails unless the new post is listed.

## Related Widgets work

The existing Widgets issues #82 (typed input recovery), #65 (editing
shortcuts), #69 and #22 (testkit), #32 (type-aware migrations), and #34
(general scaffolding) retain their original scope. This roadmap does not
redefine them.
