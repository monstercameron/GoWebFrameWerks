// Package feedproof is the end-to-end acceptance test of the feed integration
// (issue #97). The test generates the feed with fw new --template=feed, adds
// the files under testdata/app, and runs two server processes against one
// PostgreSQL database behind a reverse proxy, with a real Chromium.
//
// It needs FEEDPROOF_DSN (a PostgreSQL URL whose user may create databases)
// and Chromium (FEEDPROOF_CHROME, FW_CHROME or google-chrome on PATH), and it
// skips without them. FEEDPROOF_REQUIRE=1 turns a skip into a failure.
// FEEDPROOF_ARTIFACT names the redacted trace file to write.
package feedproof
