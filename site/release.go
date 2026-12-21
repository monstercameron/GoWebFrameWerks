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
	siteVersion = "1.19"
	// siteReleaseNotesFor names the release line that releaseSummary and
	// releaseChanges were written for.
	siteReleaseNotesFor = "1.19"
)

const releaseSummary = "A coding agent can now debug and test an app through fw dev and fw mcp: it opens its own headless browser, reads the console and network, sends trusted input, traces styles and performance, and steps through Go with Delve. rpc cache invalidation now reaches other tabs. The app can also state its build version once for gRPC-WebSocket, serve a data-free shell when SSR is overloaded, and use the client address a trusted proxy reported in CSRF, WebSocket origin and rate checks. Application code builds unchanged."

// Each row pairs a task with its command or migration step.
const releaseChanges = `Managed browsers|fw dev --browser or fw browser open starts a headless Chrome or Edge. Agents use fw_browser_open, so nobody has to keep a tab open.
Seeing the page|fw_console, fw_network, fw_wait_for and fw_screenshot read the session. fw_snapshot returns Chrome's accessibility tree, and fw_a11y_audit checks it.
Input and conditions|fw_drive sends trusted input. fw_emulate and fw_matrix change theme, width, locale and motion. fw_net_fault and fw_offline break the network.
Finding the cause|fw_component_tree names components, fw_styles traces a style to its Go line, and fw_trace, fw_cpu_profile and fw_metrics measure speed.
Pause points|devtools.Break and devtools.Probe record state in a live page. They compile to nothing without the fwdev build tag.
Step debugging|fw debug test and fw debug replay run Delve on a test or a recorded bug report.
Cross-tab cache|An rpc invalidation in one tab now refetches in the others. Before, every tab used the same source ID and ignored it.
Build retirement|grpcws.WithBuildVersionSource(app) reads the build versions given to app.WithBuildVersion, so they are stated once.
Overloaded SSR|app.WithSSRShellFallback() answers a rejected GET with the client-render shell, no data and Cache-Control: no-store, instead of a 503.
Behind a proxy|app.WithResolvedPeer(), rpc.WithResolvedPeer() and grpcws.WithResolvedPeer() use the client address and host that app.ResolvePeer validated. Requests from untrusted peers are judged as before.
Range sliders|css.RangeProgressGecko styles Firefox's filled track; the range helpers are checked in Chromium, Firefox and WebKit.
Moving an app|Update the module version and rebuild. Scripts that read signals through fw mcp now receive redacted values.
Not yet|There is no matrix test lane, breaks do not cover workers, Delve does not run on windows/arm64, and a force-killed fw leaves the server running on macOS.`

func releaseSection(ctx context.Context) h.Node {
	return specSection(ctx, "What changed in "+siteReleaseNotesFor, releaseSummary,
		ruledTable(ctx, "What changed in "+siteReleaseNotesFor, true, []widgets.Column[[]string]{
			col("topic", "Topic", 0, widgets.Column[[]string]{RowHeader: true}),
			col("now", "In "+siteReleaseNotesFor, 1, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(releaseChanges)),
		linkRow(ctx,
			extLink(ctx, repoURL+"/blob/main/docs/api-naming.md", "Naming rules"),
			extLink(ctx, repoURL+"/blob/main/docs/07-cli-mcp-testing-security.md#migrating-to-v1190", "Migration guide"),
			extLink(ctx, repoURL+"/blob/main/CHANGELOG.md", "Changelog")),
	)
}
