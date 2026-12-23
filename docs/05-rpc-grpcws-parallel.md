# 05 — RPC, gRPC-WS & Multi-Core Parallelism

GoWebFrameWerks solves the two hardest full-stack Go/Wasm problems without external build steps:

1. **Zero-codegen typed client↔server transport** via `rpc` (HTTP/SSE + unified SSR in-process dispatch) and `rpc/grpcws` (native gRPC multiplexed over WebSockets + HTTP/2 upstream proxy).
2. **True multi-core browser CPU execution** via `parallel` (self-spawning same-binary `WebAssembly.Module` Web Workers with zero extra `.wasm` downloads).

---

## Zero-Codegen Full-Stack RPC (`rpc`)

Declare shared contracts once on an explicit `*rpc.Registry`, call them from portable UI code, and bind server handlers in `//go:build !js || !wasm` files.

### 1. Define Shared Contracts (`shared/rpc.go`)

```go
package shared

import (
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

type Post struct {
	ID   string `json:"id"`
	Body string `json:"body"`
}

type FeedReq struct {
	Limit int `json:"limit"`
}

type FeedResp struct {
	Posts []Post `json:"posts"`
}

type CreateReq struct {
	Body string `json:"body"`
}

var RPC = rpc.NewRegistry()

var LoadFeed = rpc.Query[FeedReq, FeedResp](
	RPC,
	"posts.feed",
	rpc.AllowGET(),
	rpc.WithSWR(10*time.Second, 60*time.Second),
	rpc.WithRetry(2, 100*time.Millisecond),
)

var CreatePost = rpc.Action[CreateReq, Post](
	RPC,
	"posts.create",
	rpc.WithMaxBodyBytes(64<<10),
	rpc.WithTimeout(5*time.Second),
)

var LivePosts = rpc.Stream[FeedReq, Post](RPC, "posts.events")
```

Procedure names must match `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$` (`FW-RPC-INVALID-NAME`) and be unique within the registry (`FW-RPC-DUP-NAME`).

### 2. Attach Server Handlers & Unified Middleware (`server/main.go`, `//go:build !js || !wasm`)

Middleware registered with `rpc.WithMiddleware(a, ...)` runs identically for both HTTP RPC calls **and** in-process SSR `rpc.Query` dispatches:

<!-- docsnippets:skip placeholder module path for a multi-package sample, not compiled -->

```go
package main

import (
	"context"
	"net/http"

	"example.com/myapp/shared"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func attachHandlers(a *app.App) {
	rpc.WithMiddleware(a, func(next rpc.HandlerFunc) rpc.HandlerFunc {
		return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
			return next(ctx, call, in)
		}
	})

	rpc.Handle(a, shared.LoadFeed, func(_ context.Context, req shared.FeedReq) (shared.FeedResp, error) {
		return shared.FeedResp{Posts: []shared.Post{{ID: "1", Body: "Hello RPC"}}}, nil
	})

	rpc.Handle(a, shared.CreatePost, func(ctx context.Context, req shared.CreateReq) (shared.Post, error) {
		if req.Body == "" {
			return shared.Post{}, rpc.Error(
				http.StatusUnprocessableEntity,
				"validation_failed",
				"body is required",
				map[string]string{"body": "cannot be empty"},
			)
		}
		return shared.Post{ID: "2", Body: req.Body}, nil
	})

	rpc.HandleStream(a, shared.LivePosts, func(ctx context.Context, _ shared.FeedReq, sw *rpc.StreamWriter[shared.Post]) error {
		_ = rpc.LastEventID(ctx)
		if err := sw.Send(shared.Post{ID: "3", Body: "Live event"}); err != nil {
			return err
		}
		<-ctx.Done()
		return nil
	})
}
```

### 3. Call from Portable UI Components

- **Queries:** `feedRes := shared.LoadFeed.Resource(ctx, func(*rx.Track) shared.FeedReq { return shared.FeedReq{Limit: 10} })` (integrates automatically with `h.Suspense` / `h.Await` and client SWR caching/dedup; invalidate with `shared.LoadFeed.Invalidate(ctx, key)`). Pass `rx.WithKeepOnError[shared.FeedResp]()`, or `rpc.WithKeepDataOnError(true)` to `rpc.UseQuery`, to [keep the old content when a refetch fails](02-reactivity-rx.md#keep-the-old-content-when-a-refetch-fails).
- **Actions:** `createAct := shared.CreatePost.Bind(ctx)` returns an `*rx.Action[CreateReq, Post]` wired to the component's `Owner` (`createAct.Submit(req)`). Actions are blocked during SSR GET renders (`FW-RPC-ACTION-IN-SSR`).
- **Streams:** `cancel := shared.LivePosts.Subscribe(ctx, req, onMsg, onErr)` subscribes to typed SSE streams with automatic cleanup on owner disposal. A stream may stay silent for as long as it likes, over HTTP/1.1 and HTTP/2: `rpc.WithStreamWriteTimeout` (default 15s) limits the time one event takes to reach the client, not the time between events. A client that stops reading is still cut off, and the handler's next `Send` returns `rpc.ErrStreamWriteTimeout`.
- **Multipart uploads:** `rpc.Upload[Out](ctx, path, fields, files...)`.

### Built-In RPC Guardrails & Error Codes

- Every registered contract must have a server handler before `a.Handler()` is called (`FW-RPC-UNREGISTERED`).
- Cross-origin mutating requests are blocked by CSRF validation (`FW-RPC-CSRF`) unless matching `app.WithTrustedOrigins(...)`.
- Oversized payloads fail with `FW-RPC-TOO-LARGE`, timeouts with `FW-RPC-TIMEOUT`, malformed DTOs with `FW-RPC-BAD-REQUEST`, and unexpected 5xx server failures return sanitized `FW-RPC-INTERNAL` payloads with a `request_id`.
- For idempotent mutations, attach `rpc.IdempotencyMiddleware(rpc.NewMemoryIdempotencyStore(), ttl)`.

See [examples/06-fullstack-rpc-ssr/shared/rpc.go](../examples/06-fullstack-rpc-ssr/shared/rpc.go) and [examples/06-fullstack-rpc-ssr/server/main.go](../examples/06-fullstack-rpc-ssr/server/main.go).

---

## Native gRPC over WebSockets (`rpc/grpcws`)

Package `rpc/grpcws` (`github.com/monstercameron/GoWebFrameWerks/rpc/grpcws`) implements native gRPC tunneled over WebSockets (`Subprotocol = "grpc-ws.v1"`) with binary stream multiplexing, standard 5-byte gRPC Length-Prefixed Message (LPM) framing, zero-reflection generic codecs, and an HTTP/2 upstream proxy bridge. It links **zero** `reflect`, `fmt`, `encoding/json`, or `net/http` on `js/wasm`.

### All 4 gRPC Call Shapes over One Persistent WebSocket

- **Unary:** `grpcws.RegisterUnary` / `grpcws.Unary`
- **Server Streaming:** `grpcws.RegisterServerStream` / `grpcws.OpenServerStream`
- **Client Streaming:** `grpcws.RegisterClientStream` / `grpcws.OpenClientStream`
- **Bidirectional Streaming:** `grpcws.RegisterBidiStream` / `grpcws.OpenBidiStream`

### Zero-Reflection Codecs

Pick the codec that fits your message type without importing `reflect`:

- `grpcws.NewProtoStructCodec[T, *T]()` / `grpcws.NewProtoCodec(factory)` — any protobuf type implementing `MarshalVT`/`UnmarshalVT` or `Marshal`/`Unmarshal`.
- `grpcws.NewBinaryStructCodec[T, *T]()` / `grpcws.NewBinaryCodec(factory)` — Go `encoding.BinaryMarshaler`/`BinaryUnmarshaler`.
- `grpcws.RawBytesCodec{}` and `grpcws.StringCodec{}` — raw payloads or strings.
- `grpcws.RXTypedCodec[T](codec)` — bridges an `rx.TypedCodec[T]`.

### Server & Client Example

```go
package example

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

func newGRPCWSServer() *grpcws.Server {
	srv := grpcws.NewServer(
		grpcws.WithAllowedOrigins("https://app.example.com"),
		grpcws.WithMaxConcurrentStreams(128),
		grpcws.WithServerMaxMessageBytes(4<<20),
	)

	grpcws.RegisterUnary(
		srv,
		"/echo.v1.EchoService/Echo",
		grpcws.StringCodec{},
		grpcws.StringCodec{},
		func(ctx context.Context, req string) (string, error) {
			grpcws.SetTrailer(ctx, grpcws.Pairs("x-server", "fw"))
			return "echo: " + req, nil
		},
	)
	return srv
}

func callEcho(ctx context.Context, wsURL string) (string, error) {
	client, err := grpcws.Dial(
		ctx,
		wsURL,
		grpcws.WithPingInterval(25*time.Second),
		grpcws.WithReconnect(250*time.Millisecond, 5*time.Second, 5),
	)
	if err != nil {
		return "", err
	}
	defer client.Close()

	ctx = grpcws.WithOutgoingMetadata(ctx, grpcws.Pairs("authorization", "Bearer demo"))
	return grpcws.Unary(ctx, client, "/echo.v1.EchoService/Echo", "hello", grpcws.StringCodec{}, grpcws.StringCodec{})
}
```

### Resume a subscription after a rolling drain

The transport reconnects by dialing the replacement instance and opening a new
server stream. Keep the last *received* application sequence as the cursor, and
have the service return events strictly after that cursor. If instance A drains,
discard the failed stream, dial B, and resume with that cursor. This provides
at-least-once-safe application replay without transport-level mutation retries:
never automatically replay a mutation whose completion is unknown.

<!-- docsnippets:skip fragment of a reconnect loop; stream, instanceBURL and the enclosing function come from the application -->

```go
last := "42" // last event sequence successfully received from instance A
_ = stream.Close()
clientB, err := grpcws.Dial(ctx, instanceBURL)
if err != nil {
	return err
}
defer clientB.Close()
stream, err = grpcws.OpenServerStream(ctx, clientB,
	"/feed.v1.Feed/Watch", last, grpcws.StringCodec{}, grpcws.StringCodec{})
if err != nil {
	return err
}
defer stream.Close()
for {
	last, err = stream.Recv()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	// Persist/process this event before advancing the durable cursor.
}
```

For deployment shutdown, mark the instance unready first, call `Drain` on the
grpcws handler, then call `http.Server.Shutdown` for ordinary HTTP requests. The
host owns readiness, listeners, and the HTTP server lifecycle.

### Upstream HTTP/2 gRPC Proxy Bridge

Already running standard HTTP/2 gRPC microservices? Bridge browser WebSockets directly to them without Envoy or `grpc-web` proxies using `grpcws.NewUpstreamProxy(targetBaseURL, httpClient, opts...)` — it translates `grpc-ws.v1` frames and trailers directly onto native HTTP/2 `application/grpc` requests and responses.

`grpcws.NewRoutedUpstreamProxy(base, httpClient, opts...)` adds strict per-method routes (`WithProxyRoutes`) and per-OPEN admission and completion (`WithProxyAdmission`). It takes `ProxyOption`s only; `grpcws.WithProxyServerOptions(...)` carries the `ServerOption`s such as `WithDeliveryCheck`, `WithBuildPolicy`, `WithQueueBudget`, `WithMaxSocketQueueBytes` and the origin and size limits onto the same instance. `WithServerCompression` has no effect on a proxy.

### Interoperability tests against grpc-go

`rpc/grpcws/internal/interop` is a separate Go module (own `go.mod` and `go.sum`, `replace` onto the framework) so the root `go.mod` stays standard-library only and `go vet ./...` / `go test ./...` from the repository root never enter it. It runs a real `google.golang.org/grpc` server with a raw-bytes codec (no protoc, no generated code) behind `grpcws.NewUpstreamProxy` and drives it with typed `grpcws.Method` clients in all four modes (unary, server stream, client stream, bidi), checking request metadata, trailers (including trailers-only error replies), status codes and messages, half-close, deadlines and cancellation.

```
go test -C rpc/grpcws/internal/interop -count=1 ./...
```

The framework has no native HTTP/2 gRPC server: `grpcws.Server` speaks only the `grpc-ws.v1` tunnel, so the only grpc-go peer path covered is tunnel client -> `UpstreamProxy` -> grpc-go server.

---

## True Multi-Core Browser Parallelism (`parallel`)

Package `parallel` (`github.com/monstercameron/GoWebFrameWerks/parallel`) runs CPU-heavy workloads off the UI thread with **identical APIs** across native Go (bounded OS-thread goroutine pool) and `js/wasm` (self-spawning Web Worker pool reusing the already-compiled `WebAssembly.Module` — **zero** extra `.wasm` network downloads).

### 1. Define Tasks & Streams in a Shared Registry

```go
package shared

import (
	"context"
	"crypto/sha256"

	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

var PoolReg = parallel.NewRegistry()

// Zero-copy Transferable Uint8Array across main thread <-> Web Worker:
var HashBytes = parallel.Define[parallel.Bytes, [32]byte](
	PoolReg,
	"compute.sha256",
	func(ctx context.Context, data parallel.Bytes) ([32]byte, error) {
		if err := ctx.Err(); err != nil {
			return [32]byte{}, err
		}
		return sha256.Sum256(data), nil
	},
)

var CountPrimes = parallel.Define[int, int](
	PoolReg,
	"compute.primes",
	func(ctx context.Context, limit int) (int, error) {
		count := 0
		for n := 2; n <= limit; n++ {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			prime := true
			for d := 2; d*d <= n; d++ {
				if n%d == 0 {
					prime = false
					break
				}
			}
			if prime {
				count++
			}
		}
		return count, nil
	},
)
```

### 2. Wire the Pool & Run Multi-Core Work

Attach the pool once in `app.New`:

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func wireParallelApp(reg *parallel.Registry) *app.App {
	pool := parallel.NewPool(
		reg,
		parallel.WithMaxWorkers(4),
		parallel.WithWarmWorkers(2),
	)
	return app.New(router.New(), app.WithParallel(pool))
}

func fanOutPrimes(ctx context.Context, task *parallel.TaskDef[int, int]) ([]int, error) {
	return parallel.Map(ctx, []int{5000, 10000, 15000, 20000}, task, parallel.WithConcurrency(4))
}
```

### Real Web Workers on Static Hosting (No `COOP`/`COEP` Required) & Observability

A common WebAssembly misconception is that real multi-core Web Workers require `Cross-Origin-Opener-Policy` (`COOP`) and `Cross-Origin-Embedder-Policy` (`COEP`) headers. **They do not:**

- **Static Hosting Out of the Box:** `parallel.Pool`, `parallel.Define`, `parallel.Map`, `parallel.Bytes` (zero-copy Transferables), and `parallel.SyncList` run on **real browser Web Workers** on plain static hosting — including GitHub Pages, S3/CloudFront, and Netlify — with **zero** `COOP`/`COEP` headers. When booted via the GoWebFrameWerks loader (`window.__FW_LOADER__`) under `worker-src 'self'`, `parallel.Pool` transfers the already-compiled `WebAssembly.Module` into same-origin Web Workers with zero extra `.wasm` downloads.
- **No Silent Fallback:** Inspect the live pool execution mode directly via `pool.IsUsingWebWorkers()`, `pool.WorkerCount()`, and `pool.FallbackReason()`. Whenever a `js/wasm` pool cannot spawn real Web Workers (for example, missing `window.__FW_LOADER__` or a blocked `Worker` constructor) and falls back to main-thread goroutines, dev builds emit the canonical warning `FW-PARALLEL-FALLBACK`.
- **`parallel.SharedRing` Only Needs Cross-Origin Isolation:** `app.WithCrossOriginIsolation(app.COEPCredentialless)` is **only** needed when opting into `SharedArrayBuffer`-backed `parallel.SharedRing`; without COI headers, `NewSharedRing` returns `FW-PARALLEL-COI-REQUIRED` while all other `parallel` APIs remain multi-core.

### Streaming Deltas & SharedArrayBuffer Ring Buffers

- **`parallel.DefineStream` + `parallel.SyncList`:** Stream incremental `parallel.ListDelta[K, T]` patches (`DeltaSetAll`, `DeltaUpsert`, `DeltaRemove`, `DeltaMove`) from a Web Worker straight into a main-thread `*rx.KeyedList[K, T]` while keeping 60 fps UI animations smooth.
- **`parallel.Bytes`:** Automatically transfers the underlying `ArrayBuffer` across Web Workers with zero copy.
- **Resilience & Error Codes:** Booting a worker without `app.WithParallel` fails fast with `FW-PARALLEL-NO-POOL`; duplicate names trigger `FW-PARALLEL-DUP-TASK`; crashed workers surface `FW-PARALLEL-WORKER-DIED` and restart automatically. Closures capturing mutable external state inside `parallel.Define` are flagged by `fw vet` (`FW-VET-PARALLEL-CLOSURE`).

See [examples/10-parallel-workers/shared/tasks.go](../examples/10-parallel-workers/shared/tasks.go), [examples/10-parallel-workers/ui/app.go](../examples/10-parallel-workers/ui/app.go), [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md), and the live [Scaling Workbench](https://monstercameron.github.io/GoWebFrameWerks/scale/) for complete multi-core worker patterns.

---

**Previous:** [&larr; 04 — Routing, SSR &amp; HTTP](04-routing-ssr-http.md) &middot; **Next:** [06 — Browser Platform, Motion &amp; i18n &rarr;](06-browser-platform-motion-i18n.md)
