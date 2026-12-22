//go:build !js || !wasm

// Command server is one instance of the feed. Wire owns admission, drain and
// the tunnel, PostgreSQL holds every shared state, and the instance serves its
// own gRPC service behind the tunnel.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
	"github.com/monstercameron/GoWebFrameWire/identity"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/examples/feedcommit"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/postgres"
	"github.com/monstercameron/GoWebFrameWire/tunnel"
	"github.com/monstercameron/GoWebFrameWire/wire"

	assets "app"
	"app/shared"
	"app/ui"
)

// public turns a refusal into an error that HTTP RPC may send to the caller.
// Any other error stays private and is reported as an internal error.
func public(err error) error {
	var refused interface{ HTTPStatus() int }
	if errors.As(err, &refused) && refused.HTTPStatus() == http.StatusForbidden {
		return rpc.Error(http.StatusForbidden, "permission_denied", "access denied")
	}
	return err
}

func contains(list []string, v string) bool { return slices.Contains(list, v) }

func main() {
	seed := flag.Bool("migrate", false, "install the schema, seed it from standard input and exit")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *seed {
		agents, err := io.ReadAll(os.Stdin)
		if err == nil {
			err = migrate(ctx, os.Getenv("FEED_DSN"), string(agents))
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	cert, key := os.Getenv("TLS_CERT"), os.Getenv("TLS_KEY")
	ca, err := os.ReadFile(os.Getenv("TLS_CA"))
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)

	pool, err := postgres.Open(ctx, os.Getenv("FEED_DSN"))
	if err != nil {
		return err
	}
	defer pool.Close()
	service, err := newService(pool)
	if err != nil {
		return err
	}
	signIn, err := newSessions(pool)
	if err != nil {
		return err
	}

	draining, drainStreams := context.WithCancel(context.Background())
	defer drainStreams()
	serviceAuth, err := wire.New(wire.WithAuthenticator(grpcAudience, grpcAuthenticator{service}))
	if err != nil {
		return err
	}
	grpcServer, err := newGRPC(grpcService{wire: serviceAuth, service: service, draining: draining}, cert, key)
	if err != nil {
		return err
	}
	grpcListener, err := net.Listen("tcp", listenAddr("GRPC_ADDR"))
	if err != nil {
		return err
	}
	go func() { _ = grpcServer.Serve(grpcListener) }()

	routes := map[string]string{}
	for _, method := range []string{shared.MethodList, shared.MethodPublish, shared.MethodWatch, shared.MethodSuggest} {
		routes[method] = "https://" + grpcListener.Addr().String()
	}
	scoped := func(scope string) wire.Admission {
		return func(_ context.Context, p identity.Principal) identity.Outcome {
			if !contains(p.Scopes, scope) {
				return identity.Deny("")
			}
			return identity.Allow()
		}
	}
	web, err := wire.New(
		wire.WithAuthenticator(origin(), authenticator{pool: pool, sessions: signIn}),
		wire.WithRegistry(shared.Registry),
		wire.WithProcedure(shared.ReadFeed, func(ctx context.Context, in shared.FeedArgs) (shared.FeedPage, error) {
			page, err := service.List(ctx, in.FeedID)
			return page, public(err)
		}, scoped("feed:read")),
		// The generated contract's list is the team feed.
		wire.WithProcedure(shared.List, func(ctx context.Context, _ struct{}) ([]shared.Post, error) {
			page, err := service.List(ctx, "team")
			posts := make([]shared.Post, 0, len(page.Posts))
			for _, p := range page.Posts {
				posts = append(posts, shared.Post{ID: p.PostID, Body: p.Body})
			}
			return posts, public(err)
		}, scoped("feed:read")),
		wire.WithProcedure(shared.Publish, func(ctx context.Context, in shared.PublishInput) (shared.Post, error) {
			event, err := service.Publish(ctx, shared.PublishArgs{FeedID: "team", PostID: fmt.Sprintf("rpc-%d", time.Now().UnixNano()), Body: in.Body})
			return shared.Post{ID: event.PostID, Body: event.Body}, public(err)
		}, scoped("feed:write")),
		wire.WithTunnel(tunnel.Config{
			Routes:         routes,
			AllowedOrigins: []string{origin()},
			TLSConfig:      &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			Authorize: func(_ context.Context, p identity.Principal, _ string, _ grpcws.Metadata) identity.Outcome {
				if !contains(p.Scopes, "feed:read") {
					return identity.Deny("")
				}
				return identity.Allow()
			},
			Delegate: delegate,
		}),
	)
	if err != nil {
		return err
	}

	commit, err := feedcommit.NewForAudience(pool, mcpURL())
	if err != nil {
		return err
	}
	tools, toolHandler, err := newMCP(service, commit)
	if err != nil {
		return err
	}
	approve, err := approvalPage(service, signIn)
	if err != nil {
		return err
	}

	options := append([]app.HandlerOption{app.WithAssets(assets.Dist()), app.WithHealthChecks("/healthz", "/readyz"), app.WithSSRMode(app.SSRBuffered)}, web.HealthOptions()...)
	pages := ui.NewApp(web.SSROptions()...).Handler(options...)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><html lang="en"><title>Sign in</title><form method="post" action="/_feed/session"><label>Token <input name="token" type="password"></label><button type="submit">Sign in</button></form></html>`)
	})
	mux.HandleFunc("POST /_feed/session", signIn.signIn)
	mux.Handle("GET /approve/{id}", approve)
	mux.Handle("POST /approve/{id}", approve)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Pages need a session. Procedures and the tunnel are admitted by Wire.
		page := r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/feeds/")
		if page {
			if _, err := signIn.principal(r.Context(), r); err != nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		pages.ServeHTTP(w, r)
	})
	root := http.NewServeMux()
	root.Handle("/mcp", toolHandler)
	root.Handle("/.well-known/oauth-protected-resource/mcp", toolHandler)
	root.Handle("/", web.Wrap(mux))

	srv := &http.Server{Handler: root, ReadHeaderTimeout: 10 * time.Second, HTTP2: &http.HTTP2Config{EnableConnectProtocol: true}}
	listener, err := net.Listen("tcp", listenAddr("ADDR"))
	if err != nil {
		return err
	}
	failed := make(chan error, 2)
	go func() { failed <- srv.ServeTLS(listener, cert, key) }()

	admin := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, runtime.NumGoroutine())
	})}
	adminListener, err := net.Listen("tcp", listenAddr("ADMIN_ADDR"))
	if err != nil {
		return err
	}
	go func() { _ = admin.Serve(adminListener) }()

	jobsDone, jobsDrain := make(chan error, 1), make(chan struct{})
	go func() {
		jobsDone <- commit.RunSummaries(context.Background(), os.Getenv("INSTANCE"), jobsDrain, nil, func(ctx context.Context, s feedcommit.Summary) error {
			_, err := pool.ExecContext(ctx, `INSERT INTO feed_summaries VALUES ($1) ON CONFLICT DO NOTHING`, s.PostID)
			return err
		})
	}()

	ready, _ := json.Marshal(map[string]string{"app": listener.Addr().String(), "grpc": grpcListener.Addr().String(), "admin": adminListener.Addr().String()})
	fmt.Println("READY " + string(ready))

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	deadline, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Subscriptions end first so that subscribers move on. Wire then withdraws
	// readiness, finishes admitted requests and closes the tunnel.
	drainStreams()
	close(jobsDrain)
	for _, step := range []func(context.Context) error{web.Shutdown, tools.Shutdown, serviceAuth.Shutdown, srv.Shutdown, admin.Shutdown} {
		if err := step(deadline); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
	}
	grpcServer.GracefulStop()
	if err := <-jobsDone; err != nil {
		return err
	}
	if err := pool.Close(); err != nil {
		return err
	}
	// Connection goroutines end shortly after their listeners close.
	count := runtime.NumGoroutine()
	for end := time.Now().Add(3 * time.Second); count > 2 && time.Now().Before(end); count = runtime.NumGoroutine() {
		time.Sleep(20 * time.Millisecond)
	}
	fmt.Printf("EXIT goroutines=%d\n", count)
	if count > 2 {
		_ = pprof.Lookup("goroutine").WriteTo(os.Stdout, 1)
	}
	return nil
}

func listenAddr(name string) string {
	if addr := os.Getenv(name); addr != "" {
		return addr
	}
	return "127.0.0.1:0"
}
