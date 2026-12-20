# Third-Party Component Ecosystem & Authoring Guide (`ECO-2`)

This guide defines the conventions, technical requirements, theming contracts, testing standards, and curated index format for publishing third-party **GoWebFrameWerks** component modules.

Following these conventions ensures every community package compiles cleanly to `GOOS=js GOARCH=wasm`, respects Strict Content Security Policy (`script-src 'self' 'wasm-unsafe-eval'`), themes seamlessly with `css` and `css/tw`, and passes `fw vet` and `testkit` verification out of the box.

---

## 1. Module & Package Naming Conventions

Publish each third-party component library as a standalone Go module with a clear, discoverable `gwfw-` prefix (or `/gwfw` subpath) so developers can identify GoWebFrameWerks ecosystem packages immediately:

```text
module github.com/<owner>/gwfw-<component-name>

go 1.25.0

require github.com/monstercameron/GoWebFrameWerks v1.x.x
```

### Recommended Layout

```text
gwfw-datepicker/
├── go.mod
├── go.sum
├── README.md
├── LICENSE
├── doc.go              # Package docs + usage snippet
├── datepicker.go       # Portable (native SSR + js/wasm) component & tokens
├── datepicker_wasm.go  # Optional //go:build js && wasm browser hooks
├── datepicker_native.go# Optional //go:build !js || !wasm SSR/native fallbacks
└── datepicker_test.go  # Headless testkit + Strict-CSP + AssertNoLeaks tests
```

### Naming & Versioning Rules

- **Go package name:** Short, lowercase, singular or domain noun (`datepicker`, `datatable`, `markdown`, `toastui`). Avoid generic collisions like `ui` or `components` as the exported package identifier unless scoped under a clear module path.
- **Module dependencies:** Require `github.com/monstercameron/GoWebFrameWerks` at the lowest compatible `v1.x` minor release and avoid pulling heavy third-party Go dependencies into the client-facing package.
- **Semantic Versioning:** Follow [SemVer 2.0.0](https://semver.org/) and Go module `/v2` rules for breaking API changes.
- **Build-tag parity:** Portable component code lives in untagged `*.go` files so SSR and `js/wasm` execute identical logic. Isolate `syscall/js` calls to `*_wasm.go` (`//go:build js && wasm`) paired with matching stubs/implementations in `*_native.go` (`//go:build !js || !wasm`).

---

## 2. Zero-`reflect` Wasm Purity & Strict-CSP Safety

GoWebFrameWerks client bundles stay small and deterministic by keeping heavy stdlib reflection and formatting packages out of `js/wasm` UI code. Third-party component packages **must** obey the same rules:

1. **Banned imports in portable & `*_wasm.go` files:**
   - Do **not** import `reflect`, `fmt`, `regexp`, `net/http`, `encoding/json/v2`, `html/template`, `log/slog`, or `database/sql`.
   - Use `strconv` for numeric formatting, `strings` / `unicode/utf8` for parsing, and generics + `rx.Lens[T, F]` for typed field access.
2. **Strict CSP by default:**
   - Never emit raw `style="..."`, `on*=`, or `srcdoc` attributes (`FW-SEC-UNSAFE-ATTR`).
   - Never inject inline `<script>` tags or `eval`. If wrapping an external JS widget, use `web/interop.Widget[P]` with an explicit `interop.ScriptPolicy` (same-origin or allowlisted `https://` origin + SRI `Integrity`).
   - Sanitize any external URLs with `h.Href` / `h.Src` / `sanitize.URL` and any trusted HTML fragments with `sanitize.HTML` + `h.RawHTML`.
3. **Zero global mutable signals:**
   - Never store `rx.New(...)` or `rx.NewMemo(...)` in package-level `var` declarations (`FW-VET-GLOBAL-SIGNAL`). Allocate state inside component constructors or request/app-scoped `rx.Provide` / `rx.Use` keys.
4. **Verify with `fw vet` and `js/wasm` compilation:**
   ```bash
   GOOS=js GOARCH=wasm go build ./...
   fw vet
   ```

---

## 3. Composable Signatures: Returning `h.Node` and `h.Item`

Design component APIs around GoWebFrameWerks's two core builder interfaces (`h.Node` for renderable elements/trees, `h.Item` for attributes, styles, event handlers, refs, and child items):

| Export Kind | Return Type | When to Use |
| --- | --- | --- |
| **Visual component** | `h.Node` | Renders concrete markup (`Card(ctx, opts, children...) h.Node`, `DatePicker(ctx, opts) h.Node`). |
| **Behavior / style mixin** | `h.Item` | Attaches attributes, styles, or event handlers onto any caller-owned element via `h.Group(...)` (e.g., `BadgeStyle(...) h.Item`, `TooltipStyle(...) h.Item`). |
| **Headless state controller** | `*Controller` | Manages ARIA state and exposes single-item `h.Item` methods (e.g. `Trigger() h.Item`, `Panel() h.Item`) following `a11y.Dialog` / `a11y.Menu`. |

### Props Contract Rules

Follow [15 — Component Patterns](15-component-patterns.md):
- **Static configuration:** plain Go values (`string`, `int`, `bool`) or an `Options` struct for values fixed at mount.
- **Reactive read-only inputs:** `rx.Getter[T]` (accepts `sig.Get`, `memo.Get`, `rx.Not(...)`, or derived closures).
- **Tracked + untracked reads:** `rx.Read[T]` when the component needs both `Get(t)` and `Peek()`.
- **Two-way controlled inputs:** `rx.Writable[T]` (satisfied by `*rx.Signal[T]`, `*rx.FieldSignal[T]`, `*rx.KeyedFieldSignal[T]`, `*rx.Store[T]`, and `*storage.StoredSignal[T]`) bound with `h.BindValue`, `h.BindChecked`, or `h.BindSelect`.
- **Caller overrides / slot items:** accept variadic `items ...h.Item` (or an `Attrs []h.Item` option) so consumers can attach `h.TestID(...)`, `tw.Class(...)`, or custom event listeners without wrapper `<div>`s.
- **Owner cleanup:** register timers, subscriptions, or JS teardown with `rx.OnCleanup(ctx, fn)` or `t.OnCleanup(fn)` so unmounting leaves zero leaks.

### Minimal Canonical Component Example

```go
package badge

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Tokens is the badge token set (see section 4 for the full package).
var Tokens = css.NewTokens("gwfw-badge", css.VarDecl{Name: "accent", Value: "#2563eb"})

type Options struct {
	Label rx.Getter[string]
	Tone  css.Token
	Items []h.Item
}

func Badge(ctx context.Context, opts Options) h.Node {
	_ = ctx
	tone := opts.Tone
	if tone.Name() == "" {
		tone = Tokens.Token("accent").WithFallback("#2563eb")
	}

	base := h.Group(
		tw.Class("inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"),
		css.Style(
			tone.Bg(),
			Tokens.Token("fg").WithFallback("#ffffff").Color(),
		),
	)

	args := make([]h.Item, 0, 2+len(opts.Items))
	args = append(args, base)
	if opts.Label != nil {
		args = append(args, h.Text(opts.Label))
	}
	args = append(args, opts.Items...)
	return h.Span(args...)
}
```

---

## 4. Theming & Styling with `css.NewTokens` and `css/tw`

Third-party components must remain **themeable under Strict CSP** (zero inline `style="..."`). Use `css.NewTokens` to namespace CSS custom properties and expose `css.GlobalRule` helpers that applications mount via `app.WithGlobalCSS(...)`:

```go
package badge

import "github.com/monstercameron/GoWebFrameWerks/css"

// Tokens defines namespaced custom properties (--gwfw-badge-*) in @layer fw-tokens.
var Tokens = css.NewTokens("gwfw-badge",
	css.VarDecl{Name: "accent", Value: "#2563eb"},
	css.VarDecl{Name: "fg", Value: "#ffffff"},
	css.VarDecl{Name: "radius", Value: "6px"},
)

// DarkTheme returns an attribute-scoped override rule for [data-theme="dark"].
func DarkTheme() css.GlobalRule {
	return Tokens.Theme("data-theme", "dark",
		css.VarDecl{Name: "accent", Value: "#3b82f6"},
		css.VarDecl{Name: "fg", Value: "#0f172a"},
	)
}
```

### Theming Guidelines for Authors

1. **Always namespace tokens** with a component prefix (`css.NewTokens("gwfw-badge", ...)` emits `--gwfw-badge-*`) so two third-party packages never collide.
2. **Always supply `.WithFallback(...)`** when referencing tokens in component styles (`Tokens.Token("accent").WithFallback("#2563eb").Bg()`), so the component looks right even if an app forgets to register `Tokens.Global()`.
3. **Compose `css` and `css/tw` via `h.Group`:** Prefer `tw.Class(...)` for layout utilities and `css.Style(...)` / `css.When(...)` for token-driven or state-driven properties. All rules emit deterministically into GoWebFrameWerks's 7 `@layer` buckets (`fw-reset`, `fw-tokens`, `fw-base`, `fw-utilities`, `fw-components`, `fw-when`, `fw-override`).
4. **Never rely on unvalidated raw strings:** Avoid `css.RawDecl` and `css.UnsafeExternalClass` unless wrapping external CSS and clearly documenting the `FW-VET-RAW-CSS` audit rationale.

---

## 5. Headless Testing & Verification (`testkit`)

Every published component package must ship deterministic `testkit` unit tests covering:

1. **Headless Mount & Interaction (`testkit.Mount`):** Verify keyboard navigation, click/input handlers, and reactive prop updates.
2. **SSR + Hydration Round-Trip (`env.RenderSSR` + `env.HydrateSSR`):** Mount inside an `app.App` route and assert zero hydration mismatches.
3. **Strict-CSP Safety:** Assert rendered SSR and client HTML contain zero `style=`, zero `javascript:`, and zero `on*=` attributes.
4. **Multi-Tab & Blocked-Storage Resilience (for stateful/storage components):** Verify with `testkit.NewMultiTab` and `testkit.BlockStorage`.
5. **Leak-Free Disposal:** Always end tests with `env.AssertNoLeaks()`.

<!-- docsnippets:skip placeholder module path for a multi-package sample, not compiled -->

```go
package badge_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/example/gwfw-badge"
)

func TestBadgeSSRHydrateAndReactivity(t *testing.T) {
	label := rx.New("Beta")
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		return badge.Badge(ctx, badge.Options{
			Label: label.Get,
			Items: []h.Item{h.TestID("status-badge")},
		})
	})

	a := app.New(mux, app.WithGlobalCSS(badge.Tokens.Global(), badge.DarkTheme()))
	env := testkit.New(t, testkit.WithApp(a))

	ssr := env.RenderSSR("/")
	if strings.Contains(ssr.HTML, `style="`) {
		t.Fatalf("unexpected inline style in SSR HTML: %s", ssr.HTML)
	}

	dom := env.HydrateSSR("/")
	if got := dom.ByTestID("status-badge").Text(); got != "Beta" {
		t.Fatalf("got %q, want Beta", got)
	}

	label.Set("Stable")
	env.Flush()
	if got := dom.ByTestID("status-badge").Text(); got != "Stable" {
		t.Fatalf("updated label got %q, want Stable", got)
	}

	env.AssertNoLeaks()
}
```

### Pre-Publish Checklist

```bash
go test -race -count=1 ./...
GOOS=js GOARCH=wasm go build ./...
fw vet
```

---

## 6. Curated Community Component Index Format

Third-party modules listed in the GoWebFrameWerks community component index use a structured JSON manifest (`components-index.json`) so tools, registries, and LLMs can discover verified packages deterministically.

### Manifest Schema <!-- fw:history -->

```json
{
  "schemaVersion": "1.0.0",
  "registry": "gowebframewerks-community-components",
  "updatedAt": "2026-12-18",
  "components": [
    {
      "name": "gwfw-badge",
      "module": "github.com/example/gwfw-badge",
      "version": "v1.0.0",
      "summary": "Strict-CSP reactive status badge with css.NewTokens theming",
      "category": "display",
      "license": "MIT",
      "fwMinVersion": "v1.0.0",
      "maintainers": ["example"],
      "capabilities": {
        "wasmPure": true,
        "zeroReflect": true,
        "strictCSP": true,
        "ssrHydration": true,
        "a11yAPG": false,
        "tokensPrefix": "gwfw-badge"
      },
      "exports": [
        "Badge(ctx context.Context, opts Options) h.Node",
        "Tokens *css.TokenSet",
        "DarkTheme() css.GlobalRule"
      ],
      "verification": {
        "fwVetClean": true,
        "wasmBuild": true,
        "testkitLeakFree": true
      }
    }
  ]
}
```

### Inclusion Criteria

To be listed in the curated community index, a module must:

1. Use an idiomatic Go module path (`go 1.25+`) with an OSI-approved license.
2. Compile cleanly with `GOOS=js GOARCH=wasm go build ./...` and zero `reflect`/`fmt`/`regexp`/`net/http` imports in client UI code.
3. Pass `fw vet` with `0` error diagnostics.
4. Emit Strict-CSP DOM/CSS (`css.Style`, `css/tw`, `css.NewTokens`) with zero inline `style=` attributes or `javascript:` URLs.
5. Ship automated `testkit` tests covering SSR/hydration (if renderable) and `env.AssertNoLeaks()`.
6. Declare its token prefix (`capabilities.tokensPrefix`) and primary `h.Node` / `h.Item` exports accurately in its index entry.
