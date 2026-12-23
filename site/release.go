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
	siteVersion = "1.23"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.23"
)

const releaseSummary = "A page that writes its state to the address while it is being built is built once. A page can send the visitor to another page during the first load. Tests can send a key from a text field. No exported symbol was removed or changed."

// Each row pairs a task with its command or migration step.
const releaseChanges = `State in the address|SetQuery in an rx.Effect of a page function changes the address once the page is on screen, and the page is built once. This holds on the first load and after a navigation, with router.Loaded too.
Testing keys|A key dispatched on an input, textarea, select or contenteditable element reports TargetEditable. A key sent to the document or window takes it from the focused element or from testkit.EventData, so a shortcut with h.SkipEditable can be tested.
Recorded sessions|fw_replay_to_test keeps the order of RPC responses that arrived late.
Moving an application|Update the module to v1.23.0, then run fw update --to v1.23.0 --dry-run. PeekQuery returns the old value until the page is on screen when SetQuery was called while it was being built.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1230", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
