package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"

	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// The site documents one MAJOR.MINOR release line. `go run ./scripts/ci
// release-check` fails when either constant differs from VERSION, so a MAJOR
// or MINOR bump cannot land until this file, the static boot files and the
// pages that describe the API have been brought up to date (AGENTS.md, section
// 6). PATCH releases leave both constants alone.
const (
	// siteVersion is the release line shown in the header, the footer and the
	// build hash.
	siteVersion = "1.7"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.7"
)

const releaseSummary = "A compatible release: nothing was removed or renamed, so an application built on 1.6 builds unchanged. It adds checked CSS declarations, a timer that gives the browser a turn, and a restaurant demo that saves only what changed."

// What changed in this release line: topic | what to write now.
const releaseChanges = `css.Decls|One call turns a "prop: value; ..." list into a single checked rule. An unknown property or an unsafe value panics at init with FW-CSS-BAD-DECL or FW-SEC-RAW-CSS-ESCAPE.
rx.Every|The period now starts when the callback returns, so chunked work leaves the browser a turn between chunks. The restaurant History view no longer freezes: its longest stall fell from 1.3 s to 40 ms.
Restaurant demo|Only changed rows are rebuilt, and a save writes about 8 KB instead of 62 KB. A full store now shows a message. The demo is moving onto the GoWebFrameWidgets library, which also builds this site.
Scale demo|The /scale/ demo shows a loading state and its first results as soon as it opens.
Guide|docs/19-domain-first-apps.md covers structuring an application around its domain before its screens.
Moving an app|No changes are needed. Update the module version and rebuild; the 1.6 naming rules still apply.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v160", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
