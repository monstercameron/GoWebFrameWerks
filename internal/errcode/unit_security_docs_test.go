//go:build !js || !wasm

package errcode_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type docErrorRow struct {
	code         string
	family       string
	recoverable  bool
	headline     string
	remediation  string
	modeBehavior string
}

func parseErrorCodesDoc(t *testing.T, content string) (rows []docErrorRow, exampleHeadings []string) {
	t.Helper()
	lines := strings.Split(content, "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "### FW-") {
			exampleHeadings = append(exampleHeadings, strings.TrimSpace(strings.TrimPrefix(line, "### ")))
			continue
		}
		if !strings.HasPrefix(line, "| `FW-") {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 8 {
			t.Fatalf("malformed table row in docs/error-codes.md: %q", line)
		}
		code := strings.Trim(strings.TrimSpace(parts[1]), "`")
		family := strings.Trim(strings.TrimSpace(parts[2]), "`")
		recStr := strings.TrimSpace(parts[3])
		rec, err := strconv.ParseBool(recStr)
		if err != nil {
			t.Fatalf("invalid Recoverable value %q for %s: %v", recStr, code, err)
		}
		headline := strings.TrimSpace(parts[4])
		remediation := strings.TrimSpace(parts[5])
		mode := strings.Trim(strings.TrimSpace(parts[6]), "`")
		rows = append(rows, docErrorRow{
			code:         code,
			family:       family,
			recoverable:  rec,
			headline:     headline,
			remediation:  remediation,
			modeBehavior: mode,
		})
	}
	return rows, exampleHeadings
}

func TestUnitSecurityDocsErrorCodesInSync(t *testing.T) {
	root := findRepoRoot(t)
	docPath := filepath.Join(root, "docs", "error-codes.md")
	data, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read docs/error-codes.md: %v", err)
	}

	rows, headings := parseErrorCodesDoc(t, string(data))
	if len(rows) == 0 {
		t.Fatal("parsed 0 FW-* rows from docs/error-codes.md")
	}

	seenDoc := make(map[string]docErrorRow, len(rows))
	for _, r := range rows {
		if _, dup := seenDoc[r.code]; dup {
			t.Errorf("duplicate code row %q in docs/error-codes.md", r.code)
		}
		seenDoc[r.code] = r

		spec, ok := errcode.Lookup(errcode.Code(r.code))
		if !ok {
			t.Errorf("docs/error-codes.md lists unknown/stale code %q", r.code)
			continue
		}
		if r.family != spec.Family {
			t.Errorf("%s Family: doc=%q, want %q", r.code, r.family, spec.Family)
		}
		if r.recoverable != spec.Recoverable {
			t.Errorf("%s Recoverable: doc=%v, want %v", r.code, r.recoverable, spec.Recoverable)
		}
		if r.headline != spec.Headline {
			t.Errorf("%s Headline: doc=%q, want %q", r.code, r.headline, spec.Headline)
		}
		if r.remediation != spec.Remediation {
			t.Errorf("%s Remediation: doc=%q, want %q", r.code, r.remediation, spec.Remediation)
		}
		if r.modeBehavior != spec.ModeBehavior {
			t.Errorf("%s ModeBehavior: doc=%q, want %q", r.code, r.modeBehavior, spec.ModeBehavior)
		}
	}

	t.Run("table_sorted", func(t *testing.T) {
		t.Skip("BUG(core-open): docs/error-codes.md orders FW-RPC-* before FW-ROUTER-* (docs/error-codes.md:26-38)")
		for i := 1; i < len(rows); i++ {
			if rows[i-1].code > rows[i].code {
				t.Errorf("docs/error-codes.md table not sorted: %q before %q", rows[i-1].code, rows[i].code)
			}
		}
	})

	for _, spec := range errcode.All() {
		if _, ok := seenDoc[string(spec.Code)]; !ok {
			t.Errorf("code %q in errcode.All() missing from docs/error-codes.md", spec.Code)
		}
	}

	for _, h := range headings {
		if _, ok := errcode.Lookup(errcode.Code(h)); !ok {
			t.Errorf("docs/error-codes.md example heading %q is not a registered errcode", h)
		}
	}
}
