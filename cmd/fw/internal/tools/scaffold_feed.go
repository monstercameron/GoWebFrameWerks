package tools

import (
	"fmt"
	"testing/fstest"
)

const (
	feedWidgetsVersion = "v0.15.3"
	feedWireVersion    = "v0.3.0"
	feedSQLVersion     = "v0.3.0"
)

// feedSelection is the generation selection the template ships with. Tool
// examples are listed with tools disabled.
const feedSelection = `{
  "contract": "shared",
  "ui": "ui",
  "forms": [
    {"type": "PublishInput", "idPrefix": "feed", "submit": "Publish", "fields": [{"name": "Body", "label": "Post", "input": "textarea"}]}
  ],
  "tables": [
    {"type": "Post", "caption": "Posts", "columns": [{"name": "ID"}, {"name": "Body", "label": "Text"}]}
  ],
  "tools": [
    {"procedure": "feed.publish", "description": "Publish one post to the feed"}
  ]
}
`

func feedTemplateFiles(modName string) map[string]string {
	files := feedHandWrittenFiles(modName)
	// The generated files ship with the template, so the app builds without
	// running fw generate, and they cannot drift from what it writes.
	generated, err := renderFeed(fstest.MapFS{"shared/feed.go": {Data: []byte(files["shared/feed.go"])}}, modName, []byte(feedSelection))
	if err != nil {
		panic(fmt.Sprintf("feed template: %v", err)) // a constant input failed to render
	}
	for path, content := range generated {
		files[path] = content
	}
	return files
}

func feedHandWrittenFiles(modName string) map[string]string {
	return map[string]string{
		"go.mod": fmt.Sprintf(`module %s

go 1.28rc1

require (
	github.com/monstercameron/GoWebFrameWerks %s
	github.com/monstercameron/GoWebFrameWidgets %s
	github.com/monstercameron/GoWebFrameWire %s
	github.com/monstercameron/GoWebFrameWire/providers/sql %s
)
`, modName, PinnedFrameworkVersion(), feedWidgetsVersion, feedWireVersion, feedSQLVersion),
		"assets.go": defaultTemplateFiles(modName)["assets.go"],
		"shared/feed.go": `// Package shared defines the feed payloads used by browser, server and native callers.
package shared

import "github.com/monstercameron/GoWebFrameWerks/rpc"

// Post is one published feed item.
type Post struct {
	ID   string ` + "`json:\"id\"`" + `
	Body string ` + "`json:\"body\"`" + `
}

// PublishInput is the editable body accepted by Publish.
type PublishInput struct {
	Body string ` + "`json:\"body\"`" + `
}

// Registry contains the feed procedures shared by the Wasm and server apps.
var Registry = rpc.NewRegistry()

// List returns the current feed.
var List = rpc.Query[struct{}, []Post](Registry, "feed.list")

// Publish adds one feed item.
var Publish = rpc.Action[PublishInput, Post](Registry, "feed.publish")
`,
		"ui/app.go": fmt.Sprintf(`package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"

	"%s/shared"
)

func feedPage(ctx context.Context, _ *router.Context) h.Node {
	feed := shared.List.Resource(ctx, func(*rx.Track) struct{} { return struct{}{} })
	publish := shared.Publish.Bind(ctx)
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		if _, ok := publish.Data(t); ok {
			feed.Refetch()
		}
	})
	// PublishInputForm and PostTable are generated from shared by fw generate.
	form := PublishInputForm(publish.IsPending, func(in shared.PublishInput) bool {
		if in.Body == "" {
			return false
		}
		publish.Submit(in)
		return true
	})
	return h.Main(
		h.H1(h.T("Shared feed")),
		widgets.Card(ctx, widgets.CardOpts{
			Title: kit.Lit("Publish a post"),
			Body:  func(context.Context) h.Node { return form },
		}),
		h.P(h.Role("status"), h.Text(func(t *rx.Track) string {
			if publish.Err(t) != nil {
				return "The post could not be published."
			}
			if publish.IsPending(t) {
				return "Publishing…"
			}
			if post, ok := publish.Data(t); ok {
				return "Published " + post.ID
			}
			return "Posts are shared through one typed RPC contract."
		})),
		h.Suspense(h.P(h.T("Loading feed…")), func(context.Context) h.Node {
			return h.Await(feed, func(_ context.Context, value rx.Read[[]shared.Post]) h.Node {
				items := value.Peek()
				children := make([]h.Item, 0, len(items))
				for _, post := range items {
					children = append(children, h.Li(h.T(post.Body)))
				}
				return h.Div(h.Ul(children...), PostTable(items))
			})
		}),
	)
}

// NewApp builds the shared browser and server app.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(feedPage)
	return app.New(mux, app.WithRPC(shared.Registry))
}
`, modName),
		"cmd/client/main.go": fmt.Sprintf(`//go:build js && wasm

package main

import "%s/ui"

func main() {
	_ = ui.NewApp().Mount("#app")
}
`, modName),
		"cmd/server/main.go": fmt.Sprintf(`//go:build !js || !wasm

// Command server serves the feed. Wire owns admission, drain, shutdown, health
// and the authenticated status endpoint; Werks renders pages and runs the RPCs.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWire/config"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/postgres"
	"github.com/monstercameron/GoWebFrameWire/wire"

	"%s/shared"
	"%s/ui"
)

// registerFeed serves the shared procedures from PostgreSQL, or from process
// memory when pool is nil.
func registerFeed(a *app.App, pool *sql.DB) {
	// A retry with the same Idempotency-Key returns the first result instead of
	// publishing again. This store is per process; a shared deployment needs a
	// store that every instance reads.
	rpc.WithMiddleware(a.RPCRegistry(), rpc.IdempotencyMiddleware(rpc.NewMemoryIdempotencyStore(), time.Minute))
	var mu sync.Mutex
	posts := []shared.Post{{ID: "post-1", Body: "Welcome to the shared feed."}}
	rpc.Handle(a, shared.List, func(ctx context.Context, _ struct{}) ([]shared.Post, error) {
		if pool != nil {
			rows, err := pool.QueryContext(ctx, "SELECT id, body FROM feed_posts ORDER BY id")
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var result []shared.Post
			for rows.Next() {
				var post shared.Post
				if err := rows.Scan(&post.ID, &post.Body); err != nil {
					return nil, err
				}
				result = append(result, post)
			}
			return result, rows.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]shared.Post(nil), posts...), nil
	})
	rpc.Handle(a, shared.Publish, func(ctx context.Context, input shared.PublishInput) (shared.Post, error) {
		if pool != nil {
			var id int64
			err := pool.QueryRowContext(ctx, "INSERT INTO feed_posts (body) VALUES ($1) RETURNING id", input.Body).Scan(&id)
			return shared.Post{ID: strconv.FormatInt(id, 10), Body: input.Body}, err
		}
		mu.Lock()
		defer mu.Unlock()
		post := shared.Post{ID: "post-" + strconv.Itoa(len(posts)+1), Body: input.Body}
		posts = append(posts, post)
		return post, nil
	})
}

// wireOptions reads the Wire document that fw serve writes to standard input.
// Started any other way, the server has no document and uses the defaults.
func wireOptions(stdin *os.File) ([]wire.Option, error) {
	info, err := stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice != 0 {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(stdin, 1<<20+1))
	if err != nil || len(data) == 0 {
		return nil, err
	}
	settings, err := config.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return []wire.Option{wire.WithDrainDelay(settings.DrainDelay)}, nil
}

func main() {
	options, err := wireOptions(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	var pool *sql.DB
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		pool, err = postgres.Open(context.Background(), dsn)
		if err != nil {
			log.Fatal(err)
		}
		defer pool.Close()
		if err := pool.Ping(); err != nil {
			log.Fatal(err)
		}
		options = append(options, wire.WithRequiredCheck("database", pool.PingContext))
	}
	a := ui.NewApp()
	registerFeed(a, pool)
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	token := os.Getenv("FEED_TOKEN")
	if token == "" {
		token = "development-only-change-me"
	}
	// Without FEED_OPERATOR_TOKEN every status request is refused.
	server, handler, err := newHandler(a, token, os.Getenv("FEED_OPERATOR_TOKEN"), options...)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	select {
	case err := <-failed:
		log.Fatal(err)
	case <-ctx.Done():
	}
	// Withdraw readiness and finish admitted requests, then close the listener.
	deadline, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := server.Shutdown(deadline); err != nil {
		log.Print(err)
	}
	if err := srv.Shutdown(deadline); err != nil {
		log.Print(err)
	}
}
`, modName, modName),
		"cmd/server/server.go": fmt.Sprintf(`//go:build !js || !wasm

package main

import (
	"context"
	"crypto/subtle"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWire/identity"
	"github.com/monstercameron/GoWebFrameWire/operator"
	"github.com/monstercameron/GoWebFrameWire/wire"

	assets "%s"
)

const (
	applicationID = "feed"
	statusPath    = "/operator/status"
	statusScope   = "status:read"
)

// operatorAuth accepts the operator bearer token and nothing else. Replace it
// with your identity provider.
type operatorAuth struct{ token string }

func (a operatorAuth) Authenticate(_ context.Context, credential identity.Credential, audience string) (identity.Principal, identity.Outcome) {
	got, ok := strings.CutPrefix(credential.Header().Get("Authorization"), "Bearer ")
	if !ok || a.token == "" || subtle.ConstantTimeCompare([]byte(got), []byte(a.token)) != 1 {
		return identity.Principal{}, identity.Unauthenticated()
	}
	return identity.Principal{
		Subject: "operator", Issuer: applicationID, Tenant: applicationID, Audience: audience,
		Scopes: []string{statusScope}, Revision: 1, ExpiresAt: time.Now().Add(time.Minute),
	}, identity.Allow()
}

func requireFeedSession(next http.Handler, token string) http.Handler {
	return wire.Chain(next, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				next.ServeHTTP(w, r)
				return
			}
			cookie, err := r.Cookie("feed_session")
			if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) != 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
}

func createFeedSession(w http.ResponseWriter, r *http.Request, token string) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := r.ParseForm(); err != nil || subtle.ConstantTimeCompare([]byte(r.FormValue("token")), []byte(token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "feed_session", Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

// newHandler builds the Wire server and the routes it serves. The caller shuts
// the server down.
func newHandler(a *app.App, sessionToken, operatorToken string, options ...wire.Option) (*wire.Server, http.Handler, error) {
	readStatus, err := identity.NewOperation("feed.status.read")
	if err != nil {
		return nil, nil, err
	}
	options = append(options,
		wire.WithAuthenticator(applicationID, operatorAuth{operatorToken}),
		wire.WithOperation(readStatus, func(_ context.Context, p identity.Principal) identity.Outcome {
			if !slices.Contains(p.Scopes, statusScope) {
				return identity.Deny("")
			}
			return identity.Allow()
		}))
	server, err := wire.New(options...)
	if err != nil {
		return nil, nil, err
	}
	monitor, err := operator.New(server, operator.Config{
		ApplicationID: applicationID,
		Operation:     readStatus,
		Access: func(_ context.Context, p identity.Principal, id string) identity.Outcome {
			if p.Tenant != id || !slices.Contains(p.Scopes, statusScope) {
				return identity.Deny("")
			}
			return identity.Allow()
		},
		// The static token has one revision. Consult your session store here.
		Revision: func(context.Context, identity.Principal) (uint64, error) { return 1, nil },
	})
	if err != nil {
		return nil, nil, err
	}
	serverOptions := []app.HandlerOption{app.WithAssets(assets.Dist()), app.WithHealthChecks("/healthz", "/readyz"), app.WithSSRMode(app.SSRBuffered)}
	pages := http.NewServeMux()
	pages.HandleFunc("POST /_feed/session", func(w http.ResponseWriter, r *http.Request) { createFeedSession(w, r, sessionToken) })
	pages.Handle("/", requireFeedSession(a.Handler(append(serverOptions, server.HealthOptions()...)...), sessionToken))
	root := http.NewServeMux()
	// Handler authenticates and admits by itself, so it is not wrapped again.
	root.Handle(statusPath, monitor.Handler())
	root.Handle("/", server.Wrap(pages))
	return server, root, nil
}
`, modName),
		"cmd/server/server_test.go": fmt.Sprintf(`//go:build !js || !wasm

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"%s/ui"
)

func TestStatusNeedsTheOperatorToken(t *testing.T) {
	for _, tc := range []struct {
		name, operatorToken, header, value string
		want                               int
	}{
		{"no credential", "operator-secret", "", "", http.StatusUnauthorized},
		{"wrong token", "operator-secret", "Authorization", "Bearer guess", http.StatusUnauthorized},
		{"feed session cookie", "operator-secret", "Cookie", "feed_session=session-secret", http.StatusUnauthorized},
		{"no operator token configured", "", "Authorization", "Bearer ", http.StatusUnauthorized},
		{"operator", "operator-secret", "Authorization", "Bearer operator-secret", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := ui.NewApp()
			registerFeed(a, nil)
			server, handler, err := newHandler(a, "session-secret", tc.operatorToken)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Shutdown(context.Background())
			request := httptest.NewRequest(http.MethodGet, statusPath, nil)
			if tc.header != "" {
				request.Header.Set(tc.header, tc.value)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.want {
				t.Fatalf("got %%d, want %%d: %%s", response.Code, tc.want, response.Body)
			}
			if got := strings.Contains(response.Body.String(), "application_id"); got != (tc.want == http.StatusOK) {
				t.Errorf("status body shown = %%t for status %%d", got, response.Code)
			}
		})
	}
}

// TestFeedPagesAndRPCNeedTheSession checks that the page and both procedures
// refuse a caller without the feed session, before any procedure runs.
func TestFeedPagesAndRPCNeedTheSession(t *testing.T) {
	a := ui.NewApp()
	registerFeed(a, nil)
	server, handler, err := newHandler(a, "session-secret", "")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Shutdown(context.Background())
	for _, tc := range []struct{ name, method, path, body string }{
		{"page", http.MethodGet, "/", ""},
		{"query", http.MethodPost, "/_fw/rpc/feed.list", "{}"},
		{"action", http.MethodPost, "/_fw/rpc/feed.publish", "{\"body\":\"anonymous\"}"},
	} {
		request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("%%s without the session got %%d, want 401", tc.name, response.Code)
		}
	}
}

// TestFeedPublishRetryCommitsOnce replays a publish with the same
// Idempotency-Key, as a client does after a lost reply. The post must appear
// once, and a different key must still publish.
func TestFeedPublishRetryCommitsOnce(t *testing.T) {
	a := ui.NewApp()
	registerFeed(a, nil)
	server, handler, err := newHandler(a, "session-secret", "")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Shutdown(context.Background())
	session := httptest.NewRecorder()
	form := httptest.NewRequest(http.MethodPost, "/_feed/session", strings.NewReader("token=session-secret"))
	form.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	handler.ServeHTTP(session, form)
	if session.Code != http.StatusNoContent {
		t.Fatalf("session got %%d, want 204", session.Code)
	}
	cookies := session.Result().Cookies()
	call := func(path, key, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		if key != "" {
			request.Header.Set("Idempotency-Key", key)
		}
		for _, c := range cookies {
			request.AddCookie(c)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	for _, key := range []string{"retry-1", "retry-1", "retry-2"} {
		body := "lost reply"
		if key == "retry-2" {
			body = "second post"
		}
		if response := call("/_fw/rpc/feed.publish", key, "{\"body\":\""+body+"\"}"); response.Code != http.StatusOK {
			t.Fatalf("publish %%s got %%d: %%s", key, response.Code, response.Body)
		}
	}
	list := call("/_fw/rpc/feed.list", "", "{}")
	if list.Code != http.StatusOK {
		t.Fatalf("list got %%d: %%s", list.Code, list.Body)
	}
	if got := strings.Count(list.Body.String(), "lost reply"); got != 1 {
		t.Errorf("retried post appears %%d times, want 1: %%s", got, list.Body)
	}
	if got := strings.Count(list.Body.String(), "second post"); got != 1 {
		t.Errorf("post with a new key appears %%d times, want 1: %%s", got, list.Body)
	}
}

func TestShutdownRefusesNewRequests(t *testing.T) {
	a := ui.NewApp()
	registerFeed(a, nil)
	server, handler, err := newHandler(a, "session-secret", "")
	if err != nil {
		t.Fatal(err)
	}
	get := func() int {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		return response.Code
	}
	if got := get(); got != http.StatusOK {
		t.Fatalf("got %%d before shutdown, want 200", got)
	}
	if err := server.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := get(); got != http.StatusServiceUnavailable {
		t.Fatalf("got %%d after shutdown, want 503", got)
	}
}
`, modName),
		"cmd/feedctl/main.go": fmt.Sprintf(`//go:build !js || !wasm

// Command feedctl is a native client of the shared contract. With an argument
// it publishes that text, then it prints the feed. It reads FEED_URL and
// FEED_TOKEN.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc"

	"%s/shared"
)

func main() {
	base := os.Getenv("FEED_URL")
	if base == "" {
		base = "http://localhost:8080"
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		log.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	response, err := client.PostForm(base+"/_feed/session", url.Values{"token": {os.Getenv("FEED_TOKEN")}})
	if err != nil {
		log.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		log.Fatalf("session: %%s", response.Status)
	}
	ctx := rpc.WithHTTPClient(rpc.WithBaseURL(context.Background(), base), client)
	if len(os.Args) > 1 {
		if _, err := shared.Publish.Call(ctx, shared.PublishInput{Body: os.Args[1]}); err != nil {
			log.Fatal(err)
		}
	}
	posts, err := shared.List.Call(ctx, struct{}{})
	if err != nil {
		log.Fatal(err)
	}
	for _, post := range posts {
		fmt.Println(post.ID, post.Body)
	}
}
`, modName),
		"README.md": `# Shared feed

Generated by fw new --template=feed. The same Go types and typed RPC procedures
are used by the Wasm client, the server and the native client in cmd/feedctl.
Widgets supplies the card around the post form, and Wire serves the application.

## Run locally

go mod tidy
fw check
go test ./...
fw build
FEED_TOKEN=change-me go run ./cmd/server

Exchange FEED_TOKEN for a HttpOnly session with POST /_feed/session using a
token form field, then open http://localhost:8080. Without DATABASE_URL the
starter stores posts in process memory.

## Generate from the contract

fw.gen.json selects the form fields, table columns and tool examples taken from
the shared package. Only what it names is generated:

- ui/fw_gen.go: PublishInputForm and PostTable
- shared/fw_tools_gen.go: ToolExamples, disabled unless an entry says
  "enabled": true

After editing the contract or the selection, run fw generate. It writes nothing
when nothing changed, and it refuses to overwrite a generated file you edited
(fw generate --force overwrites it). Put your own code in other files. The
generated files are ordinary Go, so the app builds without running it.

## Where serve, migrate and status run

- Serve: cmd/server calls wire.New, wraps the routes with Server.Wrap, installs
  Server.HealthOptions on the Werks handler (/healthz, /readyz) and calls
  Server.Shutdown on SIGINT and SIGTERM. fw serve --wire wire.json --app
  /absolute/path/server validates wire.json with fw-wire, then passes it to the
  server on standard input; the server applies drainDelay. It resolves no
  secrets.
- Migrate: Wire has no server-side migrate adapter. Migration goes through
  fw-wire (providers/sql/migrate): fw migrate plan scripts/001_feed.json, then
  fw migrate apply scripts/001_feed.json with WIRE_MIGRATION_DSN set. Run it
  before starting a server with DATABASE_URL.
- Status: operator.New(...).Handler() serves GET /operator/status to the bearer
  of FEED_OPERATOR_TOKEN only; unset, every request is refused. Put TLS in front
  of the server, then run WIRE_STATUS_TOKEN=... fw status
  --url https://host/operator/status --app feed.
`,
		"wire.json": "{\"drainDelay\": \"5s\"}\n",
		"scripts/001_feed.json": `{"engine":"postgres","steps":[{"version":1,"name":"feed_posts","sql":"CREATE TABLE feed_posts (id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, body TEXT NOT NULL)"}]}
`,
		"fw.gen.json":   feedSelection,
		"dist/.gitkeep": "",
	}
}
