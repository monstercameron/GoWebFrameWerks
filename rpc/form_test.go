//go:build !js || !wasm

package rpc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestProgressiveFormSSRAndServerHTMLPost(t *testing.T) {
	type CreateTodoIn struct {
		Title string `json:"title"`
	}
	type CreateTodoOut struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}

	form := rpc.DefineForm[CreateTodoIn, CreateTodoOut]("todos.create")
	if form.Endpoint != "/_rpc/form/todos.create" {
		t.Fatalf("unexpected default endpoint: %q", form.Endpoint)
	}

	reg := rpc.NewRegistry()
	formHandler := rpc.HandleForm(
		reg,
		form,
		func(values map[string][]string) (CreateTodoIn, error) {
			title := ""
			if vs := values["title"]; len(vs) > 0 {
				title = strings.TrimSpace(vs[0])
			}
			if title == "" {
				return CreateTodoIn{}, errors.New("title is required")
			}
			return CreateTodoIn{Title: title}, nil
		},
		func(ctx context.Context, in CreateTodoIn) (CreateTodoOut, error) {
			rpc.Revalidate(ctx, "todos")
			return CreateTodoOut{ID: "todo-1", Title: in.Title}, nil
		},
	)

	mux := http.NewServeMux()
	mux.Handle("/_fw/rpc/", reg.HTTPHandler())
	mux.Handle(form.Endpoint, formHandler)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Disable redirect following so we can assert 303 See Other directly.
	noRedirectClient := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. Plain HTML urlencoded POST with safe _redirect -> 303 See Other + X-FW-Revalidate.
	fv := url.Values{"title": {"Buy milk"}, "_redirect": {"/todos?created=1"}}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+form.Endpoint, strings.NewReader(fv.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := noRedirectClient.Do(req)
	if err != nil {
		t.Fatalf("form POST failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 See Other, got %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/todos?created=1" {
		t.Fatalf("expected safe redirect Location /todos?created=1, got %q", loc)
	}
	if rev := resp.Header.Get(rpc.HeaderRevalidateTags); rev != "todos" {
		t.Fatalf("expected %s=todos, got %q", rpc.HeaderRevalidateTags, rev)
	}

	// 2. Open-redirect attempts MUST fall back safely to "/".
	for _, evil := range []string{"https://evil.example", "//evil.example", `/\evil.example`, "javascript:alert(1)"} {
		ev := url.Values{"title": {"Safe"}, "_redirect": {evil}}
		r, _ := http.NewRequest(http.MethodPost, srv.URL+form.Endpoint, strings.NewReader(ev.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := noRedirectClient.Do(r)
		if err != nil {
			t.Fatalf("form POST (%q) failed: %v", evil, err)
		}
		res.Body.Close()
		if loc := res.Header.Get("Location"); loc != "/" {
			t.Fatalf("open redirect %q was not neutralized: got Location=%q", evil, loc)
		}
	}

	// 3. Multipart form-data POST with Accept: application/json -> 200 JSON.
	var mbuf bytes.Buffer
	mw := multipart.NewWriter(&mbuf)
	_ = mw.WriteField("title", "Multipart item")
	_ = mw.Close()
	mreq, _ := http.NewRequest(http.MethodPost, srv.URL+form.Endpoint, &mbuf)
	mreq.Header.Set("Content-Type", mw.FormDataContentType())
	mreq.Header.Set("Accept", "application/json")
	mresp, err := noRedirectClient.Do(mreq)
	if err != nil {
		t.Fatalf("multipart POST failed: %v", err)
	}
	defer mresp.Body.Close()
	if mresp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for JSON multipart POST, got %d", mresp.StatusCode)
	}
	var out CreateTodoOut
	if err := json.NewDecoder(mresp.Body).Decode(&out); err != nil {
		t.Fatalf("decode JSON form response failed: %v", err)
	}
	if out.Title != "Multipart item" {
		t.Fatalf("expected Title=Multipart item, got %q", out.Title)
	}

	// 4. Cross-site CSRF POST -> 403 Forbidden.
	creq, _ := http.NewRequest(http.MethodPost, srv.URL+form.Endpoint, strings.NewReader(fv.Encode()))
	creq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	creq.Header.Set("Sec-Fetch-Site", "cross-site")
	cresp, err := noRedirectClient.Do(creq)
	if err != nil {
		t.Fatalf("CSRF form POST failed: %v", err)
	}
	cresp.Body.Close()
	if cresp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for cross-site POST, got %d", cresp.StatusCode)
	}

	// 5. Decode error -> 400 Bad Request.
	breq, _ := http.NewRequest(http.MethodPost, srv.URL+form.Endpoint, strings.NewReader(url.Values{"title": {"   "}}.Encode()))
	breq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	bresp, err := noRedirectClient.Do(breq)
	if err != nil {
		t.Fatalf("bad form POST failed: %v", err)
	}
	bresp.Body.Close()
	if bresp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request on decode error, got %d", bresp.StatusCode)
	}

	// 6. GET rejected -> 405 Method Not Allowed.
	greq, _ := http.NewRequest(http.MethodGet, srv.URL+form.Endpoint, nil)
	gresp, err := noRedirectClient.Do(greq)
	if err != nil {
		t.Fatalf("GET form failed: %v", err)
	}
	gresp.Body.Close()
	if gresp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 Method Not Allowed on GET, got %d", gresp.StatusCode)
	}
}

func TestUseFormProgressiveEnhancementAndAttrs(t *testing.T) {
	type LoginIn struct {
		Email string `json:"email"`
	}
	type LoginOut struct {
		Token string `json:"token"`
	}

	loginForm := rpc.DefineForm[LoginIn, LoginOut]("auth.login")
	reg := rpc.NewRegistry()
	listTodos := rpc.Query[struct{}, string](reg, "auth.profile", rpc.WithTags("profile"), rpc.WithStaleTime(time.Minute))
	rpc.Handle(reg, listTodos, func(_ context.Context, _ struct{}) (string, error) {
		return "alice", nil
	})
	_ = rpc.HandleForm(
		reg,
		loginForm,
		func(values map[string][]string) (LoginIn, error) {
			return LoginIn{Email: values["email"][0]}, nil
		},
		func(ctx context.Context, in LoginIn) (LoginOut, error) {
			rpc.Revalidate(ctx, "profile")
			return LoginOut{Token: "tok-" + in.Email}, nil
		},
	)

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	cache := rpc.NewQueryCache()
	client := rpc.NewClient(rpc.WithClientCache(cache))

	ctx = rpc.WithBaseURL(ctx, srv.URL)
	ctx = rpc.WithClient(ctx, client)
	ctx = rpc.ProvideQueryCache(ctx, cache)

	email := ""
	fh := rpc.UseForm(
		ctx,
		loginForm,
		func() (LoginIn, error) { return LoginIn{Email: email}, nil },
		rpc.WithFormValidate[LoginIn, LoginOut](func(in LoginIn) error {
			if !strings.Contains(in.Email, "@") {
				return errors.New("invalid email")
			}
			return nil
		}),
	)

	// Verify Attrs() contains method="post", action="/_rpc/form/auth.login", and submit handler.
	attrs := fh.Form()
	grp, ok := attrs.(view.ItemGroup)
	if !ok {
		t.Fatalf("expected view.ItemGroup from Attrs(), got %T", attrs)
	}
	var gotMethod, gotAction string
	var submitHandler *view.EventHandler
	for _, it := range grp.Items {
		switch x := it.(type) {
		case view.Attr:
			if x.Name == "method" {
				gotMethod = x.Value
			}
			if x.Name == "action" {
				gotAction = x.Value
			}
		case view.EventHandler:
			if x.Event == "submit" {
				cp := x
				submitHandler = &cp
			}
		}
	}
	if gotMethod != "post" || gotAction != "/_rpc/form/auth.login" || submitHandler == nil {
		t.Fatalf("unexpected form attrs: method=%q action=%q submit=%v", gotMethod, gotAction, submitHandler != nil)
	}
	_ = h.Form(attrs)

	// Client-side validation error prevents RPC call.
	email = "not-an-email"
	if _, err := fh.SubmitSync(ctx); err == nil || err.Error() != "invalid email" {
		t.Fatalf("expected validation error, got %v", err)
	}
	res := fh.Result(rx.Untracked())
	if !res.Submitted || res.HasData || res.Err == nil {
		t.Fatalf("unexpected FormResult after validation error: %+v", res)
	}

	// Valid submit via intercepted submit event prevents default & runs typed RPC.
	email = "alice@example.com"
	prevented := false
	submitHandler.Fn(view.EventData{
		PreventFn: func() { prevented = true },
	})
	if !prevented {
		t.Fatalf("expected OnSubmit handler to call PreventDefault()")
	}
	waitFor(t, "form submit RPC result", func() bool {
		out, ok := fh.Data(rx.Untracked())
		return ok && out.Token == "tok-alice@example.com" && !fh.IsPending(rx.Untracked()) && fh.Err(rx.Untracked()) == nil
	})
}
