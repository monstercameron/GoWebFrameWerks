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
	siteVersion = "1.25"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.25"
)

const releaseSummary = "RPC clients support portable base URLs and custom path prefixes across native and js/wasm builds, WithTrustedOrigins handles CORS preflights and headers, uploads run client interceptors, known Content-Length bodies read into a single buffer, and non-framework 401/404/429/503 responses map to dedicated FW-RPC-* codes. No exported symbol was removed or changed."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Portable base URLs|rpc.WithBaseURL, rpc.WithEndpoint, and rpc.WithClientEndpoint work on both native and js/wasm builds for queries, actions, streams, uploads, and batches.
Custom RPC prefixes|rpc.WithPathPrefix configures Registry.HTTPHandler and BatchHandler to serve any prefix instead of /_fw/rpc/; requests outside a custom prefix receive 404.
CORS for trusted origins|rpc.WithTrustedOrigins answers OPTIONS preflights with 204 No Content and emits Access-Control-* and Vary headers on HTTPHandler and BatchHandler, with AllowedCORSHeaders and ExposedCORSHeaders exported.
Upload interceptors|rpc.UploadProc and rpc.Upload run client interceptors such as AuthHeaderInterceptor on native and js/wasm (fetch and XMLHttpRequest) transports.
Single-buffer body reads|Server request bodies and native client responses allocate one buffer when Content-Length is known and within limits, while preserving http.MaxBytesError checks.
HTTP error codes|Non-framework 401, 404, 429, and 503 responses map to FW-RPC-UNAUTHORIZED, FW-RPC-NOT-FOUND, FW-RPC-RATE-LIMITED, and FW-RPC-UNAVAILABLE.
Moving an application|Update the module to v1.25.0, then run fw update --to v1.25.0 --dry-run.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1250", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
