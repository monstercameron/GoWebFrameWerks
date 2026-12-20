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
	siteVersion = "1.11"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.11"
)

const releaseSummary = "A compatible release: nothing was removed or renamed, so an application built on 1.10 builds unchanged. The gRPC tunnel gains typed method descriptors, per-method routing, byte budgets and a drain step; RPC procedures can be called in-process through their middleware; streams report one final outcome; health endpoints report readiness; FieldGroup takes number fields; and fw update keeps its correct edits. Read the migration notes for the four behaviour changes."

// What changed in this release line: topic | what to write now.
const releaseChanges = `Forms|h.FieldGroupOf and h.FieldErrorOf take any field, including h.BindIntField and h.BindFloatField fields, through h.FieldState. A corrected value clears its parse error at once.
Lists|rx.RowOf(item.Get) gives a list row the same View method signals and memos have.
RPC|rpc.Invoke calls a procedure in-process through its middleware. SubscribeWith with rpc.OnDone reports one final outcome per stream; rpc.SingleAttempt stops a reconnect. IdempotencyMiddleware now coalesces duplicate actions.
gRPC tunnel|grpcws.NewMethod binds a method once for server and client. NewRoutedUpstreamProxy routes methods to approved targets, NewQueueBudget bounds queued bytes, and Drain empties a server before shutdown. A missing grpc-status is now an error.
Server|app.WithReadinessChecks and app.WithDraining make the health endpoints report dependencies; app.WithSSRAdmission can turn away SSR work after guards and before loaders.
fw update and vet|fw update keeps every edit that does not add errors, type-checks _wasm.go files and rewrites the removed TitleAttrs-style accessors. fw vet finds nil tracks in files that do not import rx.
Moving an app|Update the module version and rebuild. Check upstreams that end without grpc-status and code that passes nil to a tracked read.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1110", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
