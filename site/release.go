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
	siteVersion = "1.20"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.20"
)

const releaseSummary = "Pages are smaller and safer by default: SSR documents and text files are gzip-compressed, SSR responses send security headers, and the Wasm download can wait until after first paint. New in this line are a per-path Content-Security-Policy, request reads during SSR, modal dialogs, iframe embeds, responsive images, Markdown content, password hashing and TOTP, and a managed-browser lane for fw test. Some defaults changed, so read the behaviour changes before upgrading. Application code still builds unchanged."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Compression|SSR documents and text files are gzip-compressed. app.WithoutCompression() turns it off behind a CDN that already compresses.
Wasm download|app.WithClientLoad chooses LoadEager (the default), LoadAfterPaint or LoadIdle. Under SSR the preload is low priority, and app.WithBootIndicator shows progress.
Security headers|Permissions-Policy, Cross-Origin-Resource-Policy, HSTS and Content-Language are sent by default. app.WithPermissionsPolicy, WithCrossOriginResourcePolicy, WithHSTS and WithContentLanguage change them.
Content-Security-Policy|app.CSP and app.CSPForPath add sources per app and per path. The defaults and the nonce stay in place.
Request during SSR|app.Cookie and app.Header read the visitor's request while a page renders. storage.CookieSignal is a reactive signal backed by one cookie.
Components|h.ModalDialog, h.IFrame, h.RawFragment, h.WithContext and responsive h.ImageFallback. fw build writes the image variants when fw.json has an images section.
Head and routing|head.Link, head.MetaMedia and head.PrePaint set icons, feeds and the theme before first paint. router.StickyQuery keeps query parameters across navigations.
Content and auth|content/markdown renders sanitized Markdown. auth.HashPassword uses Argon2id, and auth.VerifyTOTP checks one-time codes.
Static export|fw export --target static --ssr writes prerendered pages, and app.WithPrerendered serves them.
Testing|fw test --lane browser and perf run in managed browsers, and --lane matrix checks themes, widths and locales. fw replay run reports the first step that diverges.
Agents and dev builds|fw dev writes .fw/dev, so a release dist is kept. A DevTools extension panel, fw check version and binding checks, and fw --help on every command.
Moving an application|Update the module to v1.20.0, then run fw update --to v1.20.0 --dry-run. Check the behaviour changes in the migration notes: compression, headers, hydration snapshots and the test lanes.
Embeds|h.IFrame takes a title and an allow-list of origins. h.Elem still blocks iframe.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1200", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
