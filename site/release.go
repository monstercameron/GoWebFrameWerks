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
	siteVersion = "1.12"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.12"
)

const releaseSummary = "A compatible release: nothing was removed or renamed, so an application built on 1.11 builds unchanged, and every addition is opt-in. Servers can bind one shared RPC contract to their own handlers, turn away forms, uploads and streams before reading a body or committing a 200, retire an old client build over an open gRPC socket, and replay operations transactionally. Fragments render without a document, and an ElRef can scroll its own container."

// What changed in this release line: topic | what to write now.
const releaseChanges = `RPC servers|rpc.NewBinding binds a shared contract to one server's handlers, middleware and forms, and Activate publishes them at once. Two servers can share one set of declarations.
Admission|rpc.WithFormAdmission and rpc.WithUploadAdmission reject before the body is read; rpc.WithStreamAdmission rejects an SSE stream with a real status before the 200.
Delivery checks|rpc.WithStreamDeliveryCheck and grpcws.WithDeliveryCheck ask before each queued message, so one call can be ended while others continue.
gRPC builds|grpcws.WithBuildPolicy ends a retired client build's calls on an open socket with a reload-required status; the page prompts once per build.
Replay|rpc.ReplayStore claims an operation in a transaction and replays its stored result only to the same subject and grant. rpc/replaytest checks a database provider.
Server and rendering|app.ResolvePeer resolves the client address, host and scheme from trusted proxies only; app.RenderFragment renders a node without a document or hydration state.
UI|h.ElRef reads and sets its own scroll position; a11y.ContextMenuOptions takes a TriggerID.
Moving an app|Update the module version and rebuild. Nothing else changes unless you opt in.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1120", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
