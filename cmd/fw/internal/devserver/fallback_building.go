package devserver

import (
	"fmt"
	"html"
)

// buildingReloadSeconds is how often the building page asks the browser to load
// it again. It is a plain meta refresh, not a script, so the page works under a
// strict CSP and keeps working when the build finishes before any event could
// reach it. A failed build reloads more slowly: it waits for a fix to be saved.
const (
	buildingReloadSeconds = 1
	failedReloadSeconds   = 3
)

// devClientScript loads the dev client in the pages fw dev writes itself.
const devClientScript = `  <script src="/_fw/dev/client.js" defer></script>` + "\n"

// buildDevStatusHTML is the page the dev fallback serves while the first build
// is running or after it failed. It names no wasm, loader or other build asset,
// since none exist yet. It loads the dev client, which connects the page to fw
// dev and shows build errors, and it asks the browser to reload until the app is up.
func buildDevStatusHTML(state, message string) []byte {
	var title, body string
	refresh := buildingReloadSeconds
	switch state {
	case "error":
		title = "Build failed"
		body = `<p>fw dev could not build or start the app. Fix the error and save the file; this page loads the app once the build succeeds.</p>` +
			`<pre>` + html.EscapeString(message) + `</pre>`
		refresh = failedReloadSeconds
	case "ready":
		title = "No app server"
		body = `<p>fw dev finished the build but no app server is running. Check the terminal running fw dev.</p>`
		refresh = 0
	default:
		title = "Building"
		body = `<p>fw dev is building the app. This page loads it as soon as the build is ready.</p>`
	}
	meta := ""
	if refresh > 0 {
		meta = fmt.Sprintf(`  <meta http-equiv="refresh" content="%d">`+"\n", refresh)
	}
	return []byte(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <link rel="icon" href="data:,">
  <title>` + html.EscapeString(title) + ` | GoWebFrameWerks Dev</title>
` + meta + `</head>
<body>
  <main>
  <h1>` + html.EscapeString(title) + `</h1>
  ` + body + `
  </main>
` + devClientScript + `</body>
</html>
`)
}
