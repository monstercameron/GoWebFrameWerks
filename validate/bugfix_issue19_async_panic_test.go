package validate_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

func TestBugfixIssue19AsyncRulePanicFailsClosed(t *testing.T) {
	tests := []struct {
		name string
		rule validate.AsyncRule
	}{
		{
			name: "panic on immediate goroutine path",
			rule: func(_ context.Context, _ string) string { panic("rule bug") },
		},
		{
			name: "panic with typed value",
			rule: func(_ context.Context, _ string) string { panic(42) },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			form := bugfixIssue19AccountForm(tc.rule)
			form.SetField("name", "alice")
			waitUntil(t, 2*time.Second, func() bool {
				return !form.IsValidating(rx.Untracked(), "name")
			}, "panicking async check to finish")
			if got := form.FieldError(rx.Untracked(), "name"); got == "" {
				t.Fatal("FieldError after rule panic: got empty, want a failure message")
			}
			if form.Validate() {
				t.Fatal("Validate after rule panic: got true, want false")
			}
		})
	}
}

func TestBugfixIssue19AsyncNewerCheckKeepsValidating(t *testing.T) {
	releaseOld := make(chan struct{})
	releaseNew := make(chan struct{})
	var finished atomic.Int32
	form := bugfixIssue19AccountForm(func(_ context.Context, v string) string {
		defer finished.Add(1)
		if v == "old" {
			<-releaseOld
			return ""
		}
		<-releaseNew
		return ""
	})
	form.SetField("name", "old")
	form.SetField("name", "new")
	close(releaseOld)
	// The superseded check finishes with a stale result while the newer check is still blocked.
	waitUntil(t, 2*time.Second, func() bool {
		return finished.Load() == 1
	}, "superseded check to finish")
	waitUntil(t, 2*time.Second, func() bool {
		return form.FieldError(rx.Untracked(), "name") == ""
	}, "superseded check result to be ignored")
	if !form.IsValidating(rx.Untracked(), "name") {
		t.Fatal("Validating after superseded check finished: got false, want true while newer check runs")
	}
	if form.Validate() {
		t.Fatal("Validate while newer async check pending: got true, want false")
	}
	close(releaseNew)
	waitUntil(t, 2*time.Second, func() bool {
		return !form.IsValidating(rx.Untracked(), "name")
	}, "newer check to finish")
}
