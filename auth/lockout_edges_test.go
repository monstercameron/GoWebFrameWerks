//go:build !js || !wasm

package auth

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestAccountLockoutZeroConfigDefaults(t *testing.T) {
	now := edgeNow
	a := NewAccountLockout(LockoutConfig{Now: func() time.Time { return now }, FullTablePolicy: 99})
	for i := range defaultLockoutMaxAttempts - 1 {
		if locked, _ := a.RecordFailure("u"); locked {
			t.Fatalf("locked after %d failures", i+1)
		}
	}
	locked, retry := a.RecordFailure("u")
	if !locked || retry != defaultLockoutBase {
		t.Fatalf("fifth failure: locked %v for %v, want %v", locked, retry, defaultLockoutBase)
	}
	if a.fullTablePolicy != LockoutFallbackIP {
		t.Errorf("unknown policy became %v, want the IP fallback", a.fullTablePolicy)
	}

	// A base above the cap raises the cap rather than shortening the lockout.
	long := NewAccountLockout(LockoutConfig{MaxAttempts: 1, BaseLockout: 2 * time.Hour, MaxLockout: time.Minute, Now: func() time.Time { return now }})
	if _, retry := long.RecordFailure("u"); retry != 2*time.Hour {
		t.Errorf("got lockout %v, want 2h", retry)
	}
}

func TestAccountLockoutNilAndEmptyKeys(t *testing.T) {
	var none *AccountLockout
	none.SetLogger(slog.Default())
	none.RecordSuccess("u")
	if locked, _ := none.RecordFailure("u"); locked || none.Len() != 0 {
		t.Error("nil lockout tracked a failure")
	}
	if locked, _ := none.Check("u"); locked {
		t.Error("nil lockout reported a lock")
	}
	a := NewAccountLockout(LockoutConfig{MaxAttempts: 1})
	a.RecordSuccess("")
	if locked, _ := a.RecordFailure(""); locked || a.Len() != 0 {
		t.Error("an empty key was tracked")
	}
	if locked, _ := a.Check(""); locked {
		t.Error("an empty key was locked")
	}
}

func TestAccountLockoutForgetsElapsedEntries(t *testing.T) {
	now := edgeNow
	a := NewAccountLockout(LockoutConfig{MaxAttempts: 2, Window: time.Minute, BaseLockout: time.Minute, MaxEntries: 2, Now: func() time.Time { return now }})
	a.RecordFailure("stale")
	now = now.Add(time.Minute)
	if locked, _ := a.Check("stale"); locked || a.Len() != 0 {
		t.Errorf("an elapsed window was kept: len %d", a.Len())
	}
	// A lock that lapsed a full window ago is dropped when room is needed.
	for _, k := range []string{"a", "a", "b", "b"} {
		a.RecordFailure(k)
	}
	now = now.Add(3 * time.Minute)
	a.RecordFailure("c")
	if a.Len() != 1 {
		t.Errorf("got %d entries, want only the new one", a.Len())
	}
}

func TestAccountLockoutLogsFullTablePolicy(t *testing.T) {
	for policy, want := range map[LockoutFullTablePolicy]string{LockoutFailClosed: "fail_closed", LockoutFailOpen: "fail_open"} {
		var buf bytes.Buffer
		a := NewAccountLockout(LockoutConfig{MaxAttempts: 1, MaxEntries: 1, FullTablePolicy: policy, Now: func() time.Time { return edgeNow }})
		a.SetLogger(slog.New(slog.NewJSONHandler(&buf, nil)))
		a.RecordFailure("held")
		buf.Reset()
		locked, _ := a.Check("other")
		if locked != (policy == LockoutFailClosed) {
			t.Errorf("%s: locked = %v", want, locked)
		}
		if !strings.Contains(buf.String(), `"policy":"`+want+`"`) {
			t.Errorf("got log %q, want policy %s", buf.String(), want)
		}
	}
}

// NewAccountLockout always builds the limiter for the IP fallback. Should it
// ever be missing, a full table must refuse unknown keys rather than admit them.
func TestAccountLockoutFailsClosedWithoutALimiter(t *testing.T) {
	a := NewAccountLockout(LockoutConfig{MaxAttempts: 1, MaxEntries: 1, Now: func() time.Time { return edgeNow }})
	a.ipLimiter = nil
	a.RecordFailure("held")
	if locked, retry := a.Check("other"); !locked || retry <= 0 {
		t.Errorf("got locked %v for %v, want a refusal", locked, retry)
	}
}

func TestPasskeyOptionsRejectInvalidInput(t *testing.T) {
	challenge := make([]byte, minPasskeyChallengeBytes)
	bad := []PasskeyDescriptor{{}}
	create := func(edit func(*PasskeyCreateOptions)) error {
		o := PasskeyCreateOptions{RP: PasskeyRP{Name: "rp"}, User: PasskeyUser{ID: []byte("u"), Name: "n"}, Challenge: challenge}
		edit(&o)
		return ValidatePasskeyCreateOptions(o)
	}
	request := func(edit func(*PasskeyRequestOptions)) error {
		o := PasskeyRequestOptions{Challenge: challenge}
		edit(&o)
		return ValidatePasskeyRequestOptions(o)
	}
	store := NewChallengeStore(0, 0)
	_, emptyKeyCreate := store.BuildCreateOptions("", PasskeyRP{Name: "rp"}, PasskeyUser{ID: []byte("u"), Name: "n"})
	_, badUserCreate := store.BuildCreateOptions("k", PasskeyRP{}, PasskeyUser{})
	_, emptyKeyRequest := store.BuildRequestOptions("", "rp")
	_, badCredRequest := store.BuildRequestOptions("k", "rp", bad...)
	_, shortRequest := NewPasskeyRequestOptions("rp", nil)
	_, shortCreate := NewPasskeyCreateOptions(PasskeyRP{Name: "rp"}, PasskeyUser{ID: []byte("u"), Name: "n"}, nil)
	var none *ChallengeStore
	_, nilIssue := none.Issue("k")

	for name, err := range map[string]error{
		"create without rp name":    create(func(o *PasskeyCreateOptions) { o.RP.Name = "" }),
		"create without user name":  create(func(o *PasskeyCreateOptions) { o.User.Name = "" }),
		"create with long user id":  create(func(o *PasskeyCreateOptions) { o.User.ID = make([]byte, maxPasskeyUserIDBytes+1) }),
		"create short challenge":    create(func(o *PasskeyCreateOptions) { o.Challenge = challenge[1:] }),
		"create negative timeout":   create(func(o *PasskeyCreateOptions) { o.TimeoutMS = -1 }),
		"create bad resident key":   create(func(o *PasskeyCreateOptions) { o.ResidentKey = "maybe" }),
		"create bad verification":   create(func(o *PasskeyCreateOptions) { o.UserVerification = "maybe" }),
		"create empty exclusion":    create(func(o *PasskeyCreateOptions) { o.ExcludeCredentials = bad }),
		"request short challenge":   request(func(o *PasskeyRequestOptions) { o.Challenge = challenge[1:] }),
		"request negative timeout":  request(func(o *PasskeyRequestOptions) { o.TimeoutMS = -1 }),
		"request bad verification":  request(func(o *PasskeyRequestOptions) { o.UserVerification = "maybe" }),
		"request empty credential":  request(func(o *PasskeyRequestOptions) { o.AllowCredentials = bad }),
		"build create without key":  emptyKeyCreate,
		"build create bad user":     badUserCreate,
		"build request without key": emptyKeyRequest,
		"build request bad cred":    badCredRequest,
		"new request no challenge":  shortRequest,
		"new create no challenge":   shortCreate,
		"nil store issue":           nilIssue,
	} {
		if !errors.Is(err, ErrPasskeyInvalid) {
			t.Errorf("%s: got %v, want ErrPasskeyInvalid", name, err)
		}
	}
	// Refused options must not leave a challenge behind.
	if store.Len() != 0 {
		t.Errorf("got %d stored challenges, want 0", store.Len())
	}
	if err := none.Consume("k", challenge); !errors.Is(err, ErrChallengeNotFound) {
		t.Errorf("nil store consume: got %v", err)
	}
	if none.Len() != 0 || none.Prune() != 0 {
		t.Error("nil store reported challenges")
	}
}
