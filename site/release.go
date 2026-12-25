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
	siteVersion = "1.26"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.26"
)

const releaseSummary = "Adds rpc.SetClientCookie for client-readable SSR cookies, web/storage.DeleteCookieWithOptions for expiring cookies with matching attributes, outer Cache-Control preservation in app.Handler and prerendered responses, and atomic multi-param router.Context.SetQueries. No exported symbol was removed or changed."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Client-readable SSR cookies|rpc.SetClientCookie preserves HttpOnly: false for non-sensitive UI hint cookies while rpc.SetCookie continues to force HttpOnly: true.
DeleteCookie with options|web/storage.DeleteCookieWithOptions expires cookies with matching Path, Domain, Secure, and SameSite attributes.
Outer Cache-Control|app.Handler and prerendered responses default Cache-Control to no-cache only when none is set, preserving private, no-store from outer middleware.
Batch query updates|router.Context.SetQueries applies multiple query parameter updates and removals atomically in a single navigation.
Moving an application|Update the module to v1.26.0, then run fw update --to v1.26.0 --dry-run.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1260", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
