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
	siteVersion = "1.22"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.22"
)

const releaseSummary = "Markdown is drawn as elements, also while it streams in. A service worker switches versions without mixing their files, and an application can start offline at any address. A fixed bar can stay above the on-screen keyboard, and a focus trap can have several parts. Content that is drawn after the first mount now behaves like content that was there from the start. testkit fails a test with a selector it cannot evaluate, so read the migration notes before upgrading."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Markdown|markdown.Nodes gives elements instead of one block of HTML, in the browser and on the server. markdown.Live follows text that streams in and keeps the elements of finished blocks.
Offline apps|pwa.ServerConfig.Shell answers every navigation from the store of the running version. Files stores large files all or none and checks their SHA-256.
App updates|Registration.State(t) tells whether a new version is installing, waiting, active or failed. ApplyUpdate returns when the new version controls the page.
On-screen keyboard|observers.VisualViewport follows the visible part of the page. Its Covered says how far a fixed bar must move up.
Pictures|device.ResizeImage makes a picture held as bytes smaller and upright, and removes its metadata.
Dialogs|Also in a11y.DialogOptions and a11y.TrapPart add elements to a focus trap. Tab reaches the buttons of a toast over a dialog.
Drag and drop|DataTypes and HasFiles tell what is dragged before it is dropped. SetDropEffect sets what the pointer shows.
Later content|Entrances in swapped branches and new rows end visible, and shapes added to an h.Svg after the first mount are drawn.
Addresses|A link to ?open=7 stays on the current page, and WithMergeQuery keeps its filters. SetQuery keeps the scroll position. One navigation changes the path, its parameters and the whole query at once, so nothing is computed from half of a new address.
Testing|testkit supports all attribute operators, fails on a selector it cannot evaluate, and waits for drawings on other goroutines.
Moving an application|Update the module to v1.22.0, then run fw update --to v1.22.0 --dry-run. Call ApplyUpdate in app.Go, name the pages that must work offline, and write /?key=value for a query on the home page.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1220", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
