# 01 — Getting Started

GoWebFrameWerks `v0.2.0` targets **Go 1.25+** and compiles your shared UI code to both native Go (for SSR, streaming HTTP delivery, and headless unit tests) and `GOOS=js GOARCH=wasm` (for pure-Go browser execution). The root module `github.com/monstercameron/GoWebFrameWerks` has **zero external dependencies**.

---

## Prerequisites

- **Required:** Go `1.25.0` or newer (`go version`)
- **Optional (for production size optimization):** `wasm-opt` (Binaryen) and/or TinyGo
- **Optional (for running real `js/wasm` tests and Chromium E2E/benchmarks):** Node.js 20+

Check your local toolchain at any time with `fw doctor`:

```powershell
fw doctor
```

---

## Installation

### Add the Framework Module

```powershell
go get github.com/monstercameron/GoWebFrameWerks@v0.2.0
```

### Install the `fw` CLI

The CLI lives in its own isolated module (`cmd/fw/go.mod`) so CLI dependencies like `fsnotify` and pure-Go Brotli never pollute your application's `go.mod`:

```powershell
go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@v0.2.0
```

---

## Scaffolding a Project

Use `fw new` to generate a ready-to-run full-stack workspace with shared UI, Wasm client entrypoint, native SSR server, and `fw.json`:

```powershell
fw new myapp
cd myapp
fw dev
```

A typical GoWebFrameWerks project layout separates shared UI from thin platform entrypoints:

```text
myapp/
├── fw.json          # CLI configuration (targets, build profile, budgets)
├── go.mod           # Depends only on Go stdlib + GoWebFrameWerks
├── ui.go            # Portable UI, styles, routes, and app.New(mux)
├── client/
│   └── main.go      # //go:build js && wasm   — mounts into #app
├── server/
│   └── main.go      # //go:build !js || !wasm — serves SSR, assets, and RPC
└── ui_test.go       # Headless SSR + reactive DOM tests using testkit
```

---

## Minimal Single-Component CSR App

For a small widget or single-page CSR app that does not need multi-route navigation, use `app.Mount(selector, rootFn, opts...)` with canonical helpers `h.T`, `h.Click`, and `h.Submit` (place `//go:build js && wasm` at the top of `client/main.go`). For router-backed client mounts, pass `app.Mount("#app", nil, app.WithRouter(mux))`, and use `app.WithOnMount(devtools.Install)` to enable Chrome DevTools hooks under `-tags fwdev`:

```go
package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	shellStyle = css.Style(
		css.MaxWidth(css.Px(420)),
		css.MarginAuto(),
		css.Padding(css.Rem(1.5)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(0.75)),
		css.FontSans(),
	)
	buttonStyle = css.Style(
		css.PaddingX(css.Rem(1)),
		css.PaddingY(css.Rem(0.5)),
		css.Radius(css.Px(8)),
		css.Bg("#2563eb"),
		css.Color("#ffffff"),
		css.CursorPointer(),
	)
)

func Hello(ctx context.Context) h.Node {
	name := rx.New("Gopher")
	clicks := rx.New(0)
	greeting := rx.NewMemo(ctx, func(t *rx.Track) string {
		return "Hello, " + name.Get(t) + "!"
	})

	return h.Main(
		shellStyle,
		h.H1(h.Text(greeting.Get)),
		h.Input(h.Type("text"), h.BindValue(name)),
		h.P(h.T("Clicks: "), h.Span(h.TextInt(clicks.Get))),
		h.Button(
			buttonStyle,
			h.Type("button"),
			h.Click(func() { clicks.Update(func(n int) int { return n + 1 }) }),
			h.T("Increment"),
		),
	)
}

func main() {
	// Blocks until context cancellation or dev-server hot-swap teardown.
	_ = app.Mount("#app", Hello)
}
```

---

## Full-Stack Shared CSR + SSR App

To share one codebase across Server-Side Rendering and client-side WebAssembly hydration, define `NewApp() *app.App` in a portable untagged Go file, then call it from both `client/main.go` and `server/main.go`.

### 1. Shared Portable UI (`ui.go`)

```go
package myapp

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		count := rx.New(0)
		return h.Main(
			head.Title("Counter | MyApp"),
			h.H1(h.T("Full-Stack Counter")),
			h.P(h.ID("count"), h.TextInt(count.Get)),
			h.Button(
				h.Type("button"),
				h.Click(func() { count.Update(func(n int) int { return n + 1 }) }),
				h.T("+1"),
			),
		)
	})
	return app.New(mux)
}
```

### 2. WebAssembly Client Entrypoint (`client/main.go`, `//go:build js && wasm`)

<!-- docsnippets:skip placeholder module path for a multi-package sample, not compiled -->

```go
package main

import "example.com/myapp"

func main() {
	_ = myapp.NewApp().Mount("#app")
}
```

### 3. Native Go SSR Server (`server/main.go`, `//go:build !js || !wasm`)

<!-- docsnippets:skip placeholder module path for a multi-package sample, not compiled -->

```go
package main

import (
	"log"
	"os"

	"example.com/myapp"
	"github.com/monstercameron/GoWebFrameWerks/app"
)

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	handler := myapp.NewApp().Handler(
		app.WithHealthChecks("/healthz", "/readyz"),
	)
	if err := app.ListenAndServe(addr, handler); err != nil {
		log.Fatal(err)
	}
}
```

See [examples/01-counter/ui.go](../examples/01-counter/ui.go), [examples/01-counter/client/main.go](../examples/01-counter/client/main.go), and [examples/01-counter/server/main.go](../examples/01-counter/server/main.go) for a complete working example.

---

## Build-Tag & Wasm Size Discipline

Keep your client `.wasm` binary small and TinyGo-compatible by following three rules (enforced automatically by `fw vet` and CI):

1. **Isolate platform imports:** Put `net/http`, `database/sql`, and server secrets strictly inside `//go:build !js || !wasm` files, and direct `syscall/js` calls inside `//go:build js && wasm` files.
2. **Avoid heavy stdlib packages in client code:** Core Wasm packages avoid `reflect`, `fmt`, `regexp`, `html/template`, `log/slog`, and `encoding/json` on `js/wasm`. Use `strconv`, `strings`, and typed builders like `h.BindInt` instead of `fmt.Sprintf`.
3. **Never allocate package-level mutable signals:** Keep `*rx.Signal` values inside component constructors or request-scoped `rx.Provide` context keys so concurrent SSR requests stay 100% isolated (`FW-VET-GLOBAL-SIGNAL`).

Verify both targets locally at any time:

```powershell
go vet ./...
go test -count=1 ./...
$env:GOOS='js'; $env:GOARCH='wasm'; go vet ./...; go build ./...
```

Or run the aggregate CLI quality gate:

```powershell
fw check
```

---

**Previous:** [&larr; 00 — Core Concepts &amp; Mental Model](00-concepts.md) &middot; **Next:** [02 — Reactivity (`rx`) &rarr;](02-reactivity-rx.md) &middot; **Naming:** [API naming scheme](api-naming.md) &middot; [Documentation Index](README.md)
