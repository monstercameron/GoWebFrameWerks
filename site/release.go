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
	siteVersion = "1.8"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.8"
)

const releaseSummary = "A compatible release: nothing was removed or renamed, so an application built on 1.7 builds unchanged. It adds global CSS rules, active links, list keys of any comparable type and persisted locales, and fetches the Wasm module once in Firefox."

// What changed in this release line: topic | what to write now.
const releaseChanges = `css.Global|css.Global and css.GlobalMedia write typed rules for any selector, such as body, html or a print rule, into a cascade layer.
router.LinkWith|A link gets a class while it is current, and with MatchPrefix for every path below it.
h.For|Keys can be any comparable type, such as type UserID int or a struct. Rows keep their identity, and FW-FOR-UNSTRINGABLE-KEY is no longer raised.
i18n.WithLocalePersistence|SetLocale remembers the choice in a cookie or localStorage, and the server reads the cookie before Accept-Language.
anim.SpringSmooth|A critically damped spring that never overshoots, and WithReducedMotionPolicy to follow the OS setting, always or never.
Wasm loader|Firefox downloads the Wasm module once instead of twice: the loader checks the digest itself rather than passing integrity to fetch.
rpc streams|Server-sent event subscriptions honour retry:, back off after empty connections, give up after eight and reconnect with Last-Event-ID, so a procedure should resume from LastEventID.
Moving an app|No changes are needed. Update the module version and rebuild; the 1.6 naming rules still apply.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v160", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
