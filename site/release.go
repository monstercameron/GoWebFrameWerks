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
	siteVersion = "1.16"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.16"
)

const releaseSummary = "Applications can preview a dropped or pasted image safely, read what a keystroke or IME composition is about to insert, copy to the clipboard from portable code, and give a routed gRPC-WebSocket proxy delivery checks and budgets. Nothing to change when upgrading: every addition is opt-in."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Image previews|file.PreviewURL(ctx) with h.ImagePreview shows a dropped, pasted or chosen file. Add app.WithImagePreviews() so the strict CSP allows blob: images.
Typing and IME|h.Event.InputData() and InputType() read beforeinput and input events; IsComposing() marks an IME composition.
Clipboard|device.ClipboardWriteTextAsync copies text and reports a denied or missing clipboard to its callback.
gRPC-WebSocket proxy|grpcws.WithProxyServerOptions passes WithDeliveryCheck, WithBuildPolicy, WithQueueBudget and limits to NewRoutedUpstreamProxy.
Restaurant and demo 15|Both now show real photo previews in place of a colour mosaic.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1160", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
