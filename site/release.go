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
	siteVersion = "1.27"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.27"
)

const releaseSummary = "Adds css.DeclsFallback to preserve distinct repeated fallback declarations in source order, adds 25 typed CSS helpers in css/props.go for logical layout, tables, text decoration, flex, and overflow, and updates FW-SEC-UNSAFE-ATTR to name style alongside on* and srcdoc. No exported symbol was removed or changed."

// Each row pairs a task with its command or migration step.
const releaseChanges = `CSS fallbacks|css.DeclsFallback keeps distinct repeated declarations (e.g. min-height: 100vh; min-height: 100dvh) in source order while css.Decls keeps its last-wins contract.
Typed CSS helpers|css/props.go adds logical sizing/padding/borders, table, text-decoration, flex, align-items, and overflow-x/y helpers.
Unsafe-attr message|FW-SEC-UNSAFE-ATTR names style alongside on* and srcdoc and points to css.Style, css.CustomProp, and data-* attributes.
Moving an application|Update the module to v1.27.0, then run fw update --to v1.27.0 --dry-run.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1270", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
