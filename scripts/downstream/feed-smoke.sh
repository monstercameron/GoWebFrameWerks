#!/usr/bin/env bash
# Native smoke test for a generated `fw new --template=feed` app.
#
# Usage: feed-smoke.sh BASE_URL TOKEN
#
# Checks health, the unauthenticated gate, session exchange, server-rendered
# HTML, and the typed RPC read and write procedures. It exits non-zero on the
# first mismatch and prints one line per check.
set -euo pipefail

if [ "$#" -ne 2 ]; then
	echo "usage: feed-smoke.sh BASE_URL TOKEN" >&2
	exit 2
fi
BASE="$1"
TOKEN="$2"
JAR="$(mktemp)"
trap 'rm -f "$JAR"' EXIT

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

status() {
	curl -s -o /dev/null -w '%{http_code}' "$@"
}

code="$(status "$BASE/healthz")"
[ "$code" = 200 ] || fail "healthz returned $code"
echo "ok healthz 200"

code="$(status "$BASE/")"
[ "$code" = 401 ] || fail "unauthenticated index returned $code, want 401"
echo "ok unauthenticated index 401"

code="$(status -c "$JAR" -X POST --data-urlencode "token=$TOKEN" "$BASE/_feed/session")"
[ "$code" = 204 ] || fail "session exchange returned $code, want 204"
echo "ok session 204"

html="$(curl -s -b "$JAR" -w '\n%{http_code}' "$BASE/")"
code="${html##*$'\n'}"
html="${html%$'\n'*}"
[ "$code" = 200 ] || fail "authenticated index returned $code, want 200"
case "$html" in
*"Shared feed"*"Welcome to the shared feed."*) ;;
*) fail "server-rendered HTML lacks the seeded feed post" ;;
esac
echo "ok server-rendered index contains the seeded post"

rpc() {
	curl -s -b "$JAR" -X POST -H 'Content-Type: application/json' --data "$2" -w '\n%{http_code}' "$BASE/_fw/rpc/$1"
}

reply="$(rpc feed.list '{}')"
code="${reply##*$'\n'}"
[ "$code" = 200 ] || fail "feed.list returned $code"
case "${reply%$'\n'*}" in
*"Welcome to the shared feed."*) ;;
*) fail "feed.list lacks the seeded post" ;;
esac
echo "ok rpc feed.list"

reply="$(rpc feed.publish '{"body":"downstream smoke post"}')"
code="${reply##*$'\n'}"
[ "$code" = 200 ] || fail "feed.publish returned $code"
case "${reply%$'\n'*}" in
*"downstream smoke post"*) ;;
*) fail "feed.publish did not echo the post" ;;
esac
echo "ok rpc feed.publish"

reply="$(rpc feed.list '{}')"
code="${reply##*$'\n'}"
[ "$code" = 200 ] || fail "feed.list after publish returned $code"
case "${reply%$'\n'*}" in
*"downstream smoke post"*) ;;
*) fail "feed.list after publish lacks the new post" ;;
esac
echo "ok rpc feed.list after publish"
