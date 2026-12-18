//go:build !js || !wasm

package replay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"go/format"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/replay"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

func buildReplayTestApp(t *testing.T) *app.App {
	t.Helper()

	mux := router.New()
	mux.Handle("/checkout", func(ctx context.Context, _ *router.Context) h.Node {
		count := rx.New(0)
		email := rx.New("")
		submitted := rx.New(false)
		online := pwa.Online(ctx)
		reduced := anim.MotionPreference(ctx)

		return h.Div(
			h.H1(h.T("Checkout")),
			h.P(h.TestID("count"), h.BindInt(count.Get)),
			h.Button(
				h.T("Increment"),
				h.Click(func() {
					count.Update(func(v int) int { return v + 1 })
				}),
			),
			h.Form(
				h.TestID("checkout-form"),
				h.Submit(func() {
					submitted.Set(true)
				}),
				h.Label(h.HtmlFor("email"), h.T("Email")),
				h.Input(h.ID("email"), h.Type("email"), h.BindValue(email)),
				h.Button(h.Type("submit"), h.T("Submit")),
			),
			h.P(h.TestID("email-echo"), h.BindText(email.Get)),
			h.P(h.TestID("submitted"), h.BindText(func(tr *rx.Track) string {
				return strconv.FormatBool(submitted.Get(tr))
			})),
			h.P(h.TestID("online"), h.BindText(func(tr *rx.Track) string {
				return strconv.FormatBool(online.Get(tr))
			})),
			h.P(h.TestID("reduced-motion"), h.BindText(func(tr *rx.Track) string {
				return strconv.FormatBool(reduced.Get(tr))
			})),
			h.Button(
				h.TestID("panic-btn"),
				h.T("Crash"),
				h.Click(func() {
					panic("boom-repro")
				}),
			),
		)
	})
	mux.Handle("/done", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.H1(h.T("Order Complete")), h.P(h.TestID("status"), h.T("ok")))
	})

	return app.New(mux, app.WithBuildHash("replay-test-1"))
}

func TestRecorderAndJSONRoundTrip(t *testing.T) {
	now := int64(1000)
	rec := replay.NewRecorder("/checkout",
		replay.WithAppVersion("1.2.3"),
		replay.WithLocale("en-US"),
		replay.WithSeed(42),
		replay.WithClock(func() int64 {
			cur := now
			now += 25
			return cur
		}),
	)

	rec.RecordClick("role:button:Increment")
	rec.RecordInput("label:Email", "ada@example.com\n\"quoted\"\\path")
	rec.RecordSubmit("testid:checkout-form")
	rec.RecordTimerAdvance(250)
	rec.RecordSignalSet("cart.total", "99")
	rec.RecordRPCResponse("orders.create", `{"id":"ord_1","ok":true}`)
	rec.RecordOnline(false)
	rec.RecordReducedMotion(true)
	rec.RecordNavigate("/done")
	rec.Record(replay.EventClick, "testid:extra", "", "", map[string]string{
		"zeta":  "last",
		"alpha": "first",
	})
	rec.SetExpectedDOMHash("fnv1a64:0123456789abcdef")

	snap := rec.Snapshot()
	if snap.FormatVersion != replay.Version {
		t.Fatalf("FormatVersion got %d, want %d", snap.FormatVersion, replay.Version)
	}
	if len(snap.Steps) != 10 {
		t.Fatalf("len(Steps) got %d, want 10", len(snap.Steps))
	}

	raw1, err := replay.EncodeJSON(snap)
	if err != nil {
		t.Fatalf("EncodeJSON failed: %v", err)
	}
	raw2, err := replay.EncodeJSON(snap)
	if err != nil {
		t.Fatalf("EncodeJSON second call failed: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("EncodeJSON not deterministic:\n%s\nvs\n%s", raw1, raw2)
	}
	// Verify Meta keys were emitted in deterministic sorted order.
	if !bytes.Contains(raw1, []byte(`"meta":{"alpha":"first","zeta":"last"}`)) {
		t.Fatalf("expected sorted meta keys in JSON, got %s", raw1)
	}

	// Verify 100% compatibility with standard encoding/json.
	var stdDecoded replay.Session
	if err := json.Unmarshal(raw1, &stdDecoded); err != nil {
		t.Fatalf("encoding/json.Unmarshal failed on EncodeJSON output: %v\n%s", err, raw1)
	}

	// Decode back using portable zero-reflect DecodeJSON.
	decoded, err := replay.DecodeJSON(raw1)
	if err != nil {
		t.Fatalf("DecodeJSON failed: %v", err)
	}
	reencoded, err := replay.EncodeJSON(decoded)
	if err != nil {
		t.Fatalf("re-EncodeJSON failed: %v", err)
	}
	if !bytes.Equal(raw1, reencoded) {
		t.Fatalf("JSON round-trip mismatch:\nwant: %s\ngot:  %s", raw1, reencoded)
	}

	// Also ensure stdlib encoding/json output decodes cleanly through DecodeJSON.
	stdBytes, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	fromStd, err := replay.DecodeJSON(stdBytes)
	if err != nil {
		t.Fatalf("DecodeJSON failed on stdlib json.Marshal output: %v", err)
	}
	if fromStd.InitialURL != snap.InitialURL || len(fromStd.Steps) != len(snap.Steps) {
		t.Fatalf("DecodeJSON(json.Marshal) mismatch: got %+v", fromStd)
	}

	// Reject malformed and unsupported payloads.
	for _, bad := range []string{
		"",
		"[]",
		`{"formatVersion":99,"steps":[]}`,
		`{"formatVersion":1,"steps":[]} trailing`,
		`{"formatVersion":1,"steps":[{"seq":1,"kind":"click"`,
	} {
		if _, err := replay.DecodeJSON([]byte(bad)); err == nil {
			t.Errorf("DecodeJSON(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestRecorderThreadSafety(t *testing.T) {
	rec := replay.NewRecorder("/")
	const workers = 8
	const perWorker = 25

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				rec.RecordClick("testid:btn-" + strconv.Itoa(id))
			}
		}(w)
	}
	wg.Wait()

	snap := rec.Snapshot()
	if got, want := len(snap.Steps), workers*perWorker; got != want {
		t.Fatalf("recorded steps got %d, want %d", got, want)
	}
	for i, st := range snap.Steps {
		if st.Seq != i+1 {
			t.Fatalf("step[%d].Seq got %d, want %d", i, st.Seq, i+1)
		}
	}
}

func TestDeterministicReplayIdenticalAcrossRuns(t *testing.T) {
	a := buildReplayTestApp(t)

	rec := replay.NewRecorder("/checkout", replay.WithLocale("en-US"))
	rec.RecordClick("role:button:Increment")
	rec.RecordClick("role:button:Increment")
	rec.RecordInput("label:Email", "grace@hopper.dev")
	rec.RecordSubmit("testid:checkout-form")
	rec.RecordTimerAdvance(100)
	rec.RecordOnline(false)
	rec.RecordReducedMotion(true)
	rec.RecordSignalSet("audit.step", "ok")
	rec.RecordRPCResponse("orders.preview", `{"total":42}`)

	session := rec.Snapshot()

	var sig1, rpc1 []string
	res1 := replay.NewPlayer(a,
		replay.WithSignalHandler(func(target, value string) { sig1 = append(sig1, target+"="+value) }),
		replay.WithRPCHandler(func(target, payload string) { rpc1 = append(rpc1, target+"="+payload) }),
	).Run(t, session)
	if res1.Error != nil {
		t.Fatalf("run 1 error: %v", res1.Error)
	}

	// Verify state mutated deterministically in headless TestDOM.
	if got := res1.DOM.ByTestID("count").Text(); got != "2" {
		t.Fatalf("count got %q, want %q", got, "2")
	}
	if got := res1.DOM.ByTestID("email-echo").Text(); got != "grace@hopper.dev" {
		t.Fatalf("email-echo got %q, want %q", got, "grace@hopper.dev")
	}
	if got := res1.DOM.ByTestID("submitted").Text(); got != "true" {
		t.Fatalf("submitted got %q, want %q", got, "true")
	}
	if got := res1.DOM.ByTestID("online").Text(); got != "false" {
		t.Fatalf("online got %q, want %q", got, "false")
	}
	if got := res1.DOM.ByTestID("reduced-motion").Text(); got != "true" {
		t.Fatalf("reduced-motion got %q, want %q", got, "true")
	}
	if !strings.HasPrefix(res1.FinalDOMHash, "fnv1a64:") || len(res1.FinalDOMHash) != len("fnv1a64:")+16 {
		t.Fatalf("unexpected FinalDOMHash format: %q", res1.FinalDOMHash)
	}

	// Encode to JSON, decode, pin ExpectedDOMHash, and replay in a second independent run!
	session.ExpectedDOMHash = res1.FinalDOMHash
	wire, err := replay.EncodeJSON(session)
	if err != nil {
		t.Fatalf("EncodeJSON failed: %v", err)
	}
	decoded, err := replay.DecodeJSON(wire)
	if err != nil {
		t.Fatalf("DecodeJSON failed: %v", err)
	}

	res2 := replay.Run(t, a, decoded)
	if res2.Error != nil {
		t.Fatalf("run 2 error: %v", res2.Error)
	}

	if res1.FinalDOMHash != res2.FinalDOMHash {
		t.Fatalf("non-deterministic DOM hash: run1=%s run2=%s", res1.FinalDOMHash, res2.FinalDOMHash)
	}
	if res1.FinalHTML != res2.FinalHTML {
		t.Fatalf("non-deterministic HTML across runs")
	}
	if !slices.Equal(res1.Trace, res2.Trace) {
		t.Fatalf("step trace diverged across runs:\nrun1=%+v\nrun2=%+v", res1.Trace, res2.Trace)
	}
	if len(sig1) != 1 || sig1[0] != "audit.step=ok" {
		t.Fatalf("unexpected signal hook calls: %v", sig1)
	}
	if len(rpc1) != 1 || rpc1[0] != `orders.preview={"total":42}` {
		t.Fatalf("unexpected rpc hook calls: %v", rpc1)
	}

	// Verify navigation step and expected panic reproduction.
	navRec := replay.NewRecorder("/checkout")
	navRec.RecordNavigate("/done")
	navRes := replay.Run(t, a, navRec.Snapshot())
	if navRes.Error != nil {
		t.Fatalf("navigate replay error: %v", navRes.Error)
	}
	if got := navRes.DOM.ByTestID("status").Text(); got != "ok" {
		t.Fatalf("post-navigate status got %q, want %q", got, "ok")
	}

	panicRec := replay.NewRecorder("/checkout")
	panicRec.RecordClick("testid:panic-btn")
	panicRec.SetExpectedError("boom-repro")
	panicRes := replay.Run(t, a, panicRec.Snapshot())
	if panicRes.Error == nil || !strings.Contains(panicRes.Error.Error(), "boom-repro") {
		t.Fatalf("expected reproduced panic error containing boom-repro, got %v", panicRes.Error)
	}

	// Verify ExpectedDOMHash mismatch is flagged.
	mismatchSess := decoded
	mismatchSess.ExpectedDOMHash = "fnv1a64:0000000000000000"
	mismatchRes := replay.Run(t, a, mismatchSess)
	if mismatchRes.Error == nil || !strings.Contains(mismatchRes.Error.Error(), "does not match expected") {
		t.Fatalf("expected hash mismatch error, got %v", mismatchRes.Error)
	}
}

func TestGenerateRegressionTestProducesValidFormattedGo(t *testing.T) {
	rec := replay.NewRecorder("/checkout", replay.WithLocale("en-US"))
	rec.RecordClick("role:button:Increment")
	rec.RecordInput("label:Email", "ada@example.com")
	rec.RecordSubmit("testid:checkout-form")
	rec.RecordTimerAdvance(150)
	rec.RecordOnline(false)
	rec.RecordReducedMotion(true)
	rec.RecordNavigate("/done")
	rec.SetExpectedDOMHash("fnv1a64:deadbeefcafebabe")

	code := replay.GenerateRegressionTest("checkout_test", "TestCheckoutBugRepro", rec.Snapshot())

	// Must parse cleanly with go/parser.
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "checkout_repro_test.go", code, parser.AllErrors); err != nil {
		t.Fatalf("generated code failed go/parser: %v\n%s", err, code)
	}

	// Must already be gofmt-canonical.
	formatted, err := format.Source([]byte(code))
	if err != nil {
		t.Fatalf("format.Source failed: %v", err)
	}
	if string(formatted) != code {
		t.Fatalf("generated test is not gofmt-formatted:\ngot:\n%s\nwant:\n%s", code, string(formatted))
	}

	for _, want := range []string{
		"package checkout_test",
		"func TestCheckoutBugRepro(t *testing.T)",
		`testkit.New(t, testkit.InitialURL("/checkout"), testkit.WithLocale("en-US"))`,
		`env.HydrateSSR("/checkout")`,
		`dom.ByRole("button", "Increment").Click()`,
		`dom.ByLabel("Email").Input("ada@example.com")`,
		`dom.ByTestID("checkout-form").Submit()`,
		`env.Clock().Advance(150 * time.Millisecond)`,
		`env.SetOnline(false)`,
		`env.SetReducedMotion(true)`,
		`dom = env.HydrateSSR("/done")`,
		"env.AssertNoLeaks()",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated regression test missing %q\n%s", want, code)
		}
	}
}

func TestDecodeJSONDoSLimits(t *testing.T) {
	// 1. Oversized payload (> 16 MiB) rejected before parsing.
	oversized := make([]byte, (16<<20)+1)
	oversized[0] = '{'
	oversized[len(oversized)-1] = '}'
	if _, err := replay.DecodeJSON(oversized); err == nil {
		t.Fatal("expected error for oversized JSON payload")
	}

	// 2. Excess step count (> 100_000 steps) rejected.
	var sb strings.Builder
	sb.WriteString(`{"formatVersion":1,"steps":[`)
	for i := 0; i < 100_001; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{}`)
	}
	sb.WriteString(`]}`)
	if _, err := replay.DecodeJSON([]byte(sb.String())); err == nil {
		t.Fatal("expected error when step count exceeds maxReplaySteps")
	}

	// 3. Deeply nested skipped arrays (> 64 levels) rejected without stack overflow.
	deepArr := `{"formatVersion":1,"extra":` + strings.Repeat("[", 70) + strings.Repeat("]", 70) + `}`
	if _, err := replay.DecodeJSON([]byte(deepArr)); err == nil {
		t.Fatal("expected error for deeply nested skipped JSON array")
	}

	// 4. Deeply nested skipped objects (> 64 levels) rejected without stack overflow.
	deepObj := `{"formatVersion":1,"extra":` + strings.Repeat(`{"a":`, 70) + `1` + strings.Repeat("}", 70) + `}`
	if _, err := replay.DecodeJSON([]byte(deepObj)); err == nil {
		t.Fatal("expected error for deeply nested skipped JSON object")
	}

	// 5. Nesting at safe depth (<= 64) still succeeds.
	okArr := `{"formatVersion":1,"extra":` + strings.Repeat("[", 32) + `1` + strings.Repeat("]", 32) + `}`
	if _, err := replay.DecodeJSON([]byte(okArr)); err != nil {
		t.Fatalf("expected depth-32 skipped array to succeed, got %v", err)
	}
}

func TestGenerateRegressionTestSelectorsPkgNameAndZeroTimer(t *testing.T) {
	sess := replay.Session{
		FormatVersion: replay.Version,
		InitialURL:    "/",
		Steps: []replay.Step{
			{Seq: 1, Kind: replay.EventClick, Selector: "#submit-btn"},
			{Seq: 2, Kind: replay.EventClick, Selector: ".btn-primary"},
			{Seq: 3, Kind: replay.EventInput, Selector: `[data-role="email"]`, Value: "a@b.c"},
			{Seq: 4, Kind: replay.EventTimerAdvance, Value: "0"},
			{Seq: 5, Kind: replay.EventTimerAdvance, Value: "-50"},
		},
	}

	code := replay.GenerateRegressionTest("-123foo", "TestSelectors", sess)

	// Must parse cleanly with go/parser (valid package name, no unused "time" import).
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "selectors_test.go", code, parser.AllErrors); err != nil {
		t.Fatalf("generated code failed go/parser: %v\n%s", err, code)
	}
	for _, want := range []string{
		"package foo",
		`dom.QueryAll("#submit-btn")[0].Click()`,
		`dom.QueryAll(".btn-primary")[0].Click()`,
		`dom.QueryAll("[data-role=\"email\"]")[0].Input("a@b.c")`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated code missing %q\n%s", want, code)
		}
	}
	if strings.Contains(code, "env.Clock().Advance") {
		t.Errorf("expected non-positive timer advances to omit env.Clock().Advance:\n%s", code)
	}
	if strings.Contains(code, `"time"`) {
		t.Errorf("expected unused time import to be omitted when all timer advances <= 0:\n%s", code)
	}

	// Verify edge-case package names produce valid Go package identifiers.
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"_", "package app_test"},
		{"func", "package app_test"},
		{"type", "package app_test"},
		{"123", "package app_test"},
		{"-99bar2", "package bar2"},
		{"my_pkg2", "package my_pkg2"},
	} {
		got := replay.GenerateRegressionTest(tc.in, "TestPkg", replay.Session{FormatVersion: replay.Version})
		if !strings.Contains(got, tc.want) {
			t.Errorf("GenerateRegressionTest(%q) missing %q\n%s", tc.in, tc.want, got)
		}
		if _, err := parser.ParseFile(token.NewFileSet(), "pkg_test.go", got, parser.AllErrors); err != nil {
			t.Errorf("GenerateRegressionTest(%q) produced invalid Go: %v\n%s", tc.in, err, got)
		}
	}
}
