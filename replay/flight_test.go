package replay_test

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/replay"
)

func TestFlightRecorderRingBufferWrapAround(t *testing.T) {
	ctx := context.Background()
	fr := replay.NewFlightRecorder(ctx, replay.FlightOptions{
		MaxSteps: 4,
		URL:      "/dashboard",
	})
	if fr.Cap() != 4 {
		t.Fatalf("Cap got %d, want 4", fr.Cap())
	}

	for i := 1; i <= 10; i++ {
		fr.Record(replay.Step{
			Kind:     replay.EventClick,
			Selector: "testid:item-" + strconv.Itoa(i),
			Value:    "val-" + strconv.Itoa(i),
			Meta:     map[string]string{"idx": strconv.Itoa(i)},
		})
	}

	if fr.Len() != 4 {
		t.Fatalf("Len got %d, want 4", fr.Len())
	}

	snap := fr.Snapshot(nil)
	if snap.FormatVersion != replay.Version {
		t.Fatalf("FormatVersion got %d, want %d", snap.FormatVersion, replay.Version)
	}
	if snap.InitialURL != "/dashboard" {
		t.Fatalf("InitialURL got %q, want /dashboard", snap.InitialURL)
	}
	if len(snap.Steps) != 4 {
		t.Fatalf("len(Steps) got %d, want 4", len(snap.Steps))
	}

	wantSeqs := []int{7, 8, 9, 10}
	for i, wantSeq := range wantSeqs {
		st := snap.Steps[i]
		if st.Seq != wantSeq {
			t.Errorf("step[%d].Seq got %d, want %d", i, st.Seq, wantSeq)
		}
		wantVal := "val-" + strconv.Itoa(wantSeq)
		if st.Value != wantVal {
			t.Errorf("step[%d].Value got %q, want %q", i, st.Value, wantVal)
		}
		if st.Meta["idx"] != strconv.Itoa(wantSeq) {
			t.Errorf("step[%d].Meta[idx] got %q, want %d", i, st.Meta["idx"], wantSeq)
		}
	}

	// Snapshot must be detached from internal ring buffer state.
	snap.Steps[0].Value = "mutated"
	snap.Steps[0].Meta["idx"] = "mutated"
	snap2 := fr.Snapshot(nil)
	if snap2.Steps[0].Value != "val-7" || snap2.Steps[0].Meta["idx"] != "7" {
		t.Fatalf("Snapshot was not detached: got %+v", snap2.Steps[0])
	}
}

func TestFlightRecorderDefaultCapAndContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	fr := replay.NewFlightRecorder(ctx, replay.FlightOptions{})
	if fr.Cap() != 200 {
		t.Fatalf("default Cap got %d, want 200", fr.Cap())
	}

	fr.Record(replay.Step{Kind: replay.EventClick, Selector: "#first"})
	cancel()
	fr.Record(replay.Step{Kind: replay.EventClick, Selector: "#after-cancel"})

	snap := fr.Snapshot(nil)
	if snap.InitialURL != "/" {
		t.Fatalf("default InitialURL got %q, want /", snap.InitialURL)
	}
	if len(snap.Steps) != 1 || snap.Steps[0].Selector != "#first" {
		t.Fatalf("expected only pre-cancel step, got %+v", snap.Steps)
	}
}

func TestFlightRecorderSelectorRedaction(t *testing.T) {
	fr := replay.NewFlightRecorder(context.Background(), replay.FlightOptions{
		MaxSteps: 16,
		URL:      "/login",
	})

	cases := []struct {
		step      replay.Step
		wantValue string
	}{
		{
			step:      replay.Step{Kind: replay.EventInput, Selector: `input[type="password"]`, Value: "hunter2"},
			wantValue: "[REDACTED]",
		},
		{
			step:      replay.Step{Kind: replay.EventInput, Selector: `input[DATA-FW-REDACT="true"]`, Value: "private-note"},
			wantValue: "[REDACTED]",
		},
		{
			step:      replay.Step{Kind: replay.EventInput, Selector: "#PASSWORD", Value: "s3cr3t"},
			wantValue: "[REDACTED]",
		},
		{
			step:      replay.Step{Kind: replay.EventInput, Selector: "#token", Value: "opaque-value"},
			wantValue: "[REDACTED]",
		},
		{
			step:      replay.Step{Kind: replay.EventInput, Selector: "#client-secret", Value: "my-secret"},
			wantValue: "[REDACTED]",
		},
		{
			step:      replay.Step{Kind: replay.EventSignalSet, Target: "auth.token", Value: "raw-session-val"},
			wantValue: "[REDACTED]",
		},
		{
			// Empty value on a click should stay empty.
			step:      replay.Step{Kind: replay.EventClick, Selector: "#password-toggle"},
			wantValue: "",
		},
		{
			// Normal field remains unredacted when free of PII patterns.
			step:      replay.Step{Kind: replay.EventInput, Selector: "#search", Value: "golang wasm"},
			wantValue: "golang wasm",
		},
	}

	for _, tc := range cases {
		fr.Record(tc.step)
	}

	// Also verify sensitive Meta keys and inline PII in Meta values.
	fr.Record(replay.Step{
		Kind:   replay.EventRPCResponse,
		Target: "users.me",
		Value:  `{"ok":true}`,
		Meta:   map[string]string{"secret": "topsecret", "note": "contact ada@example.com"},
	})

	snap := fr.Snapshot(nil)
	if len(snap.Steps) != len(cases)+1 {
		t.Fatalf("len(Steps) got %d, want %d", len(snap.Steps), len(cases)+1)
	}
	for i, tc := range cases {
		if got := snap.Steps[i].Value; got != tc.wantValue {
			t.Errorf("case %d (%s/%s): Value got %q, want %q", i, tc.step.Selector, tc.step.Target, got, tc.wantValue)
		}
	}

	metaStep := snap.Steps[len(cases)]
	if got := metaStep.Meta["secret"]; got != "[REDACTED]" {
		t.Errorf("Meta[secret] got %q, want [REDACTED]", got)
	}
	if got := metaStep.Meta["note"]; got != "contact [REDACTED]" {
		t.Errorf("Meta[note] got %q, want %q", got, "contact [REDACTED]")
	}
}

func TestRedactStringPatternsZeroRegexp(t *testing.T) {
	p := replay.DefaultRedactPolicy()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "email in sentence preserves trailing period",
			in:   "Contact ada.lovelace+dev@sub.example.co.uk. Thanks!",
			want: "Contact [REDACTED]. Thanks!",
		},
		{
			name: "multiple emails",
			in:   "from a@b.io to user_1@example.com",
			want: "from [REDACTED] to [REDACTED]",
		},
		{
			name: "non-email handles preserved",
			in:   "ping @alice or user@localhost for status",
			want: "ping @alice or user@localhost for status",
		},
		{
			name: "bearer token case-insensitive",
			in:   "Authorization: Bearer tok_abc123.def456; next=bearer xyz987",
			want: "Authorization: [REDACTED]; next=[REDACTED]",
		},
		{
			name: "jwt three segments",
			in:   "jwt=eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U ok",
			want: "jwt=[REDACTED] ok",
		},
		{
			name: "stripe and github tokens",
			in:   "keys sk_live_51AbCdEfGhIjKlMn and ghp_1234567890abcdef",
			want: "keys [REDACTED] and [REDACTED]",
		},
		{
			name: "non-boundary sk_ identifier preserved",
			in:   "task_manager_12345678",
			want: "task_manager_12345678",
		},
		{
			name: "16-digit card with dashes",
			in:   "card: 4111-1111-1111-1111!",
			want: "card: [REDACTED]!",
		},
		{
			name: "16-digit card with spaces",
			in:   "4532 0151 1283 0366",
			want: "[REDACTED]",
		},
		{
			name: "13-digit and 19-digit compact cards",
			in:   "a=4111111111111 b=1234567890123456789",
			want: "a=[REDACTED] b=[REDACTED]",
		},
		{
			name: "12-digit and 20-digit numbers not cards",
			in:   "short=123456789012 long=12345678901234567890",
			want: "short=123456789012 long=12345678901234567890",
		},
		{
			name: "timestamps and fnv hashes preserved",
			in:   "ts=2026-12-18 13:43:45 hash=fnv1a64:0123456789abcdef",
			want: "ts=2026-12-18 13:43:45 hash=fnv1a64:0123456789abcdef",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := replay.RedactString(tc.in, p); got != tc.want {
				t.Fatalf("RedactString(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}

	// Verify individual policy toggles and Custom scrubber.
	customPolicy := replay.RedactPolicy{
		RedactEmails:      false,
		RedactTokens:      false,
		RedactCardNumbers: false,
		Custom: func(field, val string) string {
			return strings.ReplaceAll(val, "FOO", "[CUSTOM:"+field+"]")
		},
	}
	if got := replay.RedactString("ada@example.com FOO", customPolicy); got != "ada@example.com [CUSTOM:]" {
		t.Fatalf("custom RedactString got %q", got)
	}
}

func TestFlightRecorderCustomScrubberAndExportCrashReportRoundTrip(t *testing.T) {
	var callbackBytes []byte
	fr := replay.NewFlightRecorder(context.Background(), replay.FlightOptions{
		MaxSteps: 5,
		URL:      "/checkout?email=ada@example.com",
		Policy: replay.RedactPolicy{
			RedactSelectors:   []string{"#password"},
			RedactEmails:      true,
			RedactTokens:      true,
			RedactCardNumbers: true,
			Custom: func(field, val string) string {
				if field == "#promo" {
					return strings.ReplaceAll(val, "VIP", "[VIP]")
				}
				return val
			},
		},
		OnCrash: func(crashJSON []byte) {
			callbackBytes = append([]byte(nil), crashJSON...)
			// Mutate argument to verify caller slice isolation.
			if len(crashJSON) > 0 {
				crashJSON[0] = 'X'
			}
		},
	})

	fr.Record(replay.Step{Kind: replay.EventInput, Selector: "#password", Value: "super-secret"})
	fr.Record(replay.Step{Kind: replay.EventInput, Selector: "#promo", Value: "code=VIP-2026"})
	fr.Record(replay.Step{Kind: replay.EventInput, Selector: "#card", Value: "4111-2222-3333-4444"})

	crashErr := errors.New("rpc failed for ada@example.com with Bearer tok_999999")
	raw, err := fr.ExportCrashReport(crashErr)
	if err != nil {
		t.Fatalf("ExportCrashReport failed: %v", err)
	}
	if len(callbackBytes) == 0 {
		t.Fatal("expected OnCrash callback to be invoked")
	}
	if !bytes.Equal(raw, callbackBytes) {
		t.Fatalf("OnCrash bytes mismatch:\n raw=%s\ncall=%s", raw, callbackBytes)
	}

	// Ensure no sensitive data leaked anywhere in JSON output.
	rawStr := string(raw)
	for _, leaked := range []string{"super-secret", "ada@example.com", "4111-2222-3333-4444", "tok_999999"} {
		if strings.Contains(rawStr, leaked) {
			t.Fatalf("crash report leaked %q in %s", leaked, rawStr)
		}
	}

	decoded, err := replay.DecodeJSON(raw)
	if err != nil {
		t.Fatalf("DecodeJSON failed: %v", err)
	}
	if decoded.FormatVersion != replay.Version {
		t.Fatalf("FormatVersion got %d, want %d", decoded.FormatVersion, replay.Version)
	}
	if decoded.InitialURL != "/checkout?email=[REDACTED]" {
		t.Fatalf("InitialURL got %q", decoded.InitialURL)
	}
	if decoded.ExpectedError != "rpc failed for [REDACTED] with [REDACTED]" {
		t.Fatalf("ExpectedError got %q", decoded.ExpectedError)
	}
	if len(decoded.Steps) != 3 {
		t.Fatalf("len(Steps) got %d, want 3", len(decoded.Steps))
	}
	if decoded.Steps[0].Value != "[REDACTED]" {
		t.Errorf("step[0].Value got %q, want [REDACTED]", decoded.Steps[0].Value)
	}
	if decoded.Steps[1].Value != "code=[VIP]-2026" {
		t.Errorf("step[1].Value got %q, want code=[VIP]-2026", decoded.Steps[1].Value)
	}
	if decoded.Steps[2].Value != "[REDACTED]" {
		t.Errorf("step[2].Value got %q, want [REDACTED]", decoded.Steps[2].Value)
	}
}

func TestFlightRecorderConcurrentAccess(t *testing.T) {
	fr := replay.NewFlightRecorder(context.Background(), replay.FlightOptions{MaxSteps: 32})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				fr.Record(replay.Step{
					Kind:     replay.EventInput,
					Selector: "#note",
					Value:    "worker-" + strconv.Itoa(id) + " ada@example.com",
				})
				if i%10 == 0 {
					_ = fr.Snapshot(nil)
				}
			}
		}(g)
	}
	wg.Wait()

	if fr.Len() != 32 {
		t.Fatalf("Len got %d, want 32", fr.Len())
	}
	raw, err := fr.ExportCrashReport(nil)
	if err != nil {
		t.Fatalf("ExportCrashReport failed: %v", err)
	}
	if strings.Contains(string(raw), "ada@example.com") {
		t.Fatalf("concurrent crash report leaked email: %s", raw)
	}
}
