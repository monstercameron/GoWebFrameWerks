---
name: Bug report
about: Report a reproducible bug in GoWebFrameWerks
title: "[bug]: "
labels: bug
assignees: ""
---

## Summary

A clear and concise description of what went wrong and what you expected to happen.

## Environment

- **GoWebFrameWerks Version:** (e.g. `v1.0.0` from `go.mod` / `VERSION`)
- **Go Version:** (output of `go version`)
- **Target:** (e.g. native SSR, `GOOS=js GOARCH=wasm`, `-tags fwdev`, `-tags production`, `--simd`)
- **OS & Architecture:** (e.g. `linux/amd64`, `windows/arm64`, `darwin/arm64`)
- **Browser & Version (if client/Wasm):** (e.g. Chromium 134, Firefox 136, Safari 18)

## Steps to Reproduce

1. ...
2. ...
3. ...

## Deterministic Session Replay (`.fwreplay.json`)

If this bug occurred in an interactive session or UI flow, attach a deterministic `.fwreplay.json` recording captured with `replay.NewRecorder` (see [replay/replay.go](../../replay/replay.go)) so maintainers can replay and generate a Go regression test directly:

```json
{
  "schemaVersion": 1,
  "events": []
}
```

## Error Output / Diagnostics

Paste any `FW-*` error code (see [docs/error-codes.md](../../docs/error-codes.md)), stack trace, `fw doctor --json` output, or browser console errors (including any `securitypolicyviolation` messages):

```text
Paste logs or error envelope here
```

## Minimal Reproducer

Link to a minimal Go snippet or `testkit` test reproducing the issue.
