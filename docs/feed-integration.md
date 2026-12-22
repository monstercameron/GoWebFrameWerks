# Feed integration

This page records what has been proven about one feed built on GoWebFrameWerks
(Werks), GoWebFrameWidgets (Widgets) and GoWebFrameWire (Wire), and what is
still open. The tracking issue is #97.

## Ownership and dependency direction

The dependency direction is one way:

```text
Widgets UI and interaction ──depends on──> Werks reusable RPC/rendering/CLI hooks
Wire deployment, application policy, and providers ──depends on──> Werks hooks
Application-owned Go request/response/event contract ──shared by clients and server
```

Werks owns reusable RPC, rendering, and CLI extension points. Widgets owns
presentation and interaction, including form behavior. Wire owns deployment,
application policy, and provider implementations (released as v0.3.0). The <!-- fw:history -->
application owns the Go contract types and shares them across Wasm and native
clients. Werks must not depend on Widgets or Wire, and Widgets must not absorb
Wire deployment or provider policy.

## The generated feed and the proof app

`fw new <name> --template=feed` pins released Werks, Widgets and Wire versions
and generates one shared typed RPC contract, an accessible Widgets form and a
Wasm client. Its starter server keeps posts in process memory, so the generated
app alone does not prove shared state, delegated access or durable delivery.

`scripts/downstream/feedproof` is the exit test. It generates the feed, then
overlays a hand-written app (`testdata/app`): the server, the UI session and
the native client are replaced and use Wire's PostgreSQL providers. It builds
against published Widgets v0.15.3 and Wire v0.3.0, with a `replace` for Werks <!-- fw:history -->
only. It runs two server processes on one PostgreSQL database behind its own
TLS HTTP/2 reverse proxy, with real Chrome, a native gRPC client and an MCP
agent.

```sh
cd scripts/downstream/feedproof
FEEDPROOF_DSN=postgres://... FEEDPROOF_REQUIRE=1 GOTOOLCHAIN=go1.28rc1 go test -count=1 -v ./
```

Without a DSN or Chrome the test skips. `FEEDPROOF_REQUIRE=1` makes that a
failure. `FEEDPROOF_ARTIFACT` names the trace file.

## Exit test claims

All results are local runs (Go 1.28rc1, Chrome 159, PostgreSQL 17.12, linux
arm64). Nothing here has passed on GitHub Actions yet. "Step N" is the
`TestFeedExit/N_...` subtest.

| # | Claim | Proof | Result |
|---|-------|-------|--------|
| 1.1 | A clean consumer generates the feed | feedproof setup; `TestScaffoldFeedTemplateBuildsNativeAndWasm` (`go test -C cmd/fw ./internal/tools -run TestScaffoldFeed`) for the template alone | Pass |
| 1.2 | The page renders on the server and hydrates, keeping the server's nodes | step 1 | Pass. It needs a keyed resource, see the Werks fix below. |
| 1.3 | Sign in: pages and RPC need the session | step 1; `TestFeedPagesAndRPCNeedTheSession` | Pass |
| 1.4 | The browser reads through the grpc-ws tunnel | step 1 | Pass |
| 1.5 | A native gRPC client calls the same service | step 1 (`cmd/feedctl`) | Pass |
| 2.1 | A deterministic suggestion streams into a Widgets field; an edit during the stream makes the result stale and it is rejected | step 2 | Pass |
| 2.2 | Local undo, then review and publish of the final text | step 2 | Pass. The editor state (stale check, undo, review) is Wire's `examples/draftreview`; Widgets supplies the field. |
| 2.3 | A read-only delegated caller cannot publish | step 2 (MCP, gRPC and RPC) | Pass |
| 3.1 | Approve a post on one instance, resume on the other | step 3 | Pass |
| 3.2 | A retry after a reply lost in the proxy commits once | step 3 | Pass |
| 3.3 | One post, one event, one job, counted in the database | step 3 | Pass |
| 3.4 | SSR, RPC, gRPC and the MCP tool apply the same resource check, allowed and denied | step 3 | Pass |
| 4.1 | Drain and roll both instances under an open tab | step 4 | Pass. Each drained process exits 0 on SIGTERM. |
| 4.2 | Subscribers recover from their cursor with no loss or duplicate | step 4 (browser tab and native subscriber) | Pass |
| 4.3 | A tab built with Werks v1.19.0 stays usable against the new servers | step 4 | Pass. The pending draft survives the roll. <!-- fw:history --> |
| 4.4 | No leaked workers | step 4 | Pass. Goroutines settle after repeated subscriptions and each process exits with at most two. |
| 4.5 | Trace and tested version tuple with sensitive content removed | step 5; `TestRedaction` | Pass |
| #94 | Subprotocol agreement on the handshake | `go test ./rpc/grpcws -run 'TestSubprotocolServerSelection\|TestNativeClientRequiresSelectedSubprotocol'` | Pass |
| #94 | RFC 8441 Extended CONNECT from a real browser | steps 1 to 5; the trace records the protocol of each hop | Pass through the test's proxy. No production ingress was tested. |

### Protocol per hop

| Hop | Protocol |
|-----|----------|
| Browser to proxy (tunnel) | HTTP/2 Extended CONNECT. Chrome sometimes opens a socket with an HTTP/1.1 Upgrade instead; the trace records that as a fallback. |
| Proxy to app (tunnel) | The same as the browser hop. |
| App tunnel to instance gRPC | HTTP/2. Not observed by the test; gRPC requires it. |
| Native gRPC to proxy to instance | HTTP/2 |
| Agent (MCP) to proxy | HTTP/2 |

The server must set `http.HTTP2Config{EnableConnectProtocol: true}` (Go 1.28).

### What is sensitive in the trace

Credentials and tokens, cookies, approval references, post and draft text, and
the database DSN. The trace keeps an allow-list of headers and JSON fields and
also removes the run's known secret values, plain and base64.

### Werks fix found by the test

A keyed `QueryDef.Resource` was not replayed at hydration unless the caller also
passed a codec option, so the server's nodes were replaced after a refetch.
`QueryDef.Resource` now supplies the query's codec
(`TestQueryResourceKeyIsReplayed` in `rpc`).

## Still open

- **GitHub runs.** The `feed` and `feed-exit` jobs of the `Downstream
  Compatibility` workflow have not run on GitHub. No compatibility claim is made
  until they pass.
- **Generated template hydration.** The template passes no resource key, so it
  refetches after hydration and replaces the server's nodes. Its browser
  scenario checks the nodes right after readiness, which is too early to see this.
- **Generated template state.** It stays in process memory and has no event, job
  or delegated caller. The proof app's overlay is not part of the template.
- **Production ingress (#94).** Extended CONNECT was run through the test's own
  proxy only.

## Related Widgets work

The existing Widgets issues #82 (typed input recovery), #65 (editing
shortcuts), #69 and #22 (testkit), #32 (type-aware migrations), and #34
(general scaffolding) retain their original scope.
