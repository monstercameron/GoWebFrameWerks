package devserver

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// matrixComponentShots crops each named component out of the page of one cell
// and writes it under dir. A component the page lacks is a finding of the
// components check, not a failed cell.
func (h *AgentHub) matrixComponentShots(ctx context.Context, sid, dir, cellID string, names []string, cell *mcpserver.MatrixCell) error {
	for _, name := range names {
		detail, err := h.Component(ctx, sid, mcpserver.ComponentRef{Name: name})
		if err != nil {
			cell.Findings = append(cell.Findings, mcpserver.MatrixFinding{Check: "components",
				Message: "component " + name + " could not be read: " + err.Error()})
			continue
		}
		if detail.BoundingBox == nil {
			cell.Findings = append(cell.Findings, mcpserver.MatrixFinding{Check: "components",
				Message: "component " + name + " has no layout box on this page"})
			continue
		}
		data, err := h.ComponentScreenshot(ctx, sid, *detail.BoundingBox)
		if err != nil {
			return err
		}
		png, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return newBrowserError(codeEmulate, "the browser returned a damaged component screenshot", err)
		}
		file := cellID + "-" + safeFileName(name) + ".png"
		if err := os.WriteFile(filepath.Join(dir, file), png, 0o600); err != nil {
			return newBrowserError(codeEmulate, "write a component screenshot", err)
		}
		if cell.Components == nil {
			cell.Components = map[string]string{}
		}
		cell.Components[name] = file
	}
	return nil
}

// safeFileName keeps letters, digits, dashes and underscores of a component name.
func safeFileName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}
