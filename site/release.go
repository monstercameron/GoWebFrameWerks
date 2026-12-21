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
	siteVersion = "1.17"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.17"
)

const releaseSummary = "Overlays stay on their anchors under sticky headers, zoom, right-to-left text and modal dialogs; cancelled rpc streams stop calling back at once; SSR admission counts queue time in the loaders' deadline and reports its timing; and gRPC-WebSocket servers can close a revoked session's socket, retire old builds and pass grpc-go interop tests. Nothing to change when upgrading: every addition is opt-in."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Overlay placement|a11y.PositionOptions gains Logical for right-to-left text and ZIndex for sticky headers. Mark a portal root with a11y.OverlayRootAttr so a modal dialog keeps it usable. CSS zoom is handled for you.
Pointer capture|h.ElRef releases every pointer it captured when its element unmounts.
Streams|Cancelling an rpc stream stops its callbacks at once, and OnDone runs after the last one. ResumeFromCursor drops repeated event IDs on js/wasm too.
SSR admission|app.WithSSRDeadline counts admission queue time in the loaders' deadline. app.WithSSRObserver reports queue, loader and first-byte times per route.
gRPC-WebSocket|grpcws.WithCloseOnDeliveryDenial closes the socket of a revoked session. WithServerBuildVersion retires old builds from the values given to app.WithBuildVersion.
Rate limits|KeyFunc: app.ResolvedPeerKeyFunc() keys the HTTP rate limiter by the client address that app.ResolvePeer trusted.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1170", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
