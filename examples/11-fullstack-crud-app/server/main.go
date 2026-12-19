//go:build !js || !wasm

// Command server runs the full-stack GoWebFrameWerks HTTP + SSR + RPC server
// for example 11 with HMAC-SHA256 session cookies, persistent JSON task storage,
// health checks, and HTTP/2 support.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/shared"
	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/ui"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

type authUserKey struct{}
type respWriterKey struct{}
type reqHostKey struct{}
type reqSecureKey struct{}

func userFromContext(ctx context.Context) (*shared.User, bool) {
	u, ok := ctx.Value(authUserKey{}).(*shared.User)
	return u, ok && u != nil
}

func isLocalHost(host string) bool {
	if host == "" {
		return true
	}
	h := host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		h = parsed
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func setSessionCookie(ctx context.Context, c *http.Cookie) {
	if w, ok := ctx.Value(respWriterKey{}).(http.ResponseWriter); ok && w != nil {
		http.SetCookie(w, c)
		return
	}
	_ = rpc.SetCookie(ctx, c)
}

func isProtectedProc(name string) bool {
	switch name {
	case shared.Login.Name(), shared.Logout.Name(), shared.CurrentUser.Name():
		return false
	default:
		return true
	}
}

func newServerHandler(store *TaskStore, sessions *SessionManager, assetsDir string) http.Handler {
	var assetsFS fs.FS
	if assetsDir != "" {
		if info, err := os.Stat(assetsDir); err == nil && info.IsDir() {
			assetsFS = os.DirFS(assetsDir)
		}
	}
	return newServerHandlerWithAssets(store, sessions, assetsFS)
}

func newServerHandlerWithAssets(store *TaskStore, sessions *SessionManager, assetsFS fs.FS) http.Handler {
	a := ui.NewApp()

	rpc.WithMiddleware(a, func(next rpc.HandlerFunc) rpc.HandlerFunc {
		return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
			if call != nil {
				if u, ok := sessions.VerifyHeaders(call.Headers); ok {
					uCopy := u
					ctx = context.WithValue(ctx, authUserKey{}, &uCopy)
				} else if isProtectedProc(call.Name) {
					return nil, rpc.Error(http.StatusUnauthorized, "unauthenticated", "authentication required")
				}
			}
			return next(ctx, call, in)
		}
	})

	rpc.Handle(a, shared.CurrentUser, func(ctx context.Context, _ shared.CurrentUserRequest) (shared.CurrentUserResponse, error) {
		u, ok := userFromContext(ctx)
		if !ok {
			return shared.CurrentUserResponse{Authenticated: false}, nil
		}
		cp := *u
		return shared.CurrentUserResponse{Authenticated: true, User: &cp}, nil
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
		secure, _ := ctx.Value(reqSecureKey{}).(bool)
		setSessionCookie(ctx, sessions.NewSessionCookie(token, secure))
		return shared.LoginResponse{User: user}, nil
	})

	rpc.Handle(a, shared.Logout, func(ctx context.Context, _ shared.LogoutRequest) (shared.LogoutResponse, error) {
		secure, _ := ctx.Value(reqSecureKey{}).(bool)
		setSessionCookie(ctx, sessions.ClearSessionCookie(secure))
		return shared.LogoutResponse{OK: true}, nil
	})

	rpc.Handle(a, shared.ListTasks, func(_ context.Context, in shared.ListTasksRequest) (shared.ListTasksResponse, error) {
		return shared.ListTasksResponse{Tasks: store.List(in.Status)}, nil
	})

	rpc.Handle(a, shared.CreateTask, func(_ context.Context, in shared.CreateTaskInput) (shared.CreateTaskResponse, error) {
		if errs := shared.CreateTaskSchema.Validate(in); errs.HasErrors() {
			return shared.CreateTaskResponse{}, rpc.Error(
				http.StatusUnprocessableEntity,
				"validation_failed",
				"please fix the task validation errors",
				errs.FieldErrors(),
			)
		}
		task, err := store.Create(in)
		if err != nil {
			return shared.CreateTaskResponse{}, err
		}
		return shared.CreateTaskResponse{Task: task}, nil
	})

	rpc.Handle(a, shared.UpdateTask, func(_ context.Context, in shared.UpdateTaskInput) (shared.UpdateTaskResponse, error) {
		if errs := shared.UpdateTaskSchema.Validate(in); errs.HasErrors() {
			return shared.UpdateTaskResponse{}, rpc.Error(
				http.StatusUnprocessableEntity,
				"validation_failed",
				"please fix the task validation errors",
				errs.FieldErrors(),
			)
		}
		task, err := store.Update(in)
		if err != nil {
			if errors.Is(err, ErrTaskNotFound) {
				return shared.UpdateTaskResponse{}, rpc.Error(http.StatusNotFound, "not_found", "task not found")
			}
			return shared.UpdateTaskResponse{}, err
		}
		return shared.UpdateTaskResponse{Task: task}, nil
	})

	rpc.Handle(a, shared.DeleteTask, func(_ context.Context, in shared.DeleteTaskRequest) (shared.DeleteTaskResponse, error) {
		if strings.TrimSpace(in.ID) == "" {
			return shared.DeleteTaskResponse{}, rpc.Error(
				http.StatusBadRequest,
				"invalid_id",
				"task id is required",
				map[string]string{"id": "task id is required"},
			)
		}
		if err := store.Delete(in.ID); err != nil {
			if errors.Is(err, ErrTaskNotFound) {
				return shared.DeleteTaskResponse{}, rpc.Error(http.StatusNotFound, "not_found", "task not found")
			}
			return shared.DeleteTaskResponse{}, err
		}
		return shared.DeleteTaskResponse{DeletedID: in.ID}, nil
	})

	opts := []app.HandlerOption{
		app.WithHealthChecks("/healthz", "/readyz"),
		app.WithPreWasmStreamSwap(),
	}
	if assetsFS != nil {
		opts = append(opts, app.WithAssets(assetsFS))
	}

	core := a.Handler(opts...)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Emit an explicit HTTP 303 See Other redirect for unauthenticated GET /
		// so browsers and HTTP clients update the URL bar to /login cleanly,
		// complementing the client/SSR router.WithGuard(SafeLocalRedirect).
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			if _, ok := sessions.VerifyHeaders(r.Header); !ok {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
				return
			}
		}

		secure := r.TLS != nil || (!isLocalHost(r.Host) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
		ctx := context.WithValue(r.Context(), respWriterKey{}, w)
		ctx = context.WithValue(ctx, reqHostKey{}, r.Host)
		ctx = context.WithValue(ctx, reqSecureKey{}, secure)
		core.ServeHTTP(w, r.WithContext(ctx))
	})
}

func runHealthcheck(addr string) error {
	target := addr
	if strings.HasPrefix(target, ":") {
		target = "127.0.0.1" + target
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + target + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("healthcheck returned non-200 status")
	}
	return nil
}

func main() {
	addr := assets.Addr(":8080")
	for _, arg := range os.Args[1:] {
		if arg == "--healthcheck" {
			if err := runHealthcheck(addr); err != nil {
				log.Printf("healthcheck failed: %v", err)
				os.Exit(1)
			}
			return
		}
	}

	dataFile := os.Getenv("DATA_FILE")
	if dataFile == "" {
		dataFile = "data/tasks.json"
	}
	store, err := NewTaskStore(dataFile)
	if err != nil {
		log.Fatalf("init task store: %v", err)
	}

	secret := []byte(os.Getenv("SESSION_SECRET"))
	sessions := NewSessionManager(secret, 24*time.Hour)

	var assetsFS fs.FS
	if assetsDir := os.Getenv("ASSETS_DIR"); assetsDir != "" {
		if info, err := os.Stat(assetsDir); err == nil && info.IsDir() {
			assetsFS = os.DirFS(assetsDir)
		}
	} else {
		assetsFS = assets.MustOpen("examples/11-fullstack-crud-app")
	}
	handler := newServerHandlerWithAssets(store, sessions, assetsFS)

	log.Printf("TaskForge listening on %s (store=%s)", addr, dataFile)
	if err := app.ListenAndServe(addr, handler, app.WithHTTP2(app.HTTP2Options{
		EnableH2C: true,
	})); err != nil {
		log.Fatal(err)
	}
}
