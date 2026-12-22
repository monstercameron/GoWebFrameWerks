package devserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// matrixA11yFindings runs fw_a11y_audit on the page of one cell and reports
// each fault as a finding of the a11y check. The caller holds mb.inputMu.
func matrixA11yFindings(ctx context.Context, mb *ManagedBrowser) ([]mcpserver.MatrixFinding, error) {
	audit, err := auditLocked(ctx, "", mb, mcpserver.A11yAuditRequest{})
	if err != nil {
		return nil, err
	}
	out := make([]mcpserver.MatrixFinding, 0, len(audit.Findings))
	for _, f := range audit.Findings {
		out = append(out, mcpserver.MatrixFinding{Check: "a11y", Message: f.Kind + ": " + f.Message, Details: []string{f.Element}})
	}
	return out, nil
}
