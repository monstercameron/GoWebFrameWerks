package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// TestSizeCLIPageSplitsCSSBySource runs `fw size --page` on a framework-rendered
// page and checks the JSON: the source rows add up to the served CSS, and a
// file row is listed for the external sheet.
func TestSizeCLIPageSplitsCSSBySource(t *testing.T) {
	page, err := filepath.Abs(filepath.Join("internal", "tools", "testdata", "cssources", "external"))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	var stdout, stderr bytes.Buffer
	code := runWithIO(context.Background(), []string{"--json", "size", "--page", page}, strings.NewReader(""), &stdout, &stderr)
	if code != exitOK && code != exitPolicyGate {
		t.Fatalf("exit %d; stderr %q", code, stderr.String())
	}
	var env struct {
		Data struct {
			CSS struct {
				Rows []struct {
					Source   string `json:"source"`
					RawBytes int64  `json:"rawBytes"`
				} `json:"rows"`
				Files []struct {
					Role string `json:"role"`
				} `json:"files"`
				TotalRawBytes int64 `json:"totalRawBytes"`
				Complete      bool  `json:"complete"`
			} `json:"css"`
		} `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout.String())
	}
	css := env.Data.CSS
	if !css.Complete || len(css.Rows) != 4 {
		t.Fatalf("css report: complete=%v rows=%d; stdout %s", css.Complete, len(css.Rows), stdout.String())
	}
	var sum int64
	for _, r := range css.Rows {
		sum += r.RawBytes
	}
	if sum != css.TotalRawBytes || css.TotalRawBytes == 0 {
		t.Fatalf("rows sum to %d, total %d", sum, css.TotalRawBytes)
	}
	if len(css.Files) != 2 || css.Files[1].Role != "external" {
		t.Fatalf("files = %+v, want inline then external", css.Files)
	}
}

// TestSizeCLIWithoutPageSaysWhatToPass checks that the table names the option
// and prints no CSS totals when no page is given.
func TestSizeCLIWithoutPageSaysWhatToPass(t *testing.T) {
	t.Chdir(t.TempDir())
	var stdout, stderr bytes.Buffer
	runWithIO(context.Background(), []string{"size"}, strings.NewReader(""), &stdout, &stderr)
	out := stdout.String() + stderr.String()
	if !strings.Contains(out, "--page") {
		t.Fatalf("output does not name --page:\n%s", out)
	}
	if strings.Contains(out, "CSS SOURCE") {
		t.Fatalf("CSS table printed without a page:\n%s", out)
	}
}
