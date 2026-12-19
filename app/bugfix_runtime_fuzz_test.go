//go:build !js || !wasm

package app

import (
	"bytes"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/router"
)

func TestBugfixTelemetryIngestScrubsAllBeaconFields(t *testing.T) {
	var logBuf bytes.Buffer
	// Drop the logger's own time attribute: its nanosecond digits can contain short
	// numeric secrets such as "999" by chance, which made this test flaky.
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	}))

	var gotCrash ClientCrashReport
	var gotVital WebVitalReport
	mux := router.New()
	mux.Handle("/", nil)
	a := New(mux, WithTelemetry("",
		WithOnClientCrash(func(r ClientCrashReport) { gotCrash = r }),
		WithOnWebVital(func(r WebVitalReport) { gotVital = r }),
	))
	handler := a.Handler(WithLogger(logger))

	crashReq := httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(`{
		"type":"crash",
		"code":2,
		"error":"Bearer secret-jwt",
		"stack":"at /cb?token=tok123",
		"url":"/auth?password=\"pw1\"",
		"route":"/r?api_key=k999",
		"requestId":"req token=ridsecret",
		"buildHash":"bh-sk-live-bh1",
		"recentActions":["GET /x?secret='s1'",{"kind":"POST","target":"/y?access_token=act1"}]
	}`))
	crashReq.Header.Set("User-Agent", "UA Bearer uatok123")
	crashRec := httptest.NewRecorder()
	handler.ServeHTTP(crashRec, crashReq)
	if crashRec.Code != http.StatusNoContent {
		t.Fatalf("crash beacon status = %d, want 204", crashRec.Code)
	}

	vitalBody := `{"type":"vital","name":"LCP token=vname1","value":12,"rating":"good sk-vrat1","buildHash":"bh-Bearer vbh1","requestId":"r secret=vrid1","url":"/v?access_token=at123"}`
	vitalRec := httptest.NewRecorder()
	handler.ServeHTTP(vitalRec, httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(vitalBody)))
	if vitalRec.Code != http.StatusNoContent {
		t.Fatalf("vital beacon status = %d, want 204", vitalRec.Code)
	}

	logBody := `{"type":"log","level":"error","message":"leak sk-live-999 password=48151623","sessionId":"sess token=sid1","attrs":{"detail":"Bearer hdrtok","token=ksec1":"ok","nested":{"url":"/n?password='npw1'"},"arr":["ghp_arrsec1"]}}`
	logRec := httptest.NewRecorder()
	handler.ServeHTTP(logRec, httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(logBody)))
	if logRec.Code != http.StatusNoContent {
		t.Fatalf("log beacon status = %d, want 204", logRec.Code)
	}

	batchBody := `{"type":"log_batch","entries":[{"level":"warn","message":"batch secret='bsec1'","attrs":{"a":"AIzaBatchKey1"}}]}`
	batchRec := httptest.NewRecorder()
	handler.ServeHTTP(batchRec, httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(batchBody)))
	if batchRec.Code != http.StatusNoContent {
		t.Fatalf("log_batch beacon status = %d, want 204", batchRec.Code)
	}

	logsBody := `{"type":"logs","records":[{"level":"info","msg":"rec password=\"rpw1\"","extra":"AKIAIOSFODNN7EXAMPLE"}]}`
	logsRec := httptest.NewRecorder()
	handler.ServeHTTP(logsRec, httptest.NewRequest(http.MethodPost, "/_fw/telemetry", strings.NewReader(logsBody)))
	if logsRec.Code != http.StatusNoContent {
		t.Fatalf("logs beacon status = %d, want 204", logsRec.Code)
	}

	secrets := []string{
		"secret-jwt", "tok123", "pw1", "k999", "ridsecret", "bh1", "s1", "act1", "uatok123",
		"vname1", "vrat1", "vbh1", "vrid1", "at123",
		"sk-live-999", "48151623", "sid1", "hdrtok", "ksec1", "npw1", "arrsec1",
		"bsec1", "BatchKey1",
		"rpw1", "IOSFODNN7EXAMPLE",
	}
	logs := logBuf.String()
	crashJoined := strings.Join([]string{
		gotCrash.Error, gotCrash.Stack, gotCrash.SymbolicatedStack,
		gotCrash.URL, gotCrash.Route, gotCrash.RequestID,
		gotCrash.BuildHash, gotCrash.UserAgent,
		strings.Join(gotCrash.RecentActions, " "),
	}, " ")
	vitalJoined := strings.Join([]string{
		gotVital.Name, gotVital.Rating, gotVital.BuildHash,
		gotVital.RequestID, gotVital.URL,
	}, " ")

	for _, secret := range secrets {
		if strings.Contains(logs, secret) {
			t.Errorf("telemetry log leaked secret %q in %s", secret, logs)
		}
		if strings.Contains(crashJoined, secret) {
			t.Errorf("ClientCrashReport leaked secret %q in %q", secret, crashJoined)
		}
		if strings.Contains(vitalJoined, secret) {
			t.Errorf("WebVitalReport leaked secret %q in %q", secret, vitalJoined)
		}
	}
}

func TestBugfixHistVecInvalidObservationsNoAllocSeries(t *testing.T) {
	hv := newHistVec(2)
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.001, -math.MaxFloat64} {
		hv.observe("bad", bad)
	}
	if got := hv.snapshot(); len(got) != 0 {
		t.Fatalf("histVec snapshot len = %d, want 0 (%+v)", len(got), got)
	}

	// Valid observations still record normally and do not lose capacity slots to invalid ones.
	hv.observe("a", 0.01)
	hv.observe("b", 0.02)
	if got := hv.snapshot(); len(got) != 2 || got[0].key != "a" || got[1].key != "b" {
		t.Fatalf("histVec valid snapshot = %+v, want keys [a, b]", got)
	}
}

func FuzzBugfixScrubTelemetryText(f *testing.F) {
	seeds := []string{
		"",
		"clean/path?tab=1",
		"token=abc",
		"token=[REDACTED]",
		"token=[REDACTED]tail",
		"token=[REDACTED]]",
		`password="pw1"`,
		`secret='s2'`,
		`password="a \"b\" c"`,
		`password="unclosed`,
		`Authorization: Bearer eyJhbGciOiJIUzI1NiJ9`,
		`Authorization: Bearer "my secret jwt"`,
		`Bearer [REDACTED]extra`,
		`key sk-live-123456`,
		`key sk-"quoted 123"`,
		`sk-[REDACTED]extra`,
		`GET /x?code=abc&api_key=k1&access_token=a1`,
		`[token=abc]`,
		`token=a]b`,
		`token=""`,
		`sk-`,
		`Bearer   `,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	const (
		seededQuerySecret  = "ZZSEEDQUERY987654"
		seededBearerSecret = "ZZSEEDBEARER987654"
		seededAPIKeySecret = "ZZSEEDAPIKEY987654"
	)

	f.Fuzz(func(t *testing.T, input string) {
		once := scrubTelemetryText(input)
		twice := scrubTelemetryText(once)
		if twice != once {
			t.Fatalf("scrubTelemetryText not idempotent:\n input: %q\n  once: %q\n twice: %q", input, once, twice)
		}

		// Verify seeded secrets in supported shapes never survive scrubbing,
		// and the scrubbed output remains idempotent. Place payloads before
		// arbitrary fuzz bytes so an unclosed quote inside input cannot pair
		// with the opening quote of the seeded secret.
		cases := []struct {
			text   string
			secret string
		}{
			{text: "token=" + seededQuerySecret + " " + input, secret: seededQuerySecret},
			{text: `password="` + seededQuerySecret + `" ` + input, secret: seededQuerySecret},
			{text: `secret='` + seededQuerySecret + `' ` + input, secret: seededQuerySecret},
			{text: "Authorization: Bearer " + seededBearerSecret + " " + input, secret: seededBearerSecret},
			{text: `Authorization: Bearer "` + seededBearerSecret + `" ` + input, secret: seededBearerSecret},
			{text: "sk-" + seededAPIKeySecret + " " + input, secret: seededAPIKeySecret},
			{text: `sk-"` + seededAPIKeySecret + `" ` + input, secret: seededAPIKeySecret},
		}
		for _, tc := range cases {
			s1 := scrubTelemetryText(tc.text)
			if strings.Contains(s1, tc.secret) {
				t.Fatalf("scrubTelemetryText(%q) leaked seeded secret %q in %q", tc.text, tc.secret, s1)
			}
			if s2 := scrubTelemetryText(s1); s2 != s1 {
				t.Fatalf("scrubTelemetryText not idempotent with seeded secret:\n input: %q\n  once: %q\n twice: %q", tc.text, s1, s2)
			}
		}
	})
}
