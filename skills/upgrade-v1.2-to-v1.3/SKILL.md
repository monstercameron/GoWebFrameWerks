---
name: upgrade-v1.2-to-v1.3
description: Upgrade a GoWebFrameWerks v1.2 application to v1.3.0 safely using fw update, performance vetting, deprecated-pattern replacements, and verification checks.
version: "1.3.0"
---

# Upgrade GoWebFrameWerks v1.2 to v1.3.0

Use this skill when upgrading an existing GoWebFrameWerks v1.2.x project to v1.3.0 and modernizing older setup, undo-grouping, and JS-interop patterns.

## When to use

- Upgrading `go.mod` and CLI tooling from v1.2.x to v1.3.0.
- Auditing performance regressions with `fw vet --perf` after upgrading.
- Migrating `rx.CommandHistory.Batch` to `rx.CommandHistory.Group`, manual `app.WithSetup` + `rx.Provide` wiring to `app.WithProvideFactory`, or flat `app.Expose` calls to `app.ExposeNamespace`.
- Running release-readiness checks (`fw audit`, `fw doclint`, `fw check`).

## Step-by-step workflow

1. **Preview the upgrade plan** without modifying files:

   ```sh
   fw update --to v1.3.0 --dry-run
   ```

   Review the dependency updates, codemod suggestions, and config changes printed by the dry run. You can also query `fw_changelog` via MCP with `fromVersion: "1.2.0"` and `toVersion: "1.3.0"` (see [docs/api-changelog.json](../../docs/api-changelog.json) and [COMPATIBILITY.md](../../COMPATIBILITY.md)).

2. **Apply the upgrade**:

   ```sh
   fw update --to v1.3.0
   ```

   Keep your working tree clean beforehand so the diff is easy to inspect.

3. **Run performance and anti-pattern vetting**:

   ```sh
   fw vet --perf
   ```

   Fix any flagged full-copy reactive loops, blocking handlers, or unkeyed list rebuilds (see the `adopt-derived-list` skill and [docs/13-performance-and-scaling-playbook.md](../../docs/13-performance-and-scaling-playbook.md)).

4. **Adopt clearer v1.3 APIs** where older patterns exist (see before/after examples below):
   - Replace `rx.CommandHistory.Batch` with `rx.CommandHistory.Group` to avoid visual confusion with `rx.Batch(ctx, fn)`.
   - Replace manual `app.WithSetup` + `rx.Provide` closures with `app.WithProvideFactory`.
   - Replace flat `app.Expose` global names with `app.ExposeNamespace` to prevent window-global collisions.

5. **Run verification gates**:

   ```sh
   fw audit
   fw doclint
   fw check
   ```

   Confirm zero errors from `fw audit`, zero diagnostics from `fw doclint`, and green tests/checks from `fw check`.

## Before / after replacements

### 1. Group undo/redo transactions with `rx.CommandHistory.Group`

Before (easy to confuse with `rx.Batch(ctx, fn)`):

```go
package example

import "github.com/monstercameron/GoWebFrameWerks/rx"

func groupBefore(hist *rx.CommandHistory, applyMove func(), applyStyle func()) {
	hist.Batch("move-and-style", func() {
		applyMove()
		applyStyle()
	})
}
```

After (explicit v1.3 alias with identical composite undo/redo semantics):

```go
package example

import "github.com/monstercameron/GoWebFrameWerks/rx"

func groupAfter(hist *rx.CommandHistory, applyMove func(), applyStyle func()) {
	hist.Group("move-and-style", func() {
		applyMove()
		applyStyle()
	})
}
```

### 2. Provide owner-aware app state with `app.WithProvideFactory`

Before (manual `app.WithSetup` + `rx.Provide` boilerplate):

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type AppState struct {
	Filter *rx.Signal[string]
}

var appStateKey = rx.NewKey[*AppState]()

func optionBefore() app.Option {
	return app.WithSetup(func(ctx context.Context) context.Context {
		return rx.Provide(ctx, appStateKey, &AppState{
			Filter: rx.New(""),
		})
	})
}
```

After (single-call owner-aware factory executed on client mount and each SSR request):

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type AppState struct {
	Filter *rx.Signal[string]
}

var appStateKey = rx.NewKey[*AppState]()

func optionAfter() app.Option {
	return app.WithProvideFactory(appStateKey, func(ctx context.Context) *AppState {
		return &AppState{
			Filter: rx.New(""),
		}
	})
}
```

### 3. Namespace JS interop callbacks with `app.ExposeNamespace`

Before (flat global name on `window.__FW_EXPOSED__`):

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
)

func exposeBefore(ctx context.Context, onSync func()) func() {
	return app.Expose(ctx, "editorSync", func(args []any) any {
		onSync()
		return nil
	})
}
```

After (scoped under `window[namespace][name]` and mirrored to `window.__FW_EXPOSED__["editor.sync"]`, with automatic cleanup on `Owner` disposal or `ctx.Done()`):

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
)

func exposeAfter(ctx context.Context, onSync func()) func() {
	return app.ExposeNamespace(ctx, "editor", "sync", onSync)
}
```

## Verification commands

```sh
fw update --to v1.3.0 --dry-run
fw update --to v1.3.0
fw vet --perf
fw audit
fw doclint
```

## References

- [CHANGELOG.md](../../CHANGELOG.md)
- [COMPATIBILITY.md](../../COMPATIBILITY.md)
- [docs/api-changelog.json](../../docs/api-changelog.json)
- [docs/07-cli-mcp-testing-security.md](../../docs/07-cli-mcp-testing-security.md)
- [docs/13-performance-and-scaling-playbook.md](../../docs/13-performance-and-scaling-playbook.md)
