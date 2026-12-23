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
	siteVersion = "1.24"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.24"
)

const releaseSummary = "Shared router layouts stay mounted across sibling and nested navigations, keyed list moves preserve keyboard focus, fw dev allows browser-injected css styles in CSR mode without an app CSP header, and a11y overlays accept per-side viewport insets. No exported symbol was removed or changed."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Persistent layouts|mux.Layout keeps shared outer layouts, their DOM nodes, reactive owners, and head tags mounted across sibling and nested navigations. Only the diverging inner layout or leaf page swaps, using <!--$o--> outlet markers that leave existing SSR scope numbers intact.
Keyed list focus|Moving connected rows in h.ForSlice and h.For uses parent.moveBefore(node, before) when available and falls back to restoring document.activeElement with { preventScroll: true }. testkit simulates focus drop on raw moves and preserves focus on keyed list moves.
CSR dev CSP|When features.ssrMode is "csr" and the app server sends no Content-Security-Policy header, fw dev sets style-src 'self' 'unsafe-inline' so css styles apply. App-provided policies and SSR modes stay strict.
Overlay insets|a11y.PositionOptions.Inset adds per-side EdgeInset clearances on top of Padding for flip and shift calculations (for example, keeping menus above a fixed bottom bar).
Moving an application|Update the module to v1.24.0, then run fw update --to v1.24.0 --dry-run. Shared layouts are no longer disposed on sibling navigation.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1240", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
