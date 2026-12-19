//go:build !js || !wasm

package crudapp_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/shared"
	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/ui"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate free port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func startServerBinary(t *testing.T, binPath, addr, dataFile, secret string) (*exec.Cmd, func()) {
	t.Helper()
	cmd := exec.Command(binPath)
	cmd.Env = append(os.Environ(),
		"ADDR="+addr,
		"DATA_FILE="+dataFile,
		"SESSION_SECRET="+secret,
		"ASSETS_DIR="+filepath.Dir(dataFile),
	)
	var logs bytes.Buffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server binary: %v", err)
	}

	stop := func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}

	client := &http.Client{Timeout: 250 * time.Millisecond}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return cmd, stop
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	stop()
	t.Fatalf("server on %s did not become healthy in time; logs:\n%s", addr, logs.String())
	return nil, nil
}

func postRPC(t *testing.T, client *http.Client, baseURL, proc, body string, cookie *http.Cookie) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, baseURL+"/_fw/rpc/"+proc, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request %s: %v", proc, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", proc, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body %s: %v", proc, err)
	}
	return resp, raw
}

func TestEndToEndServerStoreAuthAndCRUD(t *testing.T) {
	tmpDir := t.TempDir()
	binName := "taskforge-server"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(tmpDir, binName)

	buildCmd := exec.Command("go", "build", "-o", binPath, "./server")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./server failed: %v\n%s", err, string(out))
	}

	dataFile := filepath.Join(tmpDir, "tasks.json")
	secret := "dogfood-hmac-secret-key-for-testing-v1"

	addr1 := freeAddr(t)
	baseURL1 := "http://" + addr1
	_, stop1 := startServerBinary(t, binPath, addr1, dataFile, secret)
	defer stop1()

	noRedirectClient := &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. Health & readiness endpoints + distroless --healthcheck flag.
	for _, ep := range []struct {
		path string
		want string
	}{
		{"/healthz", `"ok"`},
		{"/readyz", `"ready"`},
	} {
		resp, err := noRedirectClient.Get(baseURL1 + ep.path)
		if err != nil {
			t.Fatalf("GET %s: %v", ep.path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), ep.want) {
			t.Fatalf("GET %s: status=%d body=%s", ep.path, resp.StatusCode, string(raw))
		}
	}

	hcCmd := exec.Command(binPath, "--healthcheck")
	hcCmd.Env = append(os.Environ(), "ADDR="+addr1)
	if out, err := hcCmd.CombinedOutput(); err != nil {
		t.Fatalf("--healthcheck failed: %v\n%s", err, string(out))
	}

	// 2. Unauthenticated GET / emits HTTP 303 See Other -> /login.
	unauthResp, err := noRedirectClient.Get(baseURL1 + "/")
	if err != nil {
		t.Fatalf("unauth GET /: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("unauth GET / status = %d, want %d", unauthResp.StatusCode, http.StatusSeeOther)
	}
	if loc := unauthResp.Header.Get("Location"); loc != "/login" {
		t.Fatalf("unauth GET / Location = %q, want /login", loc)
	}

	// 3. Unauthenticated protected RPC returns 401.
	listUnauthResp, _ := postRPC(t, noRedirectClient, baseURL1, "tasks.list", `{}`, nil)
	if listUnauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth tasks.list status = %d, want 401", listUnauthResp.StatusCode)
	}

	// 4. Login validation error (422) and invalid credentials (401).
	badInputResp, badInputBody := postRPC(t, noRedirectClient, baseURL1, "auth.login", `{"username":"","password":"123"}`, nil)
	if badInputResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid login input status = %d, want 422 (body=%s)", badInputResp.StatusCode, string(badInputBody))
	}
	if !strings.Contains(string(badInputBody), `"username"`) || !strings.Contains(string(badInputBody), `"password"`) {
		t.Fatalf("expected field errors in 422 login response, got: %s", string(badInputBody))
	}

	wrongPassResp, _ := postRPC(t, noRedirectClient, baseURL1, "auth.login", `{"username":"admin","password":"wrongpass"}`, nil)
	if wrongPassResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want 401", wrongPassResp.StatusCode)
	}

	// 5. Valid login signs HMAC-SHA256 HttpOnly cookie.
	loginResp, loginBody := postRPC(t, noRedirectClient, baseURL1, "auth.login", `{"username":"admin","password":"admin123"}`, nil)
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("valid login status = %d, want 200 (body=%s)", loginResp.StatusCode, string(loginBody))
	}
	var sessionCookie *http.Cookie
	for _, c := range loginResp.Cookies() {
		if c.Name == "fw_session" {
			sessionCookie = c
			break
		}
	}
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("expected fw_session cookie on login, got cookies=%+v", loginResp.Cookies())
	}
	if !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.Path != "/" {
		t.Fatalf("expected HttpOnly SameSite=Lax Path=/ cookie, got %+v", sessionCookie)
	}

	// 6. Tamper rejection: mutated signature and mutated payload must fail HMAC verification.
	parts := strings.Split(sessionCookie.Value, ".")
	if len(parts) != 2 {
		t.Fatalf("expected payload.sig token format, got %q", sessionCookie.Value)
	}
	flipChar := func(s string) string {
		b := []byte(s)
		if b[len(b)-1] == 'A' {
			b[len(b)-1] = 'B'
		} else {
			b[len(b)-1] = 'A'
		}
		return string(b)
	}

	tamperedSigCookie := &http.Cookie{Name: "fw_session", Value: parts[0] + "." + flipChar(parts[1])}
	tampSigResp, _ := postRPC(t, noRedirectClient, baseURL1, "tasks.list", `{}`, tamperedSigCookie)
	if tampSigResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tampered signature status = %d, want 401", tampSigResp.StatusCode)
	}

	forgedPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"u":"root","d":"Attacker","r":"superadmin","e":4102444800}`))
	tamperedPayloadCookie := &http.Cookie{Name: "fw_session", Value: forgedPayload + "." + parts[1]}
	tampPayloadResp, _ := postRPC(t, noRedirectClient, baseURL1, "tasks.list", `{}`, tamperedPayloadCookie)
	if tampPayloadResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tampered payload status = %d, want 401", tampPayloadResp.StatusCode)
	}

	// 7. Authenticated SSR GET / renders full dashboard HTML.
	dashReq, _ := http.NewRequest(http.MethodGet, baseURL1+"/", nil)
	dashReq.AddCookie(sessionCookie)
	dashResp, err := noRedirectClient.Do(dashReq)
	if err != nil {
		t.Fatalf("auth GET /: %v", err)
	}
	dashHTMLBytes, _ := io.ReadAll(dashResp.Body)
	_ = dashResp.Body.Close()
	dashHTML := string(dashHTMLBytes)
	if dashResp.StatusCode != http.StatusOK {
		t.Fatalf("auth GET / status = %d, want 200", dashResp.StatusCode)
	}
	for _, want := range []string{
		"<title>Task Dashboard | TaskForge</title>",
		"Signed in as Ada Lovelace (admin)",
		"Audit streaming SSR hydration markers",
		`role="tablist"`,
		`id="__fw_boot"`,
	} {
		if !strings.Contains(dashHTML, want) {
			t.Errorf("authenticated SSR HTML missing %q", want)
		}
	}

	// 8. RPC Create (validation failure + success), Update, and Delete lifecycle.
	badCreateResp, badCreateBody := postRPC(t, noRedirectClient, baseURL1, "tasks.create", `{"title":"ab","priority":"urgent","assignee":""}`, sessionCookie)
	if badCreateResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid create status = %d, want 422 (body=%s)", badCreateResp.StatusCode, string(badCreateBody))
	}

	createResp, createBody := postRPC(t, noRedirectClient, baseURL1, "tasks.create", `{"title":"Write dogfood friction log","priority":"high","assignee":"admin"}`, sessionCookie)
	if createResp.StatusCode != http.StatusOK {
		t.Fatalf("tasks.create status = %d, want 200 (body=%s)", createResp.StatusCode, string(createBody))
	}
	var created shared.CreateTaskResponse
	if err := json.Unmarshal(createBody, &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.Task.ID != "t-4" || created.Task.Status != shared.StatusOpen {
		t.Fatalf("unexpected created task: %+v", created.Task)
	}

	updatePayload := `{"id":"t-4","title":"Publish dogfood friction log","status":"done","priority":"high","assignee":"admin"}`
	updateResp, updateBody := postRPC(t, noRedirectClient, baseURL1, "tasks.update", updatePayload, sessionCookie)
	if updateResp.StatusCode != http.StatusOK {
		t.Fatalf("tasks.update status = %d, want 200 (body=%s)", updateResp.StatusCode, string(updateBody))
	}
	var updated shared.UpdateTaskResponse
	if err := json.Unmarshal(updateBody, &updated); err != nil {
		t.Fatalf("decode update response: %v", err)
	}
	if updated.Task.Status != shared.StatusDone || updated.Task.Title != "Publish dogfood friction log" {
		t.Fatalf("unexpected updated task: %+v", updated.Task)
	}

	delResp, delBody := postRPC(t, noRedirectClient, baseURL1, "tasks.delete", `{"id":"t-2"}`, sessionCookie)
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("tasks.delete status = %d, want 200 (body=%s)", delResp.StatusCode, string(delBody))
	}
	if !strings.Contains(string(delBody), `"t-2"`) {
		t.Fatalf("expected deletedId t-2, got %s", string(delBody))
	}

	// Ensure atomic persistence left no temp files behind.
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatalf("readdir %s: %v", tmpDir, err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("found leftover temp file after atomic save: %s", ent.Name())
		}
	}

	// 9. Restart server #2 on same DATA_FILE and SESSION_SECRET to verify atomic reload.
	stop1()

	addr2 := freeAddr(t)
	baseURL2 := "http://" + addr2
	_, stop2 := startServerBinary(t, binPath, addr2, dataFile, secret)
	defer stop2()

	listAfterResp, listAfterBody := postRPC(t, noRedirectClient, baseURL2, "tasks.list", `{}`, sessionCookie)
	if listAfterResp.StatusCode != http.StatusOK {
		t.Fatalf("tasks.list after restart status = %d, want 200 (body=%s)", listAfterResp.StatusCode, string(listAfterBody))
	}
	var afterList shared.ListTasksResponse
	if err := json.Unmarshal(listAfterBody, &afterList); err != nil {
		t.Fatalf("decode list after restart: %v", err)
	}
	var foundT4, foundT2 bool
	for _, tk := range afterList.Tasks {
		if tk.ID == "t-4" && tk.Status == shared.StatusDone && tk.Title == "Publish dogfood friction log" {
			foundT4 = true
		}
		if tk.ID == "t-2" {
			foundT2 = true
		}
	}
	if !foundT4 || foundT2 {
		t.Fatalf("atomic reload mismatch: foundT4=%v foundT2=%v tasks=%+v", foundT4, foundT2, afterList.Tasks)
	}

	// 10. Logout clears fw_session cookie.
	logoutResp, _ := postRPC(t, noRedirectClient, baseURL2, "auth.logout", `{}`, sessionCookie)
	if logoutResp.StatusCode != http.StatusOK {
		t.Fatalf("auth.logout status = %d, want 200", logoutResp.StatusCode)
	}
	var cleared bool
	for _, c := range logoutResp.Cookies() {
		if c.Name == "fw_session" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("expected logout to expire fw_session cookie, got %+v", logoutResp.Cookies())
	}
}

func TestRouterGuardAndSSRInProcess(t *testing.T) {
	t.Run("unauthenticated_guard_redirects_to_login", func(t *testing.T) {
		a := ui.NewApp()
		env := testkit.New(t, testkit.WithApp(a))
		testkit.MockQuery(env, shared.CurrentUser, func(_ context.Context, _ shared.CurrentUserRequest) (shared.CurrentUserResponse, error) {
			return shared.CurrentUserResponse{Authenticated: false}, nil
		})

		match, err := a.Mux().Resolve(env.Ctx(), "/")
		if err != nil {
			t.Fatalf("Resolve(/): %v", err)
		}
		if !match.Redirected || match.Location.Path != "/login" {
			t.Fatalf("expected guard redirect to /login, got Redirected=%v Path=%q", match.Redirected, match.Location.Path)
		}

		res := env.RenderSSR("/")
		if res.Status != http.StatusOK {
			t.Fatalf("RenderSSR(/) status = %d, want 200 (internal SafeLocalRedirect)", res.Status)
		}
		if res.Title != "Sign In | TaskForge" {
			t.Fatalf("RenderSSR(/) title = %q, want %q", res.Title, "Sign In | TaskForge")
		}
		if !strings.Contains(res.HTML, "Sign In to TaskForge") {
			t.Fatalf("expected login page HTML after guard redirect")
		}

		env.AssertNoLeaks()
	})

	t.Run("authenticated_ssr_renders_dashboard", func(t *testing.T) {
		a := ui.NewApp()
		env := testkit.New(t, testkit.WithApp(a))
		testkit.MockQuery(env, shared.CurrentUser, func(_ context.Context, _ shared.CurrentUserRequest) (shared.CurrentUserResponse, error) {
			return shared.CurrentUserResponse{
				Authenticated: true,
				User:          &shared.User{Username: "admin", DisplayName: "Ada Lovelace", Role: "admin"},
			}, nil
		})
		testkit.MockQuery(env, shared.ListTasks, func(_ context.Context, _ shared.ListTasksRequest) (shared.ListTasksResponse, error) {
			return shared.ListTasksResponse{
				Tasks: []shared.Task{
					{ID: "t-1", Title: "Audit rx scheduler", Status: shared.StatusOpen, Priority: shared.PriorityHigh, Assignee: "admin"},
					{ID: "t-2", Title: "Ship v1.0 docs", Status: shared.StatusDone, Priority: shared.PriorityLow, Assignee: "demo"},
				},
			}, nil
		})

		res := env.RenderSSR("/")
		if res.Status != http.StatusOK {
			t.Fatalf("RenderSSR(/) status = %d, want 200", res.Status)
		}
		if res.Title != "Task Dashboard | TaskForge" {
			t.Fatalf("RenderSSR(/) title = %q, want %q", res.Title, "Task Dashboard | TaskForge")
		}
		for _, want := range []string{"Ada Lovelace", "Audit rx scheduler", "Ship v1.0 docs"} {
			if !strings.Contains(res.HTML, want) {
				t.Errorf("dashboard SSR HTML missing %q", want)
			}
		}

		env.AssertNoLeaks()
	})
}

func TestInteractiveDashboardFormDialogTabsAndNoLeaks(t *testing.T) {
	a := ui.NewApp()
	env := testkit.New(t, testkit.WithApp(a))

	testkit.MockQuery(env, shared.CurrentUser, func(_ context.Context, _ shared.CurrentUserRequest) (shared.CurrentUserResponse, error) {
		return shared.CurrentUserResponse{
			Authenticated: true,
			User:          &shared.User{Username: "admin", DisplayName: "Ada Lovelace", Role: "admin"},
		}, nil
	})
	testkit.MockQuery(env, shared.ListTasks, func(_ context.Context, _ shared.ListTasksRequest) (shared.ListTasksResponse, error) {
		return shared.ListTasksResponse{
			Tasks: []shared.Task{
				{ID: "t-1", Title: "Audit hydration markers", Status: shared.StatusOpen, Priority: shared.PriorityHigh, Assignee: "admin"},
				{ID: "t-2", Title: "Verify HTTP/2 transport", Status: shared.StatusOpen, Priority: shared.PriorityMedium, Assignee: "demo"},
				{ID: "t-3", Title: "Sign session cookies", Status: shared.StatusDone, Priority: shared.PriorityLow, Assignee: "admin"},
			},
		}, nil
	})

	createDef := testkit.DeferredAction(env, shared.CreateTask)
	updateDef := testkit.DeferredAction(env, shared.UpdateTask)
	deleteDef := testkit.DeferredAction(env, shared.DeleteTask)

	// Hydrate full SSR HTML into headless TestDOM with zero hydration mismatches.
	dom := env.HydrateSSR("/")

	if got := dom.ByTestID("kpi-total").Text(); got != "3" {
		t.Fatalf("initial kpi-total = %q, want 3", got)
	}
	if got := dom.ByTestID("kpi-open").Text(); got != "2" {
		t.Fatalf("initial kpi-open = %q, want 2", got)
	}
	if got := dom.ByTestID("kpi-done").Text(); got != "1" {
		t.Fatalf("initial kpi-done = %q, want 1", got)
	}
	if got := len(dom.QueryAll("listitem")); got != 3 {
		t.Fatalf("initial All tab listitems = %d, want 3", got)
	}

	// 1. Test a11y.Tabs click and keyboard navigation (ArrowRight, Home).
	openTab := dom.ByRole("tab", "Open")
	openTab.Click()
	if sel, _ := openTab.Attr("aria-selected"); sel != "true" {
		t.Fatalf("Open tab aria-selected = %q, want true", sel)
	}
	if got := len(dom.QueryAll("listitem")); got != 2 {
		t.Fatalf("Open tab listitems = %d, want 2", got)
	}

	openTab.KeyDown("ArrowRight")
	doneTab := dom.ByRole("tab", "Done")
	if sel, _ := doneTab.Attr("aria-selected"); sel != "true" {
		t.Fatalf("Done tab aria-selected after ArrowRight = %q, want true", sel)
	}
	if got := len(dom.QueryAll("listitem")); got != 1 {
		t.Fatalf("Done tab listitems = %d, want 1", got)
	}
	if !strings.Contains(dom.Text(), "Sign session cookies") {
		t.Fatalf("expected Done task visible in Done tab")
	}

	doneTab.KeyDown("Home")
	allTab := dom.ByRole("tab", "All")
	if sel, _ := allTab.Attr("aria-selected"); sel != "true" {
		t.Fatalf("All tab aria-selected after Home = %q, want true", sel)
	}
	if got := len(dom.QueryAll("listitem")); got != 3 {
		t.Fatalf("All tab listitems after Home = %d, want 3", got)
	}

	// 2. Test a11y.Dialog open, ARIA attributes, and Escape close.
	if dom.ByRole("dialog").Exists() {
		t.Fatalf("expected create dialog to start closed")
	}
	dom.ByTestID("open-create-dialog").Click()
	dlg := dom.ByRole("dialog")
	if !dlg.Exists() {
		t.Fatalf("expected create dialog to open on trigger click")
	}
	if modal, _ := dlg.Attr("aria-modal"); modal != "true" {
		t.Fatalf("dialog aria-modal = %q, want true", modal)
	}
	dlg.KeyDown("Escape")
	if dom.ByRole("dialog").Exists() {
		t.Fatalf("expected Escape key to close create dialog")
	}

	// 3. Reopen dialog and test validate.Form error blocking + valid RPC Create.
	dom.ByTestID("open-create-dialog").Click()
	dom.ByTestID("create-task-form").Submit()
	if !dom.ByTestID("error-title").Exists() {
		t.Fatalf("expected title validation error on empty submit")
	}
	if got := len(createDef.Calls()); got != 0 {
		t.Fatalf("invalid form should not invoke CreateTask RPC, got %d calls", got)
	}

	dom.ByLabel("Title").Input("ab")
	dom.ByTestID("create-task-form").Submit()
	if !strings.Contains(dom.ByTestID("error-title").Text(), "at least 3 characters") {
		t.Fatalf("expected MinLen error, got %q", dom.ByTestID("error-title").Text())
	}

	dom.ByLabel("Title").Input("Build v1.0 release checklist")
	dom.ByLabel("Priority").Change(shared.PriorityHigh)
	dom.ByLabel("Assignee").Input("admin")
	dom.ByTestID("create-task-form").Submit()

	deadline := time.Now().Add(2 * time.Second)
	for len(createDef.Calls()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(createDef.Calls()); got != 1 {
		t.Fatalf("expected 1 CreateTask RPC call, got %d", got)
	}
	callIn := createDef.Calls()[0]
	if callIn.Title != "Build v1.0 release checklist" || callIn.Priority != shared.PriorityHigh {
		t.Fatalf("unexpected CreateTask payload: %+v", callIn)
	}

	createDef.Resolve(shared.CreateTaskResponse{
		Task: shared.Task{
			ID:        "t-4",
			Title:     callIn.Title,
			Status:    shared.StatusOpen,
			Priority:  callIn.Priority,
			Assignee:  callIn.Assignee,
			UpdatedAt: "2026-12-18T00:00:00Z",
		},
	})
	deadline = time.Now().Add(2 * time.Second)
	for (dom.ByTestID("kpi-total").Text() != "4" || dom.ByRole("dialog").Exists() || !dom.ByTestID("toggle-t-4").Exists()) && time.Now().Before(deadline) {
		env.Flush()
		time.Sleep(5 * time.Millisecond)
	}
	env.Flush()

	if dom.ByRole("dialog").Exists() {
		t.Fatalf("expected dialog to close after successful CreateTask")
	}
	if got := dom.ByTestID("kpi-total").Text(); got != "4" {
		t.Fatalf("kpi-total after create = %q, want 4", got)
	}
	if !strings.Contains(dom.Text(), "Build v1.0 release checklist") {
		t.Fatalf("expected newly created task in DOM")
	}

	// 4. Test UpdateTask (toggle status to done) and DeleteTask.
	dom.ByTestID("toggle-t-4").Click()
	deadline = time.Now().Add(2 * time.Second)
	for len(updateDef.Calls()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(updateDef.Calls()); got != 1 {
		t.Fatalf("expected 1 UpdateTask call, got %d", got)
	}
	updateDef.Resolve(shared.UpdateTaskResponse{
		Task: shared.Task{
			ID:        "t-4",
			Title:     callIn.Title,
			Status:    shared.StatusDone,
			Priority:  callIn.Priority,
			Assignee:  callIn.Assignee,
			UpdatedAt: "2026-12-18T00:01:00Z",
		},
	})
	deadline = time.Now().Add(2 * time.Second)
	for dom.ByTestID("kpi-done").Text() != "2" && time.Now().Before(deadline) {
		env.Flush()
		time.Sleep(5 * time.Millisecond)
	}
	env.Flush()
	if got := dom.ByTestID("kpi-done").Text(); got != "2" {
		t.Fatalf("kpi-done after toggle = %q, want 2", got)
	}
	if got := dom.ByTestID("kpi-open").Text(); got != "2" {
		t.Fatalf("kpi-open after toggle = %q, want 2", got)
	}

	dom.ByTestID("delete-t-4").Click()
	deadline = time.Now().Add(2 * time.Second)
	for len(deleteDef.Calls()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(deleteDef.Calls()); got != 1 {
		t.Fatalf("expected 1 DeleteTask call, got %d", got)
	}
	deleteDef.Resolve(shared.DeleteTaskResponse{DeletedID: "t-4"})
	deadline = time.Now().Add(2 * time.Second)
	for (dom.ByTestID("kpi-total").Text() != "3" || dom.ByTestID("delete-t-4").Exists()) && time.Now().Before(deadline) {
		env.Flush()
		time.Sleep(5 * time.Millisecond)
	}
	env.Flush()
	if got := dom.ByTestID("kpi-total").Text(); got != "3" {
		t.Fatalf("kpi-total after delete = %q, want 3", got)
	}
	if strings.Contains(dom.Text(), "Build v1.0 release checklist") {
		t.Fatalf("expected deleted task to be removed from DOM")
	}

	// 5. Verify zero leaked reactive owners, frame subscribers, or goroutines.
	env.AssertNoLeaks()
}
