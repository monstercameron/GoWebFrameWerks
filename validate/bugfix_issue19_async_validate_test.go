package validate_test

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type bugfixIssue19Account struct {
	Name string
}

func bugfixIssue19AccountForm(rule validate.AsyncRule) *validate.Form[bugfixIssue19Account] {
	schema := validate.NewSchema(
		validate.Field("name", func(a bugfixIssue19Account) string { return a.Name },
			validate.Required("name required")),
	)
	form := validate.NewForm(context.Background(), bugfixIssue19Account{}, schema)
	form.AddAsyncRule("name", 0, rule)
	return form
}

func TestBugfixIssue19ValidateKeepsAsyncErrors(t *testing.T) {
	taken := func(_ context.Context, v string) string {
		if v == "bob" {
			return "taken"
		}
		return ""
	}
	tests := []struct {
		name       string
		input      string
		wantValid  bool
		wantErr    string
		waitResult bool
	}{
		{name: "async error survives Validate", input: "bob", wantValid: false, wantErr: "taken", waitResult: true},
		{name: "async pass allows Validate", input: "alice", wantValid: true, wantErr: "", waitResult: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			form := bugfixIssue19AccountForm(taken)
			form.SetField("name", tc.input)
			waitUntil(t, 2*time.Second, func() bool {
				return !form.IsValidating(rx.Untracked(), "name")
			}, "async check to finish")
			if got := form.Validate(); got != tc.wantValid {
				t.Fatalf("Validate: got %v, want %v", got, tc.wantValid)
			}
			if got := form.FieldError(rx.Untracked(), "name"); got != tc.wantErr {
				t.Fatalf("FieldError: got %q, want %q", got, tc.wantErr)
			}
		})
	}
}

func TestBugfixIssue19ValidateWhileAsyncPendingReturnsFalse(t *testing.T) {
	release := make(chan struct{})
	form := bugfixIssue19AccountForm(func(_ context.Context, _ string) string {
		<-release
		return ""
	})
	form.SetField("name", "alice")
	if got := form.Validate(); got {
		t.Fatal("Validate while async check pending: got true, want false")
	}
	close(release)
	waitUntil(t, 2*time.Second, func() bool {
		return !form.IsValidating(rx.Untracked(), "name")
	}, "pending async check to finish")
	if got := form.Validate(); !got {
		t.Fatalf("Validate after async check passed: got %v, want true", got)
	}
}

func TestBugfixIssue19SyncErrorStillReportedOverAsync(t *testing.T) {
	form := bugfixIssue19AccountForm(func(_ context.Context, _ string) string { return "" })
	form.SetField("name", "")
	waitUntil(t, 2*time.Second, func() bool {
		return !form.IsValidating(rx.Untracked(), "name")
	}, "async check to finish")
	if got := form.Validate(); got {
		t.Fatal("Validate with empty required name: got true, want false")
	}
	if got := form.FieldError(rx.Untracked(), "name"); got != "name required" {
		t.Fatalf("FieldError: got %q, want %q", got, "name required")
	}
}
