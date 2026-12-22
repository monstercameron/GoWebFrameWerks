package builder

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// FailureDiagnostics returns the diagnostics to show for a build that failed
// with err. A failure that no error diagnostic describes, such as a full disk
// or an output directory that cannot be made, gets one that carries err, so a
// failed build is never reported without its reason. With a nil err it returns
// diags as they are.
func FailureDiagnostics(diags []diag.Diagnostic, err error) []diag.Diagnostic {
	if err == nil {
		return diags
	}
	for _, d := range diags {
		if d.Severity == "error" && strings.TrimSpace(d.Message) != "" {
			return diags
		}
	}
	out := make([]diag.Diagnostic, 0, len(diags)+1)
	for _, d := range diags {
		if strings.TrimSpace(d.Message) != "" {
			out = append(out, d)
		}
	}
	return append(out, diag.Diagnostic{Code: "FW-BUILD-FAILED", Severity: "error", Message: err.Error()})
}
