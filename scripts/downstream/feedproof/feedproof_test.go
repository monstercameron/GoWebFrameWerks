package feedproof

import (
	"bytes"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	draftText   = "Shipping the feed"
	draftEdit   = " today"
	approved    = "Approved release note 7f3a"
	pendingText = "Pending thought that must survive the roll"
)

type world struct {
	builds  builds
	pki     pki
	db      *sql.DB
	dsn     string
	env     []string
	proxy   *proxy
	chrome  *browser
	client  *http.Client
	tokens  map[string]string
	a, b    *instance
	logs    map[string][]string
	secrets []string
}

// TestFeedExit is the exit test of the feed integration. Its subtests share
// one deployment and run in order.
func TestFeedExit(t *testing.T) {
	dsn, chromePath := require(t)
	w := &world{logs: map[string][]string{}, tokens: map[string]string{}}
	w.builds = generate(t)
	w.pki = newPKI(t)
	w.dsn, w.db = newDatabase(t, dsn)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	w.proxy = startProxy(t, listener, w.pki.leaf, w.pki.roots)
	t.Cleanup(func() {
		if t.Failed() {
			events, _ := w.proxy.seen()
			for _, e := range events {
				t.Logf("proxy: %s %s %s %s %d", e.Instance, e.Proto, e.Method, e.Path, e.Status)
				if e.Status == http.StatusBadGateway {
					t.Logf("proxy error: %s", e.Response)
				}
			}
		}
	})
	for _, name := range []string{"secret", "login", "mcpWriter", "mcpReader", "grpcWriter", "grpcReader", "rpcWriter", "rpcReader"} {
		w.tokens[name] = name + "-" + randomHex(t, 20)
		w.secrets = append(w.secrets, w.tokens[name])
	}
	password := ""
	if u, err := url.Parse(w.dsn); err == nil {
		password, _ = u.User.Password()
	}
	w.secrets = append(w.secrets, w.dsn, password, draftText, approved, pendingText,
		"Welcome to the shared feed.", "Board minutes, members only.")
	w.env = []string{
		"FEED_DSN=" + w.dsn, "FEED_SECRET=" + w.tokens["secret"], "FEED_LOGIN_TOKEN=" + w.tokens["login"],
		"PUBLIC_ORIGIN=" + w.proxy.origin, "TLS_CERT=" + w.pki.certFile, "TLS_KEY=" + w.pki.keyFile, "TLS_CA=" + w.pki.caFile,
		"FEED_SUGGEST_GATE=1",
	}
	w.client = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: w.pki.roots, MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true,
	}}
	w.seed(t)
	w.a = startInstance(t, "A", w.builds.current, w.env)
	w.b = startInstance(t, "B", w.builds.current, w.env)
	w.proxy.point("A", w.a.addr)
	w.chrome = startBrowser(t, chromePath)

	var page *tab
	for _, step := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"1 render hydrate sign in tunnel and native", func(t *testing.T) { page = w.stepRead(t) }},
		{"2 suggestion edit stale undo review and read only", func(t *testing.T) { w.stepSuggest(t, page) }},
		{"3 approve resume lost reply and resource checks", func(t *testing.T) { w.stepApprove(t, page) }},
		{"4 roll both instances under an open tab", func(t *testing.T) { w.stepRoll(t, page) }},
		{"5 trace and versions without sensitive content", func(t *testing.T) { w.stepTrace(t) }},
	} {
		ok := t.Run(step.name, func(t *testing.T) {
			if page != nil {
				page.t = t
			}
			step.run(t)
		})
		if !ok {
			t.Fatal("a step failed; the later steps depend on it")
		}
	}
}

func (w *world) seed(t *testing.T) {
	t.Helper()
	line := func(audience, client, scopes, token string) string {
		return audience + "," + client + "," + scopes + "," + w.tokens[token]
	}
	mcp, app := w.proxy.origin+"/mcp", w.proxy.origin
	agents := strings.Join([]string{
		line(mcp, "agent-writer", "feed:read+feed:write", "mcpWriter"),
		line(mcp, "agent-reader", "feed:read", "mcpReader"),
		line("feed-grpc", "native-writer", "feed:read+feed:write", "grpcWriter"),
		line("feed-grpc", "native-reader", "feed:read", "grpcReader"),
		line(app, "rpc-writer", "feed:read+feed:write", "rpcWriter"),
		line(app, "rpc-reader", "feed:read", "rpcReader"),
	}, "\n")
	p := startProcess(t, "migrate", w.env, "sh", "-c", `printf '%s' "$1" | "$2" -migrate`, "sh", agents, w.builds.current.server)
	select {
	case <-p.done:
	case <-time.After(time.Minute):
		t.Fatal("migration did not finish")
	}
	if p.err != nil {
		t.Fatalf("migrate: %v: %s", p.err, strings.Join(p.output(), "\n"))
	}
}

// native runs the generated gRPC client against the public address.
func (w *world) native(t *testing.T, b build, token string, args ...string) (string, error) {
	t.Helper()
	p := startProcess(t, "feedctl", w.nativeEnv(token), b.feedctl, args...)
	select {
	case <-p.done:
	case <-time.After(30 * time.Second):
		t.Fatalf("feedctl %v did not finish", args)
	}
	w.logs["feedctl"] = append(w.logs["feedctl"], p.output()...)
	return strings.Join(p.output(), "\n"), p.err
}

func (w *world) nativeEnv(token string) []string {
	return []string{"FEED_GRPC=" + w.proxy.addr, "FEED_CA=" + w.pki.caFile, "FEED_TOKEN=" + w.tokens[token]}
}

func (w *world) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (w *world) posts(t *testing.T, body string) int {
	t.Helper()
	return w.count(t, `SELECT count(*) FROM feed_posts WHERE body = $1`, []byte(body))
}

// request calls the public HTTP surface.
func (w *world) request(t *testing.T, method, path, body string, header map[string]string) (int, string, error) {
	t.Helper()
	req, err := http.NewRequest(method, w.proxy.origin+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	response, err := w.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer response.Body.Close()
	reply, err := io.ReadAll(response.Body)
	return response.StatusCode, string(reply), err
}

// mcp calls one method of the MCP resource as a delegated agent. state resumes
// a tool call that asked for approval.
func (w *world) mcp(t *testing.T, token, method, tool string, arguments map[string]any, state string) (int, string, error) {
	t.Helper()
	params := map[string]any{"_meta": map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "feedproof", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{"elicitation": map[string]any{"url": map[string]any{}}},
	}}
	header := map[string]string{
		"Authorization": "Bearer " + w.tokens[token], "Content-Type": "application/json",
		"Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2026-07-28", "Mcp-Method": method,
	}
	if tool != "" {
		params["name"], params["arguments"], header["Mcp-Name"] = tool, arguments, tool
	}
	if state != "" {
		params["requestState"] = state
		params["inputResponses"] = map[string]any{"approval": map[string]any{"action": "accept"}}
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	return w.request(t, http.MethodPost, "/mcp", string(body), header)
}

// session signs in outside the browser and returns the session cookie.
func (w *world) session(t *testing.T) string {
	t.Helper()
	client := *w.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.PostForm(w.proxy.origin+"/_feed/session", url.Values{"token": {w.tokens["login"]}})
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	cookies := response.Cookies()
	if response.StatusCode != http.StatusSeeOther || len(cookies) != 1 {
		t.Fatalf("sign in: %s with %d cookies", response.Status, len(cookies))
	}
	w.secrets = append(w.secrets, cookies[0].Value)
	return cookies[0].Name + "=" + cookies[0].Value
}

// signIn fills the sign-in form in the browser.
func (w *world) signIn(t *testing.T, page *tab) {
	t.Helper()
	page.navigate(w.proxy.origin + "/login")
	page.typeInto("input[name=token]", w.tokens["login"])
	page.click("button[type=submit]")
}

const (
	liveText  = `document.querySelector('#live')?.textContent`
	draftBox  = `document.querySelector('textarea')?.value`
	sequences = `document.querySelector('#sequences')?.textContent.trim()`
)

func (w *world) stepRead(t *testing.T) *tab {
	// A page without a session is refused, and so are wrong tokens.
	status, body, err := w.request(t, http.MethodGet, "/", "", nil)
	if err != nil || status != http.StatusUnauthorized || strings.Contains(body, "Welcome") {
		t.Fatalf("page without a session: %d %v %s", status, err, body)
	}
	status, _, err = w.request(t, http.MethodPost, "/_feed/session", "token=wrong", map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if err != nil || status != http.StatusUnauthorized {
		t.Fatalf("wrong sign-in token: %d %v", status, err)
	}

	page := w.chrome.open(t)
	w.signIn(t, page)
	page.wait("hydration", `window.__FW_WASM_READY__ === true`, func(s string) bool { return s == "true" })
	// The server rendered the post, and hydration kept those nodes.
	page.wait("server rendered posts", `window.__ssr.length + " " + window.__ssr.every(e => e.isConnected) + " " + window.__ssr.map(e => e.textContent).join("|")`,
		func(s string) bool { return s == "1 true Welcome to the shared feed." })
	page.waitText("#connection", "live 1")
	page.wait("tunnel subscription", liveText, func(s string) bool { return s == "Welcome to the shared feed.\n" })

	out, err := w.native(t, w.builds.current, "grpcWriter", "list", "team")
	if err != nil || !strings.Contains(out, "Welcome to the shared feed.") {
		t.Fatalf("native list: %v %s", err, out)
	}
	if out, err = w.native(t, w.builds.current, "grpcWriter", "publish", "team", "native-1", "From the native client"); err != nil {
		t.Fatalf("native publish: %v %s", err, out)
	}
	page.wait("native post in the tab", liveText, func(s string) bool { return strings.HasSuffix(s, "From the native client\n") })
	if out, err = w.native(t, w.builds.current, "none", "list", "team"); err == nil || !strings.Contains(out, "Unauthenticated") {
		t.Fatalf("native list without a token: %v %s", err, out)
	}
	// A refetch after hydration would have replaced the server's nodes by now.
	if got := page.eval(`window.__ssr.every(e => e.isConnected)`); got != "true" {
		t.Fatal("the server-rendered posts were replaced after hydration")
	}
	return page
}

func (w *world) grant(t *testing.T) {
	t.Helper()
	if _, err := w.db.Exec(`UPDATE suggest_gate SET permits = permits + 1`); err != nil {
		t.Fatal(err)
	}
}

func (w *world) stepSuggest(t *testing.T, page *tab) {
	page.typeInto("textarea", draftText)
	page.click("#suggest")
	page.waitText("#suggestion", "streaming: Reviewed:")
	// Edit while the suggestion streams, then let the stream finish.
	page.typeInto("textarea", draftEdit)
	w.grant(t)
	page.waitText("#suggestion", "rejected stale suggestion")
	edited := draftText + draftEdit
	if got := page.eval(draftBox); got != edited {
		t.Fatalf("draft after the stale suggestion = %q, want %q", got, edited)
	}
	page.click("#apply")
	page.waitText("#suggestion", "nothing to apply")

	page.click("#suggest")
	page.waitText("#suggestion", "streaming: Reviewed:")
	w.grant(t)
	page.waitText("#suggestion", "ready: Reviewed: "+edited)
	page.click("#apply")
	page.wait("applied suggestion", draftBox, func(s string) bool { return s == "Reviewed: "+edited })
	page.click("#undo")
	page.wait("undo", draftBox, func(s string) bool { return s == edited })

	// A review covers one revision: an edit after it needs a new review.
	page.click("#review")
	page.waitText("#reviewed", "reviewing: "+edited)
	page.typeInto("textarea", "!")
	page.click("#publish")
	page.waitText("#reviewed", "publish refused: review the draft again")
	final := edited + "!"
	if n := w.posts(t, final) + w.posts(t, edited); n != 0 {
		t.Fatalf("%d posts published without a current review", n)
	}
	page.click("#review")
	page.waitText("#reviewed", "reviewing: "+final)
	page.click("#publish")
	page.waitText("#reviewed", "published")
	if n := w.posts(t, final); n != 1 {
		t.Fatalf("reviewed text stored %d times, want 1", n)
	}
	page.wait("published post in the tab", liveText, func(s string) bool { return strings.HasSuffix(s, final+"\n") })

	// A read-only delegated caller cannot publish on any surface.
	before := w.count(t, `SELECT count(*) FROM feed_posts`)
	status, body, err := w.mcp(t, "mcpReader", "tools/list", "", nil, "")
	if err != nil || status != http.StatusOK || !strings.Contains(body, "feed_read") || strings.Contains(body, "feed_post") {
		t.Fatalf("read-only tool list: %d %v %s", status, err, body)
	}
	status, body, err = w.mcp(t, "mcpReader", "tools/call", "feed_post", map[string]any{"feed_id": "team", "body": "reader over MCP"}, "")
	if err != nil || status != http.StatusForbidden {
		t.Fatalf("read-only MCP publish: %d %v %s", status, err, body)
	}
	out, err := w.native(t, w.builds.current, "grpcReader", "publish", "team", "reader-1", "reader over gRPC")
	if err == nil || !strings.Contains(out, "PermissionDenied") {
		t.Fatalf("read-only gRPC publish: %v %s", err, out)
	}
	rpc := func(token, body string) (int, string) {
		status, reply, err := w.request(t, http.MethodPost, "/_fw/rpc/feed.publish", `{"body":"`+body+`"}`,
			map[string]string{"Authorization": "Bearer " + w.tokens[token], "Content-Type": "application/json"})
		if err != nil {
			t.Fatal(err)
		}
		return status, reply
	}
	if status, reply := rpc("rpcReader", "reader over RPC"); status != http.StatusForbidden {
		t.Fatalf("read-only RPC publish: %d %s", status, reply)
	}
	if after := w.count(t, `SELECT count(*) FROM feed_posts`); after != before {
		t.Fatalf("a read-only caller added %d posts", after-before)
	}
	if status, reply := rpc("rpcWriter", "writer over RPC"); status != http.StatusOK {
		t.Fatalf("writer RPC publish: %d %s", status, reply)
	}
}

func (w *world) stepApprove(t *testing.T, page *tab) {
	post := map[string]any{"feed_id": "team", "body": approved}
	status, body, err := w.mcp(t, "mcpWriter", "tools/call", "feed_post", post, "")
	var prepared struct {
		Result struct {
			RequestState  string `json:"requestState"`
			InputRequests map[string]struct {
				Params struct {
					URL string `json:"url"`
				} `json:"params"`
			} `json:"inputRequests"`
		} `json:"result"`
	}
	if err != nil || status != http.StatusOK || json.Unmarshal([]byte(body), &prepared) != nil {
		t.Fatalf("prepare on A: %d %v %s", status, err, body)
	}
	state := prepared.Result.RequestState
	review := prepared.Result.InputRequests["approval"].Params.URL
	if state == "" || review != w.proxy.origin+"/approve/"+state {
		t.Fatalf("approval request: %s", body)
	}
	w.secrets = append(w.secrets, state)
	// The agent's own word is not an approval.
	if status, body, err = w.mcp(t, "mcpWriter", "tools/call", "feed_post", post, state); err != nil || !strings.Contains(body, `"isError":true`) {
		t.Fatalf("resume before the human confirmed: %d %v %s", status, err, body)
	}
	if n := w.posts(t, approved); n != 0 {
		t.Fatalf("%d posts before approval", n)
	}

	// The signed-in user confirms on instance A.
	reviewer := w.chrome.open(t)
	reviewer.navigate(review)
	reviewer.wait("review page", `document.body?.textContent`, func(s string) bool { return strings.Contains(s, approved) })
	reviewer.click("button[value=confirm]")
	reviewer.wait("confirmation", `document.body?.textContent`, func(s string) bool { return strings.Contains(s, "Request approved.") })

	// The agent resumes on instance B and the reply is lost on the way back.
	w.proxy.point("B", w.b.addr)
	w.proxy.dropNextReply("/mcp", state)
	status, body, err = w.mcp(t, "mcpWriter", "tools/call", "feed_post", post, state)
	if _, dropped := w.proxy.seen(); err == nil || dropped != 1 {
		t.Fatalf("the reply was not lost: %d %v %s (dropped %d)", status, err, body, dropped)
	}
	effects := func() [3]int {
		return [3]int{
			w.count(t, `SELECT count(*) FROM feed_posts WHERE body = $1`, []byte(approved)),
			w.count(t, `SELECT count(*) FROM wire_events e JOIN feed_posts p ON e.payload->>'post_id' = p.post_id WHERE p.body = $1`, []byte(approved)),
			w.count(t, `SELECT count(*) FROM wire_jobs j JOIN feed_posts p ON convert_from(j.payload,'UTF8')::jsonb->>'post_id' = p.post_id WHERE p.body = $1`, []byte(approved)),
		}
	}
	if got := effects(); got != [3]int{1, 1, 1} {
		t.Fatalf("after the lost reply: post, event, job = %v, want 1 1 1", got)
	}
	// The retry, on either instance, returns the stored result.
	for _, target := range []*instance{w.b, w.a} {
		w.proxy.point(target.name, target.addr)
		status, body, err = w.mcp(t, "mcpWriter", "tools/call", "feed_post", post, state)
		if err != nil || status != http.StatusOK || !strings.Contains(body, "created") || strings.Contains(body, `"isError":true`) {
			t.Fatalf("retry on %s: %d %v %s", target.name, status, err, body)
		}
		if got := effects(); got != [3]int{1, 1, 1} {
			t.Fatalf("after the retry on %s: post, event, job = %v, want 1 1 1", target.name, got)
		}
	}
	page.wait("approved post in the tab", liveText, func(s string) bool { return strings.Count(s, approved) == 1 })
	for end := time.Now().Add(15 * time.Second); w.count(t, `SELECT count(*) FROM wire_jobs WHERE completed_at IS NOT NULL`) != 1; {
		if time.Now().After(end) {
			t.Fatal("the summary job was not completed")
		}
		// fw:realtime the job runs in a server process.
		time.Sleep(100 * time.Millisecond)
	}

	w.resourceChecks(t)
}

// resourceChecks reads an allowed and a denied feed on every surface. The
// signed-in user and the agents act for a member of team, not of private.
func (w *world) resourceChecks(t *testing.T) {
	const secret = "Board minutes, members only."
	cookie := w.session(t)
	for _, tc := range []struct {
		feed    string
		allowed bool
		text    string
	}{{"team", true, "Welcome to the shared feed."}, {"private", false, secret}} {
		t.Run("feed "+tc.feed, func(t *testing.T) {
			// SSR: the HTML as the server sends it, before any script.
			status, html, err := w.request(t, http.MethodGet, "/feeds/"+tc.feed, "", map[string]string{"Cookie": cookie})
			if err != nil || strings.Contains(html, tc.text) != tc.allowed || (status == http.StatusOK) != tc.allowed {
				t.Errorf("SSR of %s: %d %v %s", tc.feed, status, err, html)
			}
			status, reply, err := w.request(t, http.MethodPost, "/_fw/rpc/feed.read", `{"feed_id":"`+tc.feed+`"}`,
				map[string]string{"Authorization": "Bearer " + w.tokens["rpcReader"], "Content-Type": "application/json"})
			want := http.StatusOK
			if !tc.allowed {
				want = http.StatusForbidden
			}
			if err != nil || status != want || strings.Contains(reply, tc.text) != tc.allowed {
				t.Errorf("RPC read of %s: %d %v %s", tc.feed, status, err, reply)
			}
			status, reply, err = w.mcp(t, "mcpReader", "tools/call", "feed_read", map[string]any{"feed_id": tc.feed}, "")
			if err != nil || strings.Contains(reply, tc.text) != tc.allowed || strings.Contains(reply, `"isError":true`) == tc.allowed {
				t.Errorf("MCP read of %s: %d %v %s", tc.feed, status, err, reply)
			}
			out, err := w.native(t, w.builds.current, "grpcReader", "list", tc.feed)
			if strings.Contains(out, tc.text) != tc.allowed || (err == nil) != tc.allowed {
				t.Errorf("gRPC read of %s: %v %s", tc.feed, err, out)
			}
		})
	}
	// The write tool applies the same check before it asks anyone to approve.
	approvals := w.count(t, `SELECT count(*) FROM wire_approvals`)
	status, reply, err := w.mcp(t, "mcpWriter", "tools/call", "feed_post", map[string]any{"feed_id": "private", "body": "intrusion"}, "")
	if err != nil || !strings.Contains(reply, `"isError":true`) || w.count(t, `SELECT count(*) FROM wire_approvals`) != approvals {
		t.Errorf("MCP post to private: %d %v %s", status, err, reply)
	}
	out, err := w.native(t, w.builds.current, "grpcWriter", "publish", "private", "intrusion-1", "intrusion")
	if err == nil || w.posts(t, "intrusion") != 0 {
		t.Errorf("gRPC post to private: %v %s", err, out)
	}
}

// tunnels returns the instances that accepted the browser's Extended CONNECT.
func (w *world) tunnels() (instances []string) {
	events, _ := w.proxy.seen()
	for _, e := range events {
		if isTunnel(e) {
			instances = append(instances, e.Instance)
		}
	}
	return instances
}

// isTunnel reports an opened browser tunnel: an RFC 8441 Extended CONNECT, or
// the HTTP/1.1 Upgrade that Chromium sometimes chooses instead.
func isTunnel(e Event) bool {
	return e.Path == "/_fw/grpc-ws" &&
		(e.Status == http.StatusOK && e.Protocol == "websocket" || e.Status == http.StatusSwitchingProtocols)
}

func (w *world) stepRoll(t *testing.T, page *tab) {
	// Deploy the previous release and load the tab from it.
	page.navigate("about:blank")
	w.keep(w.a)
	w.a.drain(t)
	w.a = startInstance(t, "A-old", w.builds.old, w.env)
	w.keep(w.b)
	w.b.drain(t)
	w.b = startInstance(t, "B-old", w.builds.old, w.env)
	w.proxy.point("A-old", w.a.addr)
	w.signIn(t, page)
	page.wait("hydration of the old build", `window.__FW_WASM_READY__ === true`, func(s string) bool { return s == "true" })
	waitLive := func() {
		page.wait("old tab live", `document.querySelector('#connection')?.textContent`, func(s string) bool { return strings.HasPrefix(s, "live ") })
	}
	waitLive()

	// The watcher starts first so that it follows the whole roll.
	watcher := startProcess(t, "watch", w.nativeEnv("grpcReader"), w.builds.current.feedctl, "watch", "team", "0")
	page.typeInto("textarea", pendingText)
	page.eval(`window.__sameDocument = "yes"`)
	if seen := w.tunnels(); len(seen) == 0 || !strings.HasSuffix(seen[len(seen)-1], "-old") {
		t.Fatalf("the tab's tunnel is not on an old instance: %v", seen)
	}

	publish := func(id string) {
		t.Helper()
		if out, err := w.native(t, w.builds.current, "grpcWriter", "publish", "team", id, "during roll "+id); err != nil {
			t.Fatalf("publish %s: %v %s", id, err, out)
		}
	}
	caughtUp := func(what string) {
		t.Helper()
		total := w.count(t, `SELECT sequence FROM wire_event_heads WHERE stream = 'tenant-1/team'`)
		var want []string
		for i := 1; i <= total; i++ {
			want = append(want, strconv.Itoa(i))
		}
		page.wait(what+": the tab has every event once", sequences, func(s string) bool { return s == strings.Join(want, " ") })
		var got []string
		// fw:realtime events arrive from server processes.
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			got = got[:0]
			for _, line := range watcher.output() {
				var event struct{ Sequence int }
				if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &event) == nil {
					got = append(got, strconv.Itoa(event.Sequence))
				}
			}
			if strings.Join(got, " ") == strings.Join(want, " ") {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%s: native subscriber has %v, want 1..%d", what, got, total)
			}
		}
	}
	// waitTunnel waits until the tab's tunnel is on the named instance.
	waitTunnel := func(name string) {
		t.Helper()
		page.wait("tunnel on "+name, `document.querySelector('#connection')?.textContent`, func(s string) bool {
			seen := w.tunnels()
			return strings.HasPrefix(s, "live ") && len(seen) > 0 && seen[len(seen)-1] == name
		})
	}

	waitTunnel("A-old")
	caughtUp("before the roll")

	// Roll A: move traffic to old B, drain A, publish while it is down.
	w.proxy.point("B-old", w.b.addr)
	w.keep(w.a)
	w.a.drain(t)
	publish("while-a-is-down")
	w.a = startInstance(t, "A-new", w.builds.current, w.env)
	waitTunnel("B-old")
	caughtUp("after draining A")

	// Roll B the same way, onto new A.
	w.proxy.point("A-new", w.a.addr)
	w.keep(w.b)
	w.b.drain(t)
	publish("while-b-is-down")
	w.b = startInstance(t, "B-new", w.builds.current, w.env)
	waitTunnel("A-new")
	caughtUp("after draining B")

	// The same document, loaded from the old build, works on the new servers.
	if got := page.eval(`window.__sameDocument`); got != "yes" {
		t.Fatalf("the tab was reloaded: marker %q", got)
	}
	if got := page.eval(draftBox); got != pendingText {
		t.Fatalf("pending draft = %q, want %q", got, pendingText)
	}
	if n := w.posts(t, pendingText); n != 0 {
		t.Fatalf("the unsent draft was posted %d times", n)
	}
	page.click("#suggest")
	page.waitText("#suggestion", "streaming: Reviewed:")
	w.grant(t)
	page.waitText("#suggestion", "ready: Reviewed: "+pendingText)
	page.click("#review")
	page.click("#publish")
	page.waitText("#reviewed", "published")
	if n := w.posts(t, pendingText); n != 1 {
		t.Fatalf("draft published %d times, want 1", n)
	}
	caughtUp("after the old tab published")

	// No subscription leaves a worker behind on a live instance.
	w.settles(t, w.b)
	watcher.stop(t, syscall.SIGINT)
	w.logs["watch"] = watcher.output()

	// Both new instances drain clean, with the tab still open.
	w.proxy.point("B-new", w.b.addr)
	w.keep(w.a)
	w.a.drain(t)
	waitTunnel("B-new")
	w.keep(w.b)
	w.b.drain(t)
	if problems := w.chrome.exceptions(); len(problems) != 0 {
		t.Errorf("browser problems: %v", problems)
	}
}

func (w *world) keep(i *instance) { defer func() { w.logs[i.name] = i.output() }() }

// settles subscribes and cancels repeatedly on one instance and requires the
// goroutine count to return to where it started.
func (w *world) settles(t *testing.T, i *instance) {
	t.Helper()
	goroutines := func() int {
		response, err := http.Get("http://" + i.admin)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, _ := io.ReadAll(response.Body)
		n, err := strconv.Atoi(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	subscribe := func() {
		p := startProcess(t, "settle", []string{"FEED_GRPC=" + i.addr.grpc, "FEED_CA=" + w.pki.caFile, "FEED_TOKEN=" + w.tokens["grpcReader"]},
			w.builds.current.feedctl, "watch", "team", "0")
		// fw:realtime the subscriber is a separate process.
		for end := time.Now().Add(15 * time.Second); len(p.output()) == 0; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("subscription delivered nothing")
			}
		}
		p.stop(t, syscall.SIGINT)
	}
	subscribe()
	// fw:realtime connection goroutines of the server process end on its own clock.
	time.Sleep(time.Second)
	before := goroutines()
	const rounds = 8
	for range rounds {
		subscribe()
	}
	var after int
	// fw:realtime the goroutines are in the server process.
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		// Fewer than one per round: a leak adds at least one each time.
		if after = goroutines(); after < before+rounds/2 {
			return
		}
	}
	t.Errorf("goroutines went from %d to %d over %d subscriptions", before, after, rounds)
}

func (w *world) stepTrace(t *testing.T) {
	var postgres string
	if err := w.db.QueryRow(`SHOW server_version`).Scan(&postgres); err != nil {
		t.Fatal(err)
	}
	versions := w.builds.versions
	versions["postgresql"], versions["chrome"] = postgres, w.chrome.version
	events, _ := w.proxy.seen()

	protocols := map[string]string{}
	for _, e := range events {
		switch {
		case isTunnel(e) && e.Protocol == "websocket":
			protocols["browser -> proxy (tunnel)"] = e.Proto + " Extended CONNECT (RFC 8441)"
			protocols["proxy -> app (tunnel)"] = e.Backend + " Extended CONNECT"
		case isTunnel(e):
			protocols["browser -> proxy (tunnel, fallback)"] = e.Proto + " Upgrade"
			protocols["proxy -> app (tunnel, fallback)"] = e.Backend + " Upgrade"
		case strings.HasPrefix(e.Header.Get("Content-Type"), "application/grpc"):
			protocols["native gRPC -> proxy"] = e.Proto
			protocols["proxy -> instance gRPC"] = e.Backend
		case e.Path == "/mcp":
			protocols["agent -> proxy (MCP)"] = e.Proto
		}
	}
	// The proxy cannot see this hop. gRPC runs on HTTP/2 only.
	protocols["app tunnel -> instance gRPC"] = "HTTP/2.0 (gRPC; not observed, gRPC requires it)"
	// Every tab opens a tunnel, and at least one of them must have used
	// Extended CONNECT, although Chromium does not choose it every time.
	for _, hop := range []string{"browser -> proxy (tunnel)", "proxy -> app (tunnel)", "native gRPC -> proxy", "proxy -> instance gRPC"} {
		if !strings.HasPrefix(protocols[hop], "HTTP/2") {
			t.Errorf("%s used %q, want HTTP/2", hop, protocols[hop])
		}
	}

	out, err := Redact(Trace{Versions: versions, Protocols: protocols, Events: events, Logs: w.logs}, w.secrets)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range w.secrets {
		if secret != "" && bytes.Contains(out, []byte(secret)) {
			t.Errorf("the trace holds a sensitive value (%d bytes)", len(secret))
		}
	}
	for _, key := range []string{"werksCommit", "GoWebFrameWidgets", "GoWebFrameWire", "go", "chrome", "postgresql"} {
		if versions[key] == "" {
			t.Errorf("version tuple lacks %s", key)
		}
	}
	path := os.Getenv("FEEDPROOF_ARTIFACT")
	if path == "" {
		path = filepath.Join(os.TempDir(), fmt.Sprintf("feedproof-trace-%d.json", os.Getpid()))
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("trace with %d requests: %s", len(events), path)
}
