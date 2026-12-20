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
	siteVersion = "1.10"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.10"
)

const releaseSummary = "A compatible release: nothing was removed or renamed, so an application built on 1.9 builds unchanged. Typed number fields bind without adapters, h gains long press, pointer capture, text selection and html and body attributes, fw dev can preview on your phone, and fw update reads types. Read the migration notes for the three behaviour changes."

// What changed in this release line: topic | what to write now.
const releaseChanges = `Forms|h.SubmitButton, h.FieldGroup, h.DataValue, and h.BindIntField / h.BindFloatField bind a typed validate number field with no adapter. Clearing a bound number box now sets 0.
Input|h.LongPress, h.ThrottleLeadingOnly, h.SkipEditable for shortcuts, Event.Open on toggle, and pointer capture and text selection on h.ElRef.
Document|h.HTMLAttr and h.BodyAttr (and their Bind forms) set a theme or color-scheme on html and body from SSR through hydration. h.BindEmptyAttr keeps an attribute present but empty.
CSS|Typed media queries (css.MediaWidthAtLeast, css.MediaAnd), logical insets, Animation, OutlineOffset, CustomProp and per-engine range-input selectors.
fw dev and export|fw dev --preview serves your pages on a LAN address with no dev endpoints. A public folder is copied by fw export and served with app.WithPublicFiles.
fw update and vet|fw update resolves types, so it only rewrites framework calls and reverts any edit that would not compile. //fw:ignore RULE reason silences one vet finding.
testkit|AssertNoLeaks catches owners left on env.Ctx(); give such work its own rx.NewRootContext scope. SelectFiles, EventData and selection helpers drive more of the DOM.
Moving an app|Update the module version and rebuild. Check number inputs that relied on keeping the old value when cleared, and tests that leave work on env.Ctx().`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1100", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
