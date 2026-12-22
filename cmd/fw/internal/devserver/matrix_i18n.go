package devserver

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// untranslatedPrefix starts the dev-build warning that i18n writes when T shows
// a key the locale has no message for. The dev server's Warn sink adds "fw: ".
const untranslatedPrefix = "fw: i18n: untranslated key "

// untranslatedFindings reports, once each, the keys a cell's page showed without
// a message in its locale. The text check reads them from the console telemetry,
// so the message names the locale the page was running in.
func untranslatedFindings(entries []telemetry.ConsoleEntry) []mcpserver.MatrixFinding {
	var out []mcpserver.MatrixFinding
	seen := map[string]bool{}
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Text, untranslatedPrefix)
		if !ok || seen[rest] {
			continue
		}
		seen[rest] = true
		out = append(out, mcpserver.MatrixFinding{Check: "text", Message: "untranslated i18n key " + rest})
	}
	return out
}

// withoutUntranslated drops the untranslated-key warnings, which the text check
// reports, so the console check does not report them twice.
func withoutUntranslated(entries []telemetry.ConsoleEntry) []telemetry.ConsoleEntry {
	out := entries[:0:0]
	for _, e := range entries {
		if !strings.HasPrefix(e.Text, untranslatedPrefix) {
			out = append(out, e)
		}
	}
	return out
}
