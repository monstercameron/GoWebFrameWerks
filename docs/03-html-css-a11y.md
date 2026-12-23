# 03 — HTML, Typed CSS & Accessibility

GoWebFrameWerks replaces string templates, untyped class names, and virtual-DOM diffing with compile-checked Go packages: `h` (sealed HTML/SVG builders and fine-grained control flow), `css` (deterministic 7-layer `@layer` styling), `sanitize` (default XSS defense), `a11y`, `head`, and `validate`. None of these packages import `reflect`, `fmt`, or `regexp`.

---

## Sealed Typed HTML & SVG Builders (`h`)

Every element constructor (`h.Div`, `h.Main`, `h.Section`, `h.Button`, `h.Input`, `h.Form`, `h.Table`, `h.Tbody`, `h.Svg`, etc.) accepts variadic `...h.Item` arguments — attributes, styles (`css.Sheet`), event handlers, refs, bindings, and child `h.Node`s all satisfy the sealed `h.Item` interface with zero `any`.

### Text, Attributes, Events & Controlled Inputs

- **Static text & numbers:** `h.T("...")`, `h.Int(n)`, `h.Float(v, prec)` — zero `fmt.Sprintf`.
- **Reactive text & attributes:** `h.Text(fn)`, `h.TextInt(fn)`, `h.BindAttr(k, fn)`, `h.BindBoolAttr(k, fn)` mutate a single cached DOM node/attribute directly without re-rendering parent elements.
- **Events:** Use canonical zero-arg helpers `h.Click(func())` and `h.Submit(func())` (auto-prevents default), or `h.On("click", func(e h.Event), opts...)` / `h.On("submit", func(e h.Event), h.Prevent())` whenever you need the `h.Event` payload; typed helpers `h.OnInput`, `h.OnChange`, `h.OnKeyDown`, `h.OnFocus`, `h.OnBlur`, etc. also accept `func(h.Event)`. Event options: `h.Prevent()`, `h.Stop()`, `h.Capture()`, `h.Passive()`, `h.AllowDefault()`, `h.Debounce(d)`, `h.Throttle(d)`.
- **Drag and drop:** while something is dragged over the page a browser keeps back the files and the text, so `FilesCount`, `Files` and `DataText` are empty until the drop. `ev.DataTypes()` and `ev.HasFiles()` work all along, and `ev.SetDropEffect(h.DropCopy)`, called in an `h.OnDragOver` handler together with `ev.PreventDefault()`, sets what the pointer shows. A click says which device it came from in `ev.PointerType()`: `"mouse"`, `"touch"` or `"pen"`, or `""` in a browser that does not tell.
- **Fragments:** an `h.Fragment` draws no element. Child nodes, `head` items, `h.Shortcut`, `h.OnDocument` and `h.OnWindow` work in it. An attribute, a class, a style, a ref, a mount hook or a listener for an element has nothing to attach to: a development build warns in the console, and `testkit` writes it to the test log.
- **IME-safe controlled bindings:** `h.BindValue(sig)` and `h.BindChecked(sig)` bind `<input>`/`<textarea>` directly to `*rx.Signal` without disrupting active CJK/mobile IME composition.
- **Refs & Post-Mount JS Interop:** `var ref h.ElRef` passed via `h.Ref(&ref)` attaches to the live DOM element on mount; combine with `h.OnMount(func(mCtx context.Context, el *h.ElRef) { ... })`, `rx.WatchSync`, and `rx.OnCleanup` to wrap third-party JS widgets under Strict CSP (see [09 — Scaling Go/Wasm & JS Interop](09-scaling-and-js-interop.md)).

```go
package example

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func searchBox(_ context.Context) h.Node {
	query := rx.New("")
	submitted := rx.New("")

	return h.Form(
		h.Submit(func() { submitted.Set(query.Peek()) }),
		h.Input(
			h.Type("search"),
			h.Placeholder("Search docs..."),
			h.BindValue(query),
			h.OnInput(func(e h.Event) {
				// Debounced side-effect hook if needed.
				_ = e
			}, h.Debounce(150*time.Millisecond)),
		),
		h.Button(h.Type("submit"), h.T("Search")),
		h.P(h.T("Last query: "), h.Span(h.Text(submitted.Get))),
	)
}
```

> **Root Event Delegation:** The Wasm runtime registers at most **one** `js.FuncOf` per bubbling event type on `document` — never one closure per list row or button. Always wrap table rows in `h.Tbody` inside `h.Table` (`FW-VET-TABLE-TBODY`) so SSR HTML matches the browser HTML5 parser's implicit `<tbody>`.

- **Image loading:** `h.Image` defaults to `loading="lazy"` and `decoding="async"`. `h.ImageEager()`, `h.ImageFetchPriority("high")` and `h.ImageDecoding("async")` set the three attributes one at a time. `h.ImagePriority()` is the shortcut for eager, `decoding="sync"` and `fetchpriority="high"`, and options given after it override its values. `h.ImageAboveFold(i)` suits a grid of same-size images: item 0 is `fetchpriority="high"`, items 1 to 3 are eager, and the rest are lazy. Unknown `fetchpriority` and `decoding` tokens are ignored.
- **Build-time picture formats (`h.ImageFallback`):** add an `"images"` section to `fw.json` and `fw build` writes width and format variants of the pictures under `app.publicDir`: `avif` and `webp` (through `avifenc` and `cwebp` on `PATH`) and a universal `jpeg`, or `png` when the picture has alpha. It writes `fw-images.json`, which lists every file. Embed that manifest and pass it to `h.ImageFallback`, and the `<picture>` names only files that exist:

  ```go
  m, err := h.ParseImageManifest([]byte(`{"schemaVersion":1,"entries":[]}`))
  if err != nil {
  	_ = err
  }
  _ = h.Image("/img/hero.jpg", "Hero", h.ImageFallback(m), h.ImageSizes("100vw"))
  ```

  A source the manifest does not list renders as a plain `<img>`. `ImageEntry.Negotiate(accept, width)` picks one variant from an `Accept` header for servers that serve one URL per picture. Such responses must send `Vary: Accept`. See the `fw.json` section of the deployment guide.
- **Embeds (`h.IFrame`):** `h.IFrame(h.IFrameOpts{...}, items...)` is the typed way to put an `<iframe>` on a page; `h.Elem("iframe")` stays blocked. `Src` must be an absolute http or https URL whose scheme, host and port equal one entry of `Origins`. The match is on the parsed parts, so `https://good.com.evil.com` and `https://good.com@evil.com` fail against `https://good.com`. Relative, protocol-relative, `data:`, `javascript:` and `about:` URLs are rejected. `Title` is required. `Sandbox` and `Allow` accept only the known tokens, and a nil `Sandbox` emits `sandbox=""`. Extra items may not set `src`, `srcdoc` or a frame-owned attribute. A dev build panics with `FW-SEC-UNSAFE-URL`, `FW-SEC-UNSAFE-ATTR` or `FW-IFRAME-INVALID`, and production renders nothing. `h.On` and `h.Ref` work on the frame.
- **Raw fragments (`h.RawFragment`):** `h.RawFragment(safe sanitize.SafeHTML)` inserts sanitized markup into the parent element with no wrapper, so `[data-prose] > *` styles reach its nodes directly. It takes the same `sanitize.SafeHTML` as `h.RawHTML`. The server writes the markup between `<!--fw:rf-->` and `<!--/fw:rf-->`, and If, For and keyed moves replace or remove the run. A fragment whose markup could break its markers is rejected with `FW-SEC-UNSAFE-ATTR`. See [XSS_SAFETY_PROOF.md](XSS_SAFETY_PROOF.md).
- **Repeated icons (`h.NewSVGSymbol`):** define a shape once and draw it with `<use>` wherever it repeats. `h.SVGSprite` writes the hidden definitions; put it once per page, outside lists and conditionals that could remove it. `Use` draws a decorative icon (`aria-hidden`), `UseLabelled` one with an accessible name. Both are `1em` square unless you set a size, and a shape with `fill="currentColor"` takes the color of the text around it. This changes nothing you did not opt into: `h.Svg` renders as before.

  ```go
  var checkIcon = h.NewSVGSymbol("icon-check", "0 0 24 24",
  	h.Path(h.Attr("d", "M9 16.2 4.8 12l-1.4 1.4L9 19 21 7l-1.4-1.4z"), h.Attr("fill", "currentColor")))

  func Done(items []string) h.Node {
  	rows := []h.Item{}
  	for _, it := range items {
  		rows = append(rows, h.Li(checkIcon.Use(), h.T(it)))
  	}
  	return h.Div(h.SVGSprite([]h.SVGSymbol{checkIcon}), h.Ul(rows...))
  }
  ```

  The id is a page-wide HTML id: it starts with a letter and holds letters, digits, `_`, `.` and `-`, and another value panics with `FW-SEC-UNSAFE-ATTR` in a dev build and draws nothing in production. Gradients, masks and clip paths defined inside a hidden sprite are not painted by browsers, and `<use>` does not reach into or out of a shadow root; draw such an icon with `h.Svg`.
- **Modal dialogs (`h.ModalDialog`):** `h.ModalDialog(open, items...)` is a `<dialog>` whose modal state is the `*rx.Signal[bool]` `open`. True calls `showModal()`, false calls `close()`, and the signal is written back on Escape (`cancel` then `close`), on a `method="dialog"` form and on `ref.Close()`. The server renders a closed dialog. Use `h.ModalBody(open, fn)` for contents that should be out of the DOM while closed. A dialog unmounted while open clears its signal. To stop the page scrolling behind an open modal, add `css.Global(css.LayerBase, ":root:has(dialog[open])", css.Decls("overflow: hidden"))` to a global stylesheet. The browser's modal dialog supplies focus trapping, the inert page and focus return.

---

## Fine-Grained Control Flow

Every control-flow primitive creates a child `*rx.Owner` scope that mounts lazily and disposes cleanly when branches switch or rows are removed:

| Primitive | Purpose |
| --- | --- |
| `h.If(when, then)` / `h.IfElse(when, then, otherwise)` | Lazily mounts and disposes conditional subtrees. |
| `h.Switch(target, h.Case(...), h.CaseAny(...), h.Default(...))` | Mounts the first matching comparable branch. |
| `h.For(list, render)` | Keyed list bound to `*rx.KeyedList[K, T]` using O(N log N) Longest Increasing Subsequence (LIS) minimal `insertBefore` DOM moves. Key type `K` may be any comparable type; keys without a `KeyString() string` / `String() string` method are interned. |
| `h.Suspense(fallback, child)` & `h.Await(res, render)` | Renders `fallback` while descendant `Await` resources are pending; streams chunks automatically during `app.SSRStream`. |
| `h.ErrorBoundary(fallback, child)` | Catches panics (`FW-CONC-PANIC`) and escalated `Owner` errors and renders `fallback(err, reset)`. |
| `h.Portal(targetSelector, child)` | Renders modals/drawers into `targetSelector` on CSR or matching `app.PortalSlot(id)` on SSR. |

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Row struct {
	ID    int
	Label string
}

func keyedTable(rows *rx.KeyedList[int, Row], showEmpty *rx.Signal[bool]) h.Node {
	return h.ErrorBoundary(
		func(err error, reset func()) h.Node {
			return h.Div(
				h.P(h.T("Render error: "+err.Error())),
				h.Button(h.Type("button"), h.Click(reset), h.T("Retry")),
			)
		},
		func(_ context.Context) h.Node {
			return h.IfElse(
				showEmpty.Get,
				func(_ context.Context) h.Node { return h.P(h.T("No items.")) },
				func(_ context.Context) h.Node {
					return h.Ul(
						h.For(rows, func(_ context.Context, item rx.Read[Row], idx rx.Read[int]) h.Node {
							return h.Li(
								h.TextInt(idx.Get),
								h.T(": "),
								h.Text(func(t *rx.Track) string { return item.Get(t).Label }),
							)
						}),
					)
				},
			)
		},
	)
}
```

---

## Default XSS Sanitization (`sanitize`)

Security is enforced at the builder boundary with zero reflection and zero `regexp`:

- **URL attributes (`href`, `src`, `action`, `formaction`, `xlink:href`):** Automatically pass through `sanitize.URL`, blocking `javascript:`, `vbscript:`, and unsafe `data:` URIs (`FW-SEC-UNSAFE-URL`). Only audited `h.UnsafeURL(attr, raw)` bypasses URL filtering (flagged by `fw vet` via `FW-VET-UNSAFE-URL`).
- **Blocked attributes:** Inline event handlers (`on*`) and `srcdoc` are rejected by `sanitize.IsBlockedAttr` (`FW-SEC-UNSAFE-ATTR`). Use typed `h.On*` / `h.Click` / `h.Submit` instead.
- **HTML injection guard:** `h.RawHTML` accepts **only** `sanitize.SafeHTML`, produced via `sanitize.HTML(raw, sanitize.DefaultPolicy())` (or audited `sanitize.TrustedHTML`). Passing a raw `string` fails at compile time.
- **Long-form rich text (Markdown output):** `sanitize.ProsePolicy()` is `DefaultPolicy` plus what Markdown renderers emit and `DefaultPolicy` drops: `id`, `class`, `figure`, `del`, `sup`, `details`/`summary`, `dl`, `picture`/`source` and more. Its rules: `id` must match `[A-Za-z0-9_:-]+` (the colon keeps goldmark footnote ids), `class` tokens must start with `language-`, `lang-` or `footnote` and contain only `[A-Za-z0-9_+#-]`, and each `srcset` candidate is sanitized separately. `cite` is a URL. `DefaultPolicy` does not change. The godoc on `sanitize.ProsePolicy` covers the DOM-clobbering decision: ids are not namespaced, so a page must not rely on undeclared globals. `markdown.Render` in `content/markdown` renders Markdown to HTML that passes this policy. Its supported syntax is listed in the `markdown.Render` godoc. Load a collection of Markdown files with `content.LoadCollection(fsys, "posts", markdown.Loader(decode, opts...), nil)`: each `Entry` then holds a `markdown.Page[T]` with `HTML sanitize.SafeHTML`, a table of contents (`Meta.TOC`, headings with unique IDs), an excerpt, a word count and a reading time. Heading IDs use ASCII letters, digits and underscores only; `markdown.WithImageSize` supplies width and height for images that have no size attribute; `markdown.ErrTooLarge` is returned for sources over 4 MiB.
- **Extending a policy:** `policy.With(tags, attrs)` returns a copy with extra names, and `policy.Clone()` returns a deep copy. Use them rather than copying the maps by hand. Dangerous names stay blocked however they are added.

### Markdown at Run Time (`content/markdown`)

`markdown.Render` returns one string of sanitized HTML. For text that arrives while the page is open, such as notes, imported files or the answer of an assistant, use `markdown.Nodes` or `markdown.Live`. Both build in `js/wasm` and in native code, so a server and `testkit` render the same elements.

```go
// note shows text that does not change.
func note(ctx context.Context, src []byte) (h.Node, error) {
	body, _, err := markdown.Nodes(ctx, src, markdown.WithHeadingLevel(3))
	return body, err
}

// answerView shows text that grows while it streams in.
func answerView(ctx context.Context, answer *rx.Signal[string]) h.Node {
	return markdown.Live(ctx, answer.Get,
		markdown.WithHeadingLevel(3),
		markdown.WithIDPrefix("answer-12-"),
		markdown.WithImages(markdown.ImagesAsLinks))
}
```

- **Same document as `Render`:** the parser, the link rules (`sanitize.URL`), the heading IDs, `Meta` and the 4 MiB limit (`markdown.ErrTooLarge`) are shared. HTML in the source is shown as text, and no raw HTML is inserted.
- **Bare links:** `https://go.dev` and `www.example.com` become links in `Nodes` and `Live`. `Render` keeps them as text unless you pass `markdown.WithBareLinks(true)`.
- **Code blocks:** each `<pre>` has `tabindex="0"`, `role="group"` and a name (`Code: go`), so the keyboard can scroll a long line into view. Translate the name with `markdown.WithCodeLabel`.
- **Images:** `markdown.WithImages(markdown.ImagesAsLinks)` shows a link in place of each image. Loading a remote image tells its server that the page was read, so prefer links for text you did not write.
- **Heading IDs:** an ID must be unique in the page. Give each text its own `markdown.WithIDPrefix` when a page shows several.
- **Streaming:** `Live` keeps the elements of every block that has not changed, so a selection, the focus and a scroll position survive. A growing list, table, quote or open code block keeps its container and its earlier parts too. The text run that is growing is written again, so a selection inside that one run is lost. When later text turns a block into another one, as `---` below a paragraph makes a heading, only that block is replaced. Appended text is cheap: finished blocks are not parsed again.
- **Limits of `Live`:** above 4 MiB it keeps the last text within the limit and reports `markdown.ErrTooLarge` to the nearest error handler, such as `h.ErrorBoundary`. It returns no `Meta`; call `Nodes` on the finished text for that.

---

## 7-Layer Typed CSS (`css`)

Package `css` eliminates CSS specificity wars and inline-style CSP violations. `css.Style(...)` compiles rules into an immutable `css.Sheet` with a deterministic 64-bit FNV-1a class name and routes declarations into a fixed 7-layer `@layer` cascade:

1. `@layer fw-reset` — `css.Reset(...)`
2. `@layer fw-tokens` — `css.RootVars(...)`, `css.Theme(selector, ...)`
3. `@layer fw-base` — static `css.Style(...)` declarations (last-write-wins merge when composing sheets)
4. `@layer fw-base-state` — pseudo-states (`css.Hover`, `css.FocusVisible`, `css.Active`) and `css.Media` / `css.Container` / `css.Dark` / `css.ReducedMotion`
5. `@layer fw-when` — reactive `css.When(cond, rules...)`
6. `@layer fw-when-state` — pseudo-states inside `css.When`
7. `@layer fw-disabled` — `css.Disabled(...)` always wins regardless of base or `When` order

### Composing Styles, Reactive Toggles & Strict-CSP Dynamic Values

```go
package example

import (
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	basePill = css.Style(
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.25)),
		css.RadiusFull(),
		css.Bg("#e2e8f0"),
		css.Color("#0f172a"),
		css.Hover(css.Bg("#cbd5e1")),
		css.Dark(css.Bg("#1e293b"), css.Color("#f8fafc")),
	)
	progressBar = css.Style(
		css.Height(css.Px(8)),
		css.Width(css.Var("--progress")),
		css.Bg("#2563eb"),
		css.RadiusFull(),
	)
)

func statusChip(active *rx.Signal[bool], pct *rx.Signal[float64]) h.Node {
	return h.Div(
		h.Span(
			basePill,
			css.When(active.Get, css.Bg("#2563eb"), css.Color("#ffffff")),
			h.T("Status"),
		),
		// Strict-CSP dynamic custom property (no inline style="..." attribute):
		h.Div(progressBar, css.BindPercent("--progress", pct.Get)),
	)
}
```

- **Global rules:** Pass `css.Reset`, `css.RootVars`, `css.Theme`, `css.Keyframes`, and `css.FontFace` to `app.WithGlobalCSS(...)`.
- **Dynamic strict-CSP bindings:** Use `css.BindPx`, `css.BindPercent`, and `css.BindProp` to drive layout/animation CSS custom properties without `style-src 'unsafe-inline'`. Every value is validated via manual ASCII checks rejecting `;`, `{`, `}`, `</style`, and unsafe `url(...)` (`FW-SEC-RAW-CSS-ESCAPE`).
- **Tailwind-esque utilities (`css/tw`):** Prefer utility composition? Package `css/tw` layers compile-checked Go utility rules (`tw.Use`, `tw.When`, `tw.Flex`, `tw.Hover`, `tw.Md`) and a pure-Go utility class parser (`tw.Parse`, `tw.Class`, `tw.ClassWhen`) directly onto `css`'s Strict-CSP `@layer` stylesheet with zero `reflect` or inline `style` attributes.
- **Declaration lists:** `css.Decls("display: grid; gap: var(--s3)")` turns a CSS declaration list into one `css.Rule`, so a whole sheet can be written as the CSS it produces: `css.Style(css.Decls("display: grid; gap: var(--s3)"), css.Hover(css.Decls("opacity: .8")))`. Each property must be a known CSS property or a `--custom` property, and each value passes the same injection checks as `RawDecl` (`;`, braces, comments, `</style`, `url(`, `image-set(`, `expression(` are rejected). A mistake panics with `FW-CSS-BAD-DECL` (unknown property, missing `:` or value) or `FW-SEC-RAW-CSS-ESCAPE` (unsafe value), so declare sheets at package level and a typo fails at init, never at render time. The output is identical to the equivalent `css.RawDecl` calls, and `fw vet` does not flag `Decls` because it is checked.
- **Declaration lists:** `css.Decls("display: grid; gap: var(--s3)")` turns a CSS declaration list into one `css.Rule`, so a whole sheet can be written as the CSS it produces: `css.Style(css.Decls("display: grid; gap: var(--s3)"), css.Hover(css.Decls("opacity: .8")))`. Each property must be a known CSS property or a `--custom` property, and each value passes the same injection checks as `RawDecl` (`;`, braces, comments, `</style`, `url(`, `image-set(`, `expression(` are rejected). A mistake panics with `FW-CSS-BAD-DECL` (unknown property, missing `:` or value) or `FW-SEC-RAW-CSS-ESCAPE` (unsafe value), so declare sheets at package level and a typo fails at init, never at render time. The output is identical to the equivalent `css.RawDecl` calls, and `fw vet` does not flag `Decls` because it is checked.
- **View transitions:** `css.ViewTransition(css.ViewTransitionNavigationAuto)` emits `@view-transition { navigation: auto; }` at the top level of the stylesheet, which animates same-origin full page loads (cross-document view transitions). Its only accepted values are the `ViewTransitionNavigationAuto` and `ViewTransitionNavigationNone` constants; anything else panics with `FW-CSS-BAD-DECL`. `router.WithViewTransition()` makes the SSR document emit the auto rule, so you do not need to add it yourself. Style the transition with `::view-transition-old(root)` and `::view-transition-new(root)` in `css.Global`.
- **Auditable escape hatches:** `css.RawDecl(prop, val)` (still injection-validated) and `css.UnsafeExternalClass(name)` are explicitly flagged by `fw vet` (`FW-VET-RAW-CSS`).

---

## Accessibility (`a11y`), Document Head (`head`) & Forms (`validate`)

### Accessibility (`a11y`)

- `a11y.UseID(ctx, prefix)` generates deterministic IDs identical across SSR and client hydration (for `for` / `aria-describedby` wiring).
- `a11y.Announce(ctx, msg, a11y.Polite)` pushes messages to an accessible ARIA live region.
- `a11y.FocusTrap(ctx, &modalRef, a11y.FocusTrapOpts{...})` traps Tab/Shift+Tab focus inside modals and restores focus on release. `InitialFocus`, here and in `a11y.DialogOptions`, takes the `h.ElRef` of any focusable element: a control, a link, an SVG element, or a container with `h.TabIndex(-1)`, so a dialog can start at its contents. A disabled control is skipped, and focus goes to the first tabbable element.
- **More than one element in a trap.** `Also`, in `a11y.FocusTrapOpts`, `a11y.DialogOptions` and `a11y.DrawerOptions`, lists elements elsewhere on the page that belong to the trap: Tab goes on to them after the trapped element and then round again, and they do not become inert. For something that appears over any dialog, call `a11y.TrapPart(ctx, el)` in its `h.OnMount`; every open trap takes it in. `ToastManager.Region()` does this, so the Undo button of a toast can be reached by keyboard while a dialog is open.
- `a11y.SkipLink("main-content", "Skip to main content")` renders a keyboard-accessible skip link. Its focused colors, radius and padding read the `--fw-fg`, `--fw-bg`, `--fw-radius-sm` and `--fw-space-sm`/`--fw-space-md` theme tokens, so it follows the theme and dark mode; without those tokens it falls back to the original values. `a11y.SkipLinkWith(target, label, css.Style(...))` adds an override applied after the default style.
- `a11y.MoveFocusOnRoute(ctx, "h1")` manages focus after route transitions (or enable globally via `router.WithA11yFocus()`).
- **Headless WAI-ARIA widgets:** `a11y.NewDialog`, `a11y.NewTabs`, `a11y.NewMenu`, `a11y.NewCombobox`, and `a11y.NewTooltip` provide complete keyboard navigation, ARIA attributes, focus trapping, and SSR/CSR parity with zero prescribed styling (see [10 — End-to-End Full-Stack Tutorial](10-end-to-end-tutorial.md) for `NewDialog` and `NewTabs` in action).

### Document Head (`head`)

Place `head.Title`, `head.TitleTemplate`, `head.BindTitle`, `head.Meta`, `head.Property`, `head.Canonical`, and `head.JSONLD` directly inside layout or page views. SSR merges directives **deepest-wins** during Pass 1. Always place SEO `head.*` tags outside deferred `h.Suspense` boundaries (`FW-SSR-HEAD-FLUSHED`).

Icons, manifests and feed links use `head.Link(rel, href, opts...)`. Its `rel` must be one of `icon`, `apple-touch-icon`, `manifest`, `mask-icon`, `me`, `author`, `license` or `alternate`, and `href` goes through `sanitize.URL`. Options set `type`, `title`, `hreflang`, `media` and `sizes`, and tags are deduplicated on rel and href:

```go
head.Link("icon", "/favicon.svg", head.WithLinkType("image/svg+xml"))
head.Link("alternate", "/feed.xml", head.WithLinkType("application/atom+xml"), head.WithLinkTitle("Blog"))
head.Link("manifest", "/site.webmanifest")
```

A `rel` outside the list, or an unsafe `href`, produces no tag. `head.MetaMedia(name, content, media)` emits a `<meta>` keyed by name and media, so light and dark `theme-color` tags can coexist: `head.MetaMedia("theme-color", "#ffffff", "(prefers-color-scheme: light)")`. Both work in SSR and in the client head manager, which updates them on hydration without duplicating the server tags.

### Theme Before First Paint (`head.PrePaint`)

A theme chosen on the client (localStorage, a cookie, or `prefers-color-scheme`) can be set on `<html>` before the first paint, so the page never flashes the wrong theme. Put the directive in the root layout:

```go
head.PrePaint("data-theme",
	head.WithPrePaintStorage("theme"),
	head.WithPrePaintColorScheme("light", "dark"),
	head.WithPrePaintValues("light", "dark"),
	head.WithPrePaintFallback("light"))
```

The value comes from the first of: the stored value, when it equals one of the values listed in `WithPrePaintValues`; the color scheme; the fallback. `WithPrePaintCookie` reads a cookie instead of localStorage. The attribute can be `data-*`, `class` (the chosen value is added and the other listed values are removed) or `color-scheme`. The framework writes one `<script>` with the page's CSP nonce ahead of the styles. The application supplies only data, never script text. A stored value that is not listed is ignored, a throwing storage falls back, and hydration leaves the attribute alone. The script runs once per document load, and only SSR and streamed documents carry it: the CSR shell has no page head, so the directive does nothing there.

### Shared Client/Server Validation (`validate`)

Define a zero-reflection `validate.Schema[T]` once and reuse it in both RPC server handlers and reactive `validate.NewForm(ctx, initial, schema)` UI forms. Server-returned field errors map straight back into per-field signals with `form.ApplyRPCError(err)`:

```go
package example

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type Signup struct {
	Email string
}

var signupSchema = validate.NewSchema[Signup](
	validate.Field("email", func(s Signup) string { return s.Email },
		validate.Required("email is required"),
		validate.Email("enter a valid email"),
	),
)

func signupField(ctx context.Context) h.Node {
	form := validate.NewForm(ctx, Signup{}, signupSchema)
	emailID := a11y.UseID(ctx, "email")
	errID := emailID + "-err"

	return h.Div(
		h.Label(h.Attr("for", emailID), h.T("Email")),
		h.Input(
			h.ID(emailID),
			h.Type("email"),
			h.Aria("describedby", errID),
			h.OnInput(func(e h.Event) { form.SetField("email", e.Value()) }),
		),
		h.Span(h.ID(errID), h.Text(rx.At(form.FieldError, "email"))),
	)
}
```

See [examples/02-todo-typed-css/ui.go](../examples/02-todo-typed-css/ui.go) and [examples/03-forms-validation/ui.go](../examples/03-forms-validation/ui.go) for complete runnable implementations.

---

**Previous:** [&larr; 02 — Reactivity (`rx`)](02-reactivity-rx.md) &middot; **Next:** [04 — Routing, SSR &amp; HTTP &rarr;](04-routing-ssr-http.md)
