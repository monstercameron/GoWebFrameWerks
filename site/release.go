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
	siteVersion = "1.18"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.18"
)

const releaseSummary = "gRPC-WebSocket works over HTTP/2 Extended CONNECT for browser and native clients; SSR loaders can use the context returned by admission; and fw can scaffold a feed application. These additions are opt-in, and existing applications can keep their current transport and admission implementations."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Extended CONNECT|grpcws.Server and UpstreamProxy accept RFC 8441 HTTP/2 CONNECT with :protocol=websocket when the host enables HTTP2Config.EnableConnectProtocol. grpcws.WithExtendedConnect(true) lets a native client dial the same transport; each proxy hop must enable it.
SSR admission|An admission implementation may add AcquireContext(ctx, pattern) to return the context loaders and rendering use. Existing Acquire implementations still work; WithSSRDeadline and WithSSRObserver continue to bound and report the full render.
Feed scaffold|Run fw new --template=feed to create a feed app using the framework and optional Wire integration. The scaffold pins the released framework version and includes its integration guide.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1180", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
