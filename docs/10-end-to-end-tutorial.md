# 10 — End-to-End Full-Stack Tutorial (TaskForge)

This tutorial walks step by step through **TaskForge** — a complete, production-structured full-stack GoWebFrameWerks application living in [examples/11-fullstack-crud-app/](../examples/11-fullstack-crud-app/ui/app.go). By the end, you will understand how every layer fits together in one zero-codegen Go codebase:

1. Shared domain types and zero-reflection validation schemas ([shared/types.go](../examples/11-fullstack-crud-app/shared/types.go))
2. Typed RPC contracts shared across SSR and `js/wasm` ([shared/rpc.go](../examples/11-fullstack-crud-app/shared/rpc.go))
3. Atomic file-backed persistence & stdlib HMAC-SHA256 sessions ([server/store.go](../examples/11-fullstack-crud-app/server/store.go))
4. Hardened HTTP/2 server, unified RPC auth middleware, and `rpc.SetCookie` ([server/main.go](../examples/11-fullstack-crud-app/server/main.go))
5. Shared SSR + CSR UI with `router.WithGuard`, `a11y.NewTabs`, `a11y.NewDialog`, and `rx.KeyedList` ([ui/app.go](../examples/11-fullstack-crud-app/ui/app.go))
6. Thin WebAssembly client entrypoint ([client/main.go](../examples/11-fullstack-crud-app/client/main.go))
7. Headless `testkit` hydration, keyboard accessibility, and leak verification ([app_test.go](../examples/11-fullstack-crud-app/app_test.go))
8. Multi-stage distroless Docker deployment ([Dockerfile](../examples/11-fullstack-crud-app/Dockerfile))

---

## Project Layout

```text
examples/11-fullstack-crud-app/
├── shared/
│   ├── types.go      # Portable domain structs + validate.Schema[T] (client + server)
│   └── rpc.go        # Shared rpc.Registry + typed Query/Action contracts
├── ui/
│   └── app.go        # Portable CSR+SSR router, authGuard, loader, tabs, dialog, forms
├── client/
│   └── main.go       # //go:build js && wasm   — mounts ui.NewApp() into #app
├── server/
│   ├── store.go      # //go:build !js || !wasm — atomic JSON store + HMAC-SHA256 sessions
│   └── main.go       # //go:build !js || !wasm — RPC middleware, handlers, HTTP/2 server
├── app_test.go       # //go:build !js || !wasm — E2E server + testkit hydration/a11y/leak tests
└── Dockerfile        # 2-stage static Go + Wasm -> distroless:nonroot image
```

Notice the strict build-tag boundary: `shared/` and `ui/` compile identically for **both** native Go (SSR + unit tests) and `GOOS=js GOARCH=wasm`, while `server/` isolates `net/http`, `os`, and signing secrets behind `//go:build !js || !wasm`.

---

## Step 1: Shared Domain Types & Validation Schemas (`shared/types.go`)

Define your DTOs and `validate.Schema[T]` once in [shared/types.go](../examples/11-fullstack-crud-app/shared/types.go). Because `validate` uses zero `reflect`, the exact same schema runs client-side in `validate.NewForm` (instant inline field errors) and server-side inside RPC handlers (authoritative `422 Unprocessable Entity` enforcement).

```go
package tutorial

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/validate"
)

const (
	StatusOpen     = "open"
	StatusDone     = "done"
	PriorityLow    = "low"
	PriorityMedium = "medium"
	PriorityHigh   = "high"
)

// Task has only comparable fields so it works directly in rx.NewKeyedList.
type Task struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Priority  string `json:"priority"`
	Assignee  string `json:"assignee"`
	UpdatedAt string `json:"updatedAt"`
}

type CreateTaskInput struct {
	Title    string `json:"title"`
	Priority string `json:"priority"`
	Assignee string `json:"assignee"`
}

func IsValidPriority(p string) bool {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case PriorityLow, PriorityMedium, PriorityHigh:
		return true
	default:
		return false
	}
}

var CreateTaskSchema = validate.NewSchema[CreateTaskInput](
	validate.Field("title", func(in CreateTaskInput) string { return in.Title },
		validate.Required("title is required"),
		validate.MinLen(3, "title must be at least 3 characters"),
		validate.MaxLen(120, "title must be at most 120 characters"),
	),
	validate.Field("priority", func(in CreateTaskInput) string { return in.Priority },
		validate.Required("priority is required"),
		validate.Custom(func(p string) string {
			if !IsValidPriority(p) {
				return "priority must be low, medium, or high"
			}
			return ""
		}),
	),
	validate.Field("assignee", func(in CreateTaskInput) string { return in.Assignee },
		validate.Required("assignee is required"),
		validate.MinLen(2, "assignee must be at least 2 characters"),
		validate.MaxLen(60, "assignee must be at most 60 characters"),
	),
)
```

---

## Step 2: Zero-Codegen Typed RPC Contracts (`shared/rpc.go`)

Declare every read (`rpc.Query`) and mutation (`rpc.Action`) against one explicit `*rpc.Registry` in [shared/rpc.go](../examples/11-fullstack-crud-app/shared/rpc.go). No OpenAPI specs, code generators, or manual `fetch()` strings are required:

```go
package tutorial

import "github.com/monstercameron/GoWebFrameWerks/rpc"

type ListTasksRequest struct {
	Status string `json:"status,omitempty"`
}
type ListTasksResponse struct {
	Tasks []Task `json:"tasks"`
}
type CreateTaskResponse struct {
	Task Task `json:"task"`
}
type LoginInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
}
type User struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}
type LoginResponse struct {
	User User `json:"user"`
}
type CurrentUserRequest struct{}
type CurrentUserResponse struct {
	Authenticated bool  `json:"authenticated"`
	User          *User `json:"user,omitempty"`
}

var RPC = rpc.NewRegistry()

// Queries run in-process during SSR and over HTTP GET/POST on the client:
var ListTasks = rpc.Query[ListTasksRequest, ListTasksResponse](RPC, "tasks.list", rpc.AllowGET())
var CurrentUser = rpc.Query[CurrentUserRequest, CurrentUserResponse](RPC, "auth.me", rpc.AllowGET())

// Actions are POST-only with automatic CSRF protection (FW-RPC-CSRF) and
// blocked during SSR GET renders (FW-RPC-ACTION-IN-SSR):
var CreateTask = rpc.Action[CreateTaskInput, CreateTaskResponse](RPC, "tasks.create")
var Login = rpc.Action[LoginInput, LoginResponse](RPC, "auth.login")
```

Every procedure in `RPC` must have a handler registered via `rpc.Handle` before `a.Handler()` is called; forgetting one fails fast at startup with `FW-RPC-UNREGISTERED`.

---

## Step 3: Atomic Persistence & HMAC-SHA256 Sessions (`server/store.go`)

In [server/store.go](../examples/11-fullstack-crud-app/server/store.go), TaskForge keeps zero third-party dependencies using only Go's standard library:

- **`TaskStore`:** Guarded by `sync.RWMutex`, persists JSON state via **write-to-temp-file -> `Sync()` -> `Close()` -> atomic `os.Rename()`**. If a write fails mid-flight, in-memory state rolls back cleanly and temp files are removed. Passing an empty `filePath` runs purely in memory for fast tests.
- **`SessionManager`:** Signs `base64url(claims) + "." + base64url(HMAC-SHA256(claims))` tokens using `crypto/hmac`, `crypto/sha256`, and `crypto/subtle.ConstantTimeCompare` (preventing timing side channels on both password checks and MAC verification). Cookies are created with `HttpOnly: true`, `SameSite: http.SameSiteLaxMode`, `Path: "/"`, and `Secure: true` over HTTPS.

---

## Step 4: Unified RPC Middleware, `rpc.SetCookie` & Server Wiring (`server/main.go`)

In [server/main.go](../examples/11-fullstack-crud-app/server/main.go), `rpc.WithMiddleware` attaches authentication once. Because GoWebFrameWerks runs RPC middleware on **both** HTTP `/_fw/rpc/*` requests and in-process SSR `Query.Call` dispatches, your auth logic has a single source of truth:

```go
package tutorialserver

import (
	"context"
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/shared"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

type authUserKey struct{}

type SessionVerifier interface {
	VerifyHeaders(hdrs http.Header) (shared.User, bool)
	Authenticate(username, password string) (shared.User, bool)
	Sign(user shared.User) (string, error)
	NewSessionCookie(token string, secure bool) *http.Cookie
}

func WireAuthRPC(a *app.App, sessions SessionVerifier, secure bool) {
	// Runs identically for HTTP RPC requests AND in-process SSR queries:
	rpc.WithMiddleware(a, func(next rpc.HandlerFunc) rpc.HandlerFunc {
		return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
			if call != nil {
				if u, ok := sessions.VerifyHeaders(call.Headers); ok {
					uCopy := u
					ctx = context.WithValue(ctx, authUserKey{}, &uCopy)
				} else if call.Name != shared.Login.Name() &&
					call.Name != shared.Logout.Name() &&
					call.Name != shared.CurrentUser.Name() {
					return nil, rpc.Error(http.StatusUnauthorized, "unauthenticated", "authentication required")
				}
			}
			return next(ctx, call, in)
		}
	})

	rpc.Handle(a, shared.Login, func(ctx context.Context, in shared.LoginInput) (shared.LoginResponse, error) {
		if errs := shared.LoginSchema.Validate(in); errs.HasErrors() {
			return shared.LoginResponse{}, rpc.Error(
				http.StatusUnprocessableEntity,
				"validation_failed",
				"please fix the login errors",
				errs.FieldErrors(),
			)
		}
		user, ok := sessions.Authenticate(in.Username, in.Password)
		if !ok {
			return shared.LoginResponse{}, rpc.Error(
				http.StatusUnauthorized,
				"invalid_credentials",
				"invalid username or password",
				map[string]string{"password": "invalid username or password"},
			)
		}
		token, err := sessions.Sign(user)
		if err != nil {
			return shared.LoginResponse{}, err
		}
		// rpc.SetCookie attaches the HttpOnly Set-Cookie header to the HTTP action response:
		_ = rpc.SetCookie(ctx, sessions.NewSessionCookie(token, secure))
		return shared.LoginResponse{User: user}, nil
	})
}
```

Key server details in [server/main.go](../examples/11-fullstack-crud-app/server/main.go):

- **`rpc.SetCookie(ctx, cookie)`** works directly inside HTTP RPC action handlers (`auth.login` sets `fw_session`, `auth.logout` expires it with `MaxAge: -1`).
- **`app.WithHealthChecks("/healthz", "/readyz")`** and **`app.WithPreWasmStreamSwap()`** are enabled on `a.Handler(...)`.
- **`app.ListenAndServe(addr, handler, app.WithHTTP2(app.HTTP2Options{EnableH2C: true}))`** enables HTTP/2 (`h2c`) with Slowloris-safe timeouts and graceful shutdown.
- Passing `--healthcheck` to the compiled server binary probes `GET /healthz` over loopback, allowing a distroless container with zero `curl`/`wget` binary to run a native Docker `HEALTHCHECK`.

---

## Step 5: Shared SSR + CSR UI (`ui/app.go`)

[ui/app.go](../examples/11-fullstack-crud-app/ui/app.go) builds the entire interactive application using portable Go packages only.

### 5.1 Route Guards & Blocking Data Loaders

`NewApp()` registers a root layout, `/login`, and a guarded `/` dashboard backed by `router.Loaded`:

```go
package tutorialui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/shared"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

type DashboardData struct {
	User  shared.User   `json:"user"`
	Tasks []shared.Task `json:"tasks"`
}

func authGuard(ctx context.Context, _ *router.Context) router.GuardResult {
	me, err := shared.CurrentUser.Call(ctx, shared.CurrentUserRequest{})
	if err != nil || !me.Authenticated || me.User == nil {
		// SafeLocalRedirect prevents open redirects and redirects to /login with HTTP 303.
		return router.SafeLocalRedirect("/login", "/login", 303)
	}
	return router.Allow()
}

func loadDashboard(ctx context.Context, _ *router.Context) (DashboardData, error) {
	me, err := shared.CurrentUser.Call(ctx, shared.CurrentUserRequest{})
	if err != nil {
		return DashboardData{}, err
	}
	list, err := shared.ListTasks.Call(ctx, shared.ListTasksRequest{})
	if err != nil {
		return DashboardData{}, err
	}
	var user shared.User
	if me.User != nil {
		user = *me.User
	}
	return DashboardData{User: user, Tasks: list.Tasks}, nil
}
```

During SSR, `loadDashboard` fetches the authenticated user and task list in-process, renders the full HTML, and serializes `DashboardData` into `<script id="__fw_boot">` so the browser hydrates instantaneously with zero duplicate fetch waterfall.

### 5.2 Headless Accessible Widgets (`a11y.NewTabs` & `a11y.NewDialog`)

TaskForge uses the zero-style WAI-ARIA headless widgets in package `a11y`:

- **`a11y.NewTabs(ctx, a11y.TabsOptions{...})`** manages `role="tablist"`, `role="tab"`, `role="tabpanel"`, `aria-selected`, `aria-controls`, `aria-labelledby`, roving `tabindex`, and `ArrowLeft`/`ArrowRight`/`Home`/`End` keyboard navigation across the **All / Open / Done** filter tabs.
- **`a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true, AnnounceTitle: ...})`** manages `role="dialog"`, `aria-modal="true"`, `aria-labelledby`, `aria-describedby`, `Escape`-to-close, backdrop click dismissal, focus trapping, and focus restoration to the trigger button.

```go
package tutorialui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func FilterTabsAndModal(ctx context.Context) h.Node {
	tabs := a11y.NewTabs(ctx, a11y.TabsOptions{
		Items: []a11y.TabItem{
			{ID: "tasks-tab-all", Label: "All"},
			{ID: "tasks-tab-open", Label: "Open"},
			{ID: "tasks-tab-done", Label: "Done"},
		},
	})
	dialog := a11y.NewDialog(ctx, a11y.DialogOptions{
		CloseOnBackdrop: true,
		AnnounceTitle:   "Create task dialog opened",
	})

	tabItems := append([]h.Item{}, tabs.ListAttrs()...)
	for i, lbl := range []string{"All", "Open", "Done"} {
		btnItems := append([]h.Item{h.Type("button")}, tabs.TabAttrs(i)...)
		btnItems = append(btnItems, h.T(lbl))
		tabItems = append(tabItems, h.Button(btnItems...))
	}

	triggerItems := append([]h.Item{h.Type("button")}, dialog.TriggerAttrs()...)
	triggerItems = append(triggerItems, h.T("New Task"))

	return h.Div(
		h.Div(tabItems...),
		h.Button(triggerItems...),
		h.If(dialog.Open().Get, func(_ context.Context) h.Node {
			dlgItems := append([]h.Item{}, dialog.DialogAttrs()...)
			dlgItems = append(dlgItems, h.H2(append(dialog.TitleAttrs(), h.T("Create Task"))...))
			backdropItems := append([]h.Item{}, dialog.BackdropAttrs()...)
			backdropItems = append(backdropItems, h.Div(dlgItems...))
			return h.Div(backdropItems...)
		}),
	)
}
```

### 5.3 Reactive List Filtering, KPI Memos & Bound RPC Actions

Inside `dashboardPage`:

- `taskList` holds all tasks in an `*rx.KeyedList[string, shared.Task]`.
- `rx.WatchSync` keeps `filteredList` synchronized whenever `taskList.All(t)` or `tabs.Active().Get(t)` changes — running on **both** SSR and client so initial HTML matches hydration 1:1.
- Three pure `rx.NewMemo`s (`totalCount`, `openCount`, `doneCount`) drive the KPI counters.
- `createAct := shared.CreateTask.Bind(ctx)`, `updateAct`, `deleteAct`, and `logoutAct` connect form submissions and row buttons to typed RPC mutations without ever blocking event handlers. Server-side `422` field errors map back onto form signals in one line via `createForm.ApplyRPCError(err)`.

---

## Step 6: Thin WebAssembly Client Entrypoint (`client/main.go`)

Because all UI, routing, styles, and RPC bindings live in `ui`, [client/main.go](../examples/11-fullstack-crud-app/client/main.go) is 15 lines total:

```go
package main

import (
	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/ui"
)

func main() {
	a := ui.NewApp()
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
```

(In the repository, the file starts with `//go:build js && wasm`.)

---

## Step 7: Headless `testkit` Hydration, Keyboard A11y & Leak Testing (`app_test.go`)

[app_test.go](../examples/11-fullstack-crud-app/app_test.go) verifies the entire application in plain `go test` without launching a browser:

1. **`TestEndToEndServerStoreAuthAndCRUD`:** Compiles `./server`, boots the real HTTP/2 binary, tests `/healthz`, `/readyz`, `--healthcheck`, unauthenticated `303` redirect to `/login`, `401` on protected RPCs, `422` validation errors, `HttpOnly`/`SameSite=Lax` login cookie issuance, **HMAC signature & payload tamper rejection**, authenticated SSR HTML assertions, Create/Update/Delete CRUD, process restart persistence verification, and logout cookie expiration.
2. **`TestRouterGuardAndSSRInProcess`:** Uses `testkit.MockQuery` to verify `authGuard` redirection and authenticated SSR output in-process with `env.AssertNoLeaks()`.
3. **`TestInteractiveDashboardFormDialogTabsAndNoLeaks`:** Calls `dom := env.HydrateSSR("/")` (verifying zero hydration mismatches), exercises `a11y.Tabs` clicks and `ArrowRight`/`Home` keyboard shortcuts, opens and `Escape`-closes `a11y.Dialog`, verifies invalid form submissions never fire `CreateTask`, resolves `testkit.DeferredAction` mocks for Create/Update/Delete, checks live KPI updates, and finishes with `env.AssertNoLeaks()`.

Run the entire suite locally:

```powershell
go test -v -count=1 ./examples/11-fullstack-crud-app/...
$env:GOOS='js'; $env:GOARCH='wasm'; go build ./examples/11-fullstack-crud-app/client
```

---

## Step 8: Distroless Docker Deployment (`Dockerfile`)

[examples/11-fullstack-crud-app/Dockerfile](../examples/11-fullstack-crud-app/Dockerfile) builds both the stripped `js/wasm` client bundle (`-trimpath -tags production -ldflags="-s -w"`) and the static Linux server binary (`CGO_ENABLED=0`), then copies only the binary and static assets into `gcr.io/distroless/static-debian12:nonroot`:

```bash
# Build from the repository root:
docker build -f examples/11-fullstack-crud-app/Dockerfile -t taskforge:v1 .

# Run with an explicit persistent signing secret and volume:
docker run --rm -p 8080:8080 \
  -e SESSION_SECRET="$(openssl rand -hex 32)" \
  -e DATA_FILE=/tmp/tasks.json \
  taskforge:v1
```

The container runs as `nonroot:nonroot` with no shell, no package manager, and a built-in `HEALTHCHECK` calling `/app/taskforge-server --healthcheck`.

---

**Previous:** [&larr; 09 — Scaling Go/Wasm &amp; JS Interop](09-scaling-and-js-interop.md) &middot; **Next:** [11 — Coming from React 19 or SolidJS &rarr;](11-coming-from-react-solid.md) &middot; **Up:** [Documentation Index](README.md)
