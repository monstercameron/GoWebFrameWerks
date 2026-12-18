---
name: Feature request
about: Propose a new capability, package improvement, or post-1.0 roadmap item
title: "[feat]: "
labels: enhancement
assignees: ""
---

## Problem Statement

Describe the concrete user or developer problem you are trying to solve.

## Proposed Design

Describe the proposed API, package placement, or behavior. Please note whether this affects Tier-1 Frozen Core (`rx`, `h`, `css`, `router`, `app`) or Tier-2 Provisional packages (see [docs/v1-scope.md](../../docs/v1-scope.md) and [COMPATIBILITY.md](../../COMPATIBILITY.md)).

## Architectural Checklist

- [ ] Compatible with zero external dependencies in root `go.mod`
- [ ] Preserves zero `reflect`/`fmt`/`regexp`/`net/http` in `js/wasm` core packages
- [ ] Compatible with Strict CSP (`0` inline scripts/styles, `0` `eval`)
- [ ] Backwards-compatible within `v1.x` (additive only for Tier-1 Frozen Core)

## Alternatives Considered

Describe workarounds or alternative designs you considered and why they fall short.
