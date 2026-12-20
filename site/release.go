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
	siteVersion = "1.14"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.14"
)

const releaseSummary = "A compatible release: nothing was removed or renamed, so an application built on 1.13 builds unchanged. Elements can replay an effect without remounting, presence transitions get their own exit timing, a list can turn off FLIP movement, and the slide and scale presets keep an overlay's placement. Menubars skip disabled triggers and take stable IDs, events carry typed files, and fw warns when it is older than the project's framework. Read the migration notes for the five behaviour changes."

// What changed in this release line: topic | what to write now.
const releaseChanges = `Replaying effects|anim.Replay(trigger, effect) plays an effect on a mounted element each time the trigger changes, keeping its value, caret and focus.
Exit timing|anim.WithExitDuration and anim.WithExitEasing give the exit its own timing; IfInOut keeps each direction's.
Overlay motion|anim.Slide and anim.Scale animate translate and scale, so a popup placed with a11y.PositionOverlay keeps its position; a finished entrance is released.
FLIP lists|anim.FLIPOpts{DisableMove: true} keeps enter and exit transitions with no movement of surviving rows.
Menubars|MenubarOptions.Disabled and DisabledFn keep the tab stop on an enabled trigger; MenubarOptions.ID and ToolbarOptions.ID set the container ID.
Files|h.Event.Files reads the files of a drop, paste or file input; device.FilesFromDropWith caps their number and size.
Moving an app|Update the module version and rebuild. fw export now refuses to overwrite a public file, and IfInOut exits use the exit effect's timing.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1140", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
