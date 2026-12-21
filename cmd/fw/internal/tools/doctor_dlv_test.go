package tools

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorReportsDlv(t *testing.T) {
	t.Setenv("FW_DLV", filepath.Join(t.TempDir(), "missing-dlv"))
	rep := RunDoctor(context.Background())
	for _, d := range rep.Dependencies {
		if d.Name != "dlv" {
			continue
		}
		if d.Found || d.Required {
			t.Errorf("dlv = %+v, want missing and optional", d)
		}
		if !strings.Contains(d.Note, "go install github.com/go-delve/delve/cmd/dlv@latest") {
			t.Errorf("note = %q, want the install command", d.Note)
		}
		return
	}
	t.Fatalf("doctor did not check dlv: %+v", rep.Dependencies)
}
