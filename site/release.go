package main

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
)

// The site documents one MAJOR.MINOR release line. `go run ./scripts/ci
// release-check` fails when either constant differs from VERSION, so a MAJOR
// or MINOR bump cannot land until this file, the static boot files and the
// pages that describe the API have been brought up to date (AGENTS.md, section
// 6). PATCH releases leave both constants alone.
const (
	// siteVersion is the release line shown in the header, the footer and the
	// build hash.
	siteVersion = "1.6"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.6"
)

const releaseSummary = "Every public package now follows one naming scheme. This is a breaking release: the old names were removed, not deprecated."

// What changed in this release line: topic | what to write now.
const releaseChanges = `Tracked reads|A value that changes is read as x.Name(t) and its writable signal is x.NameSignal(). Peek never takes a track.
Booleans|A tracked read that returns a bool starts with Is, Has or Can: sel.IsSelected(t, k), hist.CanUndo(t).
One reactive type|A function that is not a constructor returns rx.Getter, so a method value goes straight into a binding: h.Text(f.Error).
Moving an app|Run fw update, then fix what the compiler still reports. The naming rules list every renamed symbol.`

func releaseSection() h.Node {
	var rows []h.Item
	for _, ln := range splitLines(releaseChanges) {
		f := splitBar(ln)
		rows = append(rows, h.Tr(stackRow, h.Th(rowHeadCell, h.Attr("scope", "row"), h.T(f[0])), el("td", softCell, f[1])))
	}
	return specSection("What changed in "+siteReleaseNotesFor, releaseSummary,
		stackTable([]string{"Topic", "In " + siteReleaseNotesFor}, rows...),
		h.Div(linkRowStyle,
			extLink(repoURL+"/blob/main/docs/api-naming.md", "Naming rules and renamed symbols"),
			extLink(repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v160", "Migration guide"),
			extLink(repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
