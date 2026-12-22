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
	siteVersion = "1.21"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.21"
)

const releaseSummary = "Passkeys can unlock data encrypted on the device, virtual lists measure rows whose height is only known once drawn, and applications can print, shrink photos, preview files they hold as bytes and open an address from a notification, all without syscall/js. Tests can mount an application without server HTML, and fw dev reports every failed build. Test names now match the browser's, so read the migration notes before upgrading. Application code still builds unchanged."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Passkeys|auth.PasskeyPRF asks a passkey for a secret that unlocks data encrypted on the device. The results stay out of JSON and logs.
Long lists|virtual.Options.Measure lays out rows whose height is only known once drawn, and StickToEnd follows the end of a chat or a log.
Printing|device.Print opens the print window once pending renders are on the page. PrintWithOptions names the saved PDF.
Photos and files|File.Shrink makes a photo smaller before its bytes enter Wasm memory. device.PreviewBytes and device.OpenBlob show pictures and PDFs the application holds as bytes.
Notifications|device.NotificationOptions.URL is the address a press opens, also through the service worker and after the page has been closed.
Failed refetches|rx.WithKeepOnError keeps the last value next to the error. rpc.WithKeepDataOnError does the same for rpc.UseQuery.
Routing|A guard redirect on the first load shows the target in the address bar. rc.Location and rc.Path are tracked while a page is built.
Testing|testkit Env.MountApp starts an application the way a browser does, without server HTML. Role and label names leave out hidden text.
Development|fw dev prints every failed build and rebuilds when a file named only by go:embed appears. The dev overlay has Signals, Tree and Why tabs.
Moving an application|Update the module to v1.21.0, then run fw update --to v1.21.0 --dry-run. Remove hidden decoration from the names in your tests.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1210", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
