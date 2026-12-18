//go:build !js || !wasm

package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func parseAuthJSONLogs(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("failed to decode JSON log line %q: %v", line, err)
		}
		records = append(records, rec)
	}
	return records
}

func TestAccountLockoutSecurityLogging(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	lockout := NewAccountLockout(LockoutConfig{
		MaxAttempts:     2,
		Window:          10 * time.Minute,
		BaseLockout:     time.Minute,
		MaxLockout:      10 * time.Minute,
		MaxEntries:      2,
		FullTablePolicy: LockoutFallbackIP,
		IPRate:          0.01,
		IPBurst:         1,
		Now:             func() time.Time { return now },
		Logger:          logger,
	})

	secretSubject := "alice-super-secret@example.com"
	locked, _ := lockout.RecordFailure(secretSubject)
	if locked {
		t.Fatalf("first failure should not lock")
	}
	if buf.Len() != 0 {
		t.Fatalf("unexpected log before lockout threshold: %s", buf.String())
	}

	locked, retry := lockout.RecordFailure(secretSubject)
	if !locked || retry != time.Minute {
		t.Fatalf("second failure should lock for 1m, got locked=%v retry=%v", locked, retry)
	}

	logs := parseAuthJSONLogs(t, &buf)
	if len(logs) != 1 {
		t.Fatalf("log count = %d, want 1 (%s)", len(logs), buf.String())
	}
	ev := logs[0]
	if ev["level"] != "WARN" || ev["event"] != "auth_account_locked" || ev["retry_after_sec"] != float64(60) {
		t.Fatalf("unexpected lockout log record: %#v", ev)
	}
	subHash, ok := ev["subject_hash"].(string)
	if !ok || len(subHash) != 16 {
		t.Fatalf("expected 16-char subject_hash, got %#v", ev["subject_hash"])
	}
	if strings.Contains(buf.String(), secretSubject) {
		t.Fatalf("raw subject leaked into security log: %s", buf.String())
	}

	// Fill the second slot to saturate the table.
	lockout.RecordFailure("bob@example.com")
	lockout.RecordFailure("bob@example.com")

	// Table is now 100% full of actively locked entries; unknown key triggers IP fallback.
	buf.Reset()
	locked, _ = lockout.RecordFailureIP("charlie@example.com", "203.0.113.10")
	if locked {
		t.Fatalf("first IP fallback failure within burst should not throttle")
	}
	logs = parseAuthJSONLogs(t, &buf)
	if len(logs) != 1 {
		t.Fatalf("log count = %d, want 1 (%s)", len(logs), buf.String())
	}
	ev = logs[0]
	if ev["event"] != "auth_lockout_table_full" || ev["policy"] != "fallback_ip" ||
		ev["ip"] != "203.0.113.10" || ev["throttled"] != false {
		t.Fatalf("unexpected table-full fallback log: %#v", ev)
	}
	if strings.Contains(buf.String(), "charlie@example.com") {
		t.Fatalf("raw account key leaked into table-full log: %s", buf.String())
	}

	// Second attempt from same IP exhausts IP burst and logs throttled=true.
	buf.Reset()
	locked, _ = lockout.CheckIP("dave@example.com", "203.0.113.10")
	if !locked {
		t.Fatalf("expected IP fallback throttling after burst exhausted")
	}
	logs = parseAuthJSONLogs(t, &buf)
	if len(logs) != 1 {
		t.Fatalf("log count = %d, want 1 (%s)", len(logs), buf.String())
	}
	ev = logs[0]
	if ev["event"] != "auth_lockout_table_full" || ev["policy"] != "fallback_ip" ||
		ev["ip"] != "203.0.113.10" || ev["throttled"] != true {
		t.Fatalf("unexpected throttled table-full log: %#v", ev)
	}

	// SetLogger(nil) silences subsequent events.
	buf.Reset()
	lockout.SetLogger(nil)
	lockout.CheckIP("eve@example.com", "203.0.113.10")
	if buf.Len() != 0 {
		t.Fatalf("expected no logs after SetLogger(nil), got %s", buf.String())
	}
}

func TestCookieCodecSessionRejectedSecurityLogging(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	secret := []byte("super-secret-cookie-key-at-least-32-bytes!!")
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	store := NewMemorySessionStore[string]()
	store.now = func() time.Time { return now }

	codec, err := NewCookieCodec[string](CookieConfig{
		Name:   "fw_sess_test",
		Secret: secret,
		TTL:    time.Hour,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	codec.WithSessionStore(store)
	codec.SetLogger(logger)

	sessID := "raw-session-secret-id-999"
	w := httptest.NewRecorder()
	if err := codec.SetCookie(w, Session[string]{ID: sessID, User: "alice"}); err != nil {
		t.Fatal(err)
	}
	validCookie := w.Result().Cookies()[0]

	t.Run("missing cookie does not log warning", func(t *testing.T) {
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/profile", nil)
		_, err := codec.VerifyRequest(req)
		if err != ErrInvalidToken {
			t.Fatalf("err = %v, want ErrInvalidToken", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("anonymous request without cookie should not log, got %s", buf.String())
		}
	})

	t.Run("tampered cookie signature", func(t *testing.T) {
		buf.Reset()
		tampered := validCookie.Value[:len(validCookie.Value)-2] + "AA"
		if tampered == validCookie.Value {
			tampered = validCookie.Value[:len(validCookie.Value)-2] + "BB"
		}
		req := httptest.NewRequest(http.MethodGet, "/profile", nil)
		req.AddCookie(&http.Cookie{Name: "fw_sess_test", Value: tampered})

		_, err := codec.VerifyRequest(req)
		if err != ErrInvalidSignature {
			t.Fatalf("err = %v, want ErrInvalidSignature", err)
		}
		logs := parseAuthJSONLogs(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1 (%s)", len(logs), buf.String())
		}
		ev := logs[0]
		if ev["level"] != "WARN" || ev["event"] != "auth_session_rejected" || ev["reason"] != "invalid_signature" {
			t.Fatalf("unexpected tampered cookie log: %#v", ev)
		}
		raw := buf.String()
		if strings.Contains(raw, tampered) || strings.Contains(raw, string(secret)) || strings.Contains(raw, validCookie.Value) {
			t.Fatalf("secret or raw token leaked in security log: %s", raw)
		}
	})

	t.Run("revoked session", func(t *testing.T) {
		if err := codec.Revoke(context.Background(), sessID); err != nil {
			t.Fatal(err)
		}
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/profile", nil)
		req.AddCookie(validCookie)

		_, err := codec.VerifyRequest(req)
		if err != ErrSessionRevoked {
			t.Fatalf("err = %v, want ErrSessionRevoked", err)
		}
		logs := parseAuthJSONLogs(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1 (%s)", len(logs), buf.String())
		}
		ev := logs[0]
		if ev["level"] != "WARN" || ev["event"] != "auth_session_rejected" || ev["reason"] != "revoked" {
			t.Fatalf("unexpected revoked session log: %#v", ev)
		}
		raw := buf.String()
		if strings.Contains(raw, sessID) || strings.Contains(raw, validCookie.Value) || strings.Contains(raw, string(secret)) {
			t.Fatalf("raw session ID, token, or secret leaked in security log: %s", raw)
		}
	})

	t.Run("expired session", func(t *testing.T) {
		now = now.Add(2 * time.Hour)
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/profile", nil)
		req.AddCookie(validCookie)

		_, err := codec.VerifyRequest(req)
		if err != ErrSessionExpired {
			t.Fatalf("err = %v, want ErrSessionExpired", err)
		}
		logs := parseAuthJSONLogs(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1 (%s)", len(logs), buf.String())
		}
		ev := logs[0]
		if ev["event"] != "auth_session_rejected" || ev["reason"] != "expired" {
			t.Fatalf("unexpected expired session log: %#v", ev)
		}
	})

	t.Run("direct Decode invalid signature", func(t *testing.T) {
		buf.Reset()
		tampered := "v1.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		_, err := codec.Decode(tampered)
		if err != ErrInvalidSignature {
			t.Fatalf("err = %v, want ErrInvalidSignature", err)
		}
		logs := parseAuthJSONLogs(t, &buf)
		if len(logs) != 1 || logs[0]["event"] != "auth_session_rejected" || logs[0]["reason"] != "invalid_signature" {
			t.Fatalf("unexpected Decode invalid signature log: %#v", logs)
		}
		if strings.Contains(buf.String(), tampered) {
			t.Fatalf("raw token leaked in Decode log: %s", buf.String())
		}
	})
}
