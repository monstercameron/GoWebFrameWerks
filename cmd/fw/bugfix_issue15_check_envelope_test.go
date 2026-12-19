package main

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

// TestBugfixIssue15CheckEnvelopeKeepsDevBuildErr covers #15 item 13: the
// development build failure must appear in the `fw check` JSON diagnostics.
func TestBugfixIssue15CheckEnvelopeKeepsDevBuildErr(t *testing.T) {
	rep := tools.CheckResult{
		DevBuildErr: []diag.Diagnostic{{Code: "FW-BUILD-TYPE", Message: "dev build failed"}},
	}
	got := checkEnvelopeDiagnostics(rep)
	if len(got) != 1 || got[0].Code != "FW-BUILD-TYPE" {
		t.Fatalf("checkEnvelopeDiagnostics got %+v, want the dev build diagnostic", got)
	}
}
