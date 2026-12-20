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
	siteVersion = "1.15"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.15"
)

const releaseSummary = "The fw CLI can validate and start a Wire application, read protected status and run reviewed SQL migrations. Existing applications keep their build commands. Install the optional Wire adapter to use the new commands."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Setup|Set FW_WIRE_ADAPTER to the absolute path of a trusted fw-wire executable. The Go 1.25 CLI stays independent of Wire's Go 1.28 toolchain and SQL drivers.
Project checks|fw check --wire wire.json --json adds a redacted Wire report to the existing checks.
Application startup|fw serve --wire wire.json --app /opt/feed/bin/server sends the validated settings to your compiled server on stdin.
Operator status|fw status --url https://admin.example.org/status --app feed-a uses WIRE_STATUS_TOKEN to request a scoped snapshot.
SQL migrations|fw migrate plan migrations.json works offline. Only fw migrate apply migrations.json opens the database using WIRE_MIGRATION_DSN.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1150", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
