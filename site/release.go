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
	siteVersion = "1.9"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.9"
)

const releaseSummary = "A compatible release: nothing was removed or renamed, so an application built on 1.8 builds unchanged. Form submissions run off the event handler, fw dev no longer crashes on work started from a handler, and effect panics reach the nearest ErrorBoundary. Read the migration notes for the two behaviour changes."

// What changed in this release line: topic | what to write now.
const releaseChanges = `TypedForm.Submit|The submit function runs on its own goroutine, off the event handler, so it may await an RPC without app.Go. Submitting() stays true until it returns, and disposing the form cancels it. Tests wait with synctest.Wait().
fw dev|The blocking-handler check follows the context. Work started with app.Go, rx.Action, rx.Resource or an rpc query no longer panics with FW-APP-BLOCKING-HANDLER while another handler runs.
ErrorBoundary|A panic in an effect or a watcher reaches the nearest h.ErrorBoundary with its message instead of crashing the page.
a11y menus|MenuOptions.TriggerID names the trigger's id so your own h.ID no longer conflicts, and MenuItem.Radio renders role=menuitemradio for mutually exclusive choices.
rx|A NewEqual or NewMemoEqual comparator may read its own value, and Resource.Cancel returns to the last settled state instead of staying Pending.
fw vet|vet accepts every css/tw utility, including tabular-nums and per-side borders, and the build fails when the two disagree.
testkit|Submit runs the browser's constraint validation, and a radio click unchecks the rest of its group.
Moving an app|Update the module version and rebuild. Tests that call a TypedForm submit handler and check the result at once must now wait for it.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v190", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
