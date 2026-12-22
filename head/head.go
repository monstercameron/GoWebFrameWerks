// Package head provides reactive and SSR document <head> directives
// (Title, TitleTemplate, BindTitle, Meta, MetaMedia, Property, Robots, Canonical,
// Preload, Alternate, Link, JSONLD) and a deepest-wins Collector for SSR pass-1 head synthesis.
package head

import (
	"html"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// Title sets the document <title> text.
func Title(s string) view.Item {
	return view.HeadDirective{
		Kind:  "title",
		Value: s,
	}
}

// TitleTemplate sets a template for the document <title> (e.g. "%s | MyApp").
// The "%s" placeholder is replaced with the resolved page title.
func TitleTemplate(tmpl string) view.Item {
	return view.HeadDirective{
		Kind:  "titleTemplate",
		Value: tmpl,
	}
}

// BindTitle binds a reactive getter to the document <title>.
func BindTitle(fn rx.Getter[string]) view.Item {
	return view.HeadDirective{
		Kind: "bindTitle",
		Eval: func(tok view.TrackToken) string {
			if fn == nil {
				return ""
			}
			tr, _ := tok.(*rx.Track)
			if tr == nil {
				tr = rx.Untracked()
			}
			return fn(tr)
		},
	}
}

// Meta sets a <meta name="..." content="..."> directive keyed by name.
func Meta(name, content string) view.Item {
	return view.HeadDirective{
		Kind:  "meta",
		Key:   name,
		Value: content,
	}
}

// Property sets a <meta property="..." content="..."> directive keyed by prop.
func Property(prop, content string) view.Item {
	return view.HeadDirective{
		Kind:  "property",
		Key:   prop,
		Value: content,
	}
}

// Canonical sets a <link rel="canonical" href="..."> directive.
// The href is sanitized via sanitize.URL.
func Canonical(href string) view.Item {
	safe, _ := sanitize.URL(href)
	return view.HeadDirective{
		Kind:  "canonical",
		Value: safe,
	}
}

// Robots sets a <meta name="robots" content="..."> directive.
func Robots(directives string) view.Item {
	return Meta("robots", directives)
}

type preloadConfig struct {
	crossOrigin   string
	mimeType      string
	fetchPriority string
}

// PreloadOption configures optional attributes on a Preload link directive.
type PreloadOption func(*preloadConfig)

// WithCrossOrigin sets the crossorigin attribute on a Preload link
// (for example, "anonymous" or "use-credentials").
func WithCrossOrigin(v string) PreloadOption {
	return func(cfg *preloadConfig) {
		cfg.crossOrigin = v
	}
}

// WithPreloadType sets the MIME type attribute on a Preload link
// (for example, "font/woff2" or "image/webp").
func WithPreloadType(mimeType string) PreloadOption {
	return func(cfg *preloadConfig) {
		cfg.mimeType = mimeType
	}
}

// WithFetchPriority sets the fetchpriority attribute on a Preload link
// (for example, "high", "low", or "auto").
func WithFetchPriority(priority string) PreloadOption {
	return func(cfg *preloadConfig) {
		cfg.fetchPriority = priority
	}
}

func cleanPreloadField(s string) string {
	if !strings.ContainsRune(s, '\x00') {
		return s
	}
	return strings.ReplaceAll(s, "\x00", "")
}

func encodePreloadValue(as, crossOrigin, mimeType, fetchPriority string) string {
	return cleanPreloadField(as) + "\x00" +
		cleanPreloadField(crossOrigin) + "\x00" +
		cleanPreloadField(mimeType) + "\x00" +
		cleanPreloadField(fetchPriority)
}

func decodePreloadValue(v string) (as, crossOrigin, mimeType, fetchPriority string) {
	parts := strings.SplitN(v, "\x00", 4)
	if len(parts) > 0 {
		as = parts[0]
	}
	if len(parts) > 1 {
		crossOrigin = parts[1]
	}
	if len(parts) > 2 {
		mimeType = parts[2]
	}
	if len(parts) > 3 {
		fetchPriority = parts[3]
	}
	return as, crossOrigin, mimeType, fetchPriority
}

// Preload sets a <link rel="preload" href="..." as="..."> directive.
// The href is sanitized via sanitize.URL.
func Preload(href, as string, opts ...PreloadOption) view.Item {
	safe, _ := sanitize.URL(href)
	var cfg preloadConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return view.HeadDirective{
		Kind:  "preload",
		Key:   safe,
		Value: encodePreloadValue(as, cfg.crossOrigin, cfg.mimeType, cfg.fetchPriority),
	}
}

// Alternate sets a <link rel="alternate" hreflang="..." href="..."> directive.
// The href is sanitized via sanitize.URL.
func Alternate(hreflang, href string) view.Item {
	safe, _ := sanitize.URL(href)
	return view.HeadDirective{
		Kind:  "alternate",
		Key:   hreflang,
		Value: safe,
	}
}

// JSONLD embeds a <script type="application/ld+json"> block.
// It escapes '<', '>', '&', U+2028, and U+2029 to JSON Unicode escapes
// (\u003c, \u003e, \u0026, \u2028, \u2029) to prevent HTML5 script breakout.
func JSONLD(rawJSON string) view.Item {
	return view.HeadDirective{
		Kind:  "jsonld",
		Value: escapeJSONLD(rawJSON),
	}
}

func escapeJSONLD(raw string) string {
	var b strings.Builder
	start := 0
	for i := 0; i < len(raw); {
		c := raw[i]
		var esc string
		step := 1
		switch c {
		case '<':
			esc = `\u003c`
		case '>':
			esc = `\u003e`
		case '&':
			esc = `\u0026`
		case 0xe2:
			if i+2 < len(raw) && raw[i+1] == 0x80 {
				if raw[i+2] == 0xa8 {
					esc = `\u2028`
					step = 3
				} else if raw[i+2] == 0xa9 {
					esc = `\u2029`
					step = 3
				}
			}
		}
		if esc != "" {
			if start == 0 {
				b.Grow(len(raw) + 5)
			}
			if i > start {
				b.WriteString(raw[start:i])
			}
			b.WriteString(esc)
			i += step
			start = i
			continue
		}
		i++
	}
	if start == 0 {
		return raw
	}
	if start < len(raw) {
		b.WriteString(raw[start:])
	}
	return b.String()
}

// PreloadLink describes a collected <link rel="preload"> directive.
type PreloadLink struct {
	Href          string
	As            string
	CrossOrigin   string
	Type          string
	FetchPriority string
}

// AlternateLink describes a collected <link rel="alternate" hreflang="..." href="..."> directive.
type AlternateLink struct {
	Hreflang string
	Href     string
}

// Snapshot is an immutable point-in-time copy of collected <head> directives.
type Snapshot struct {
	Title         string
	TitleTemplate string
	Meta          map[string]string
	Property      map[string]string
	Canonical     string
	Preloads      []PreloadLink
	Alternates    []AlternateLink
	Links         []LinkTag
	MetaMedia     []MetaMediaTag
	JSONLD        []string
}

// Collector accumulates view.HeadDirective values in RootLayout -> NestedLayout -> Page
// order, applying deepest-wins merge semantics per key.
type Collector struct {
	title          string
	titleTemplate  string
	meta           map[string]string
	metaOrder      []string
	prop           map[string]string
	propOrder      []string
	canonical      string
	preloads       map[string]PreloadLink
	preloadOrder   []string
	alternates     map[string]string
	altOrder       []string
	links          map[linkKey]LinkTag
	linkOrder      []linkKey
	metaMedia      map[metaMediaKey]string
	metaMediaOrder []metaMediaKey
	prePaints      map[string]prePaintSpec
	prePaintOrder  []string
	jsonld         []string
	htmlAttrs      []Attr
	bodyAttrs      []Attr
}

// Attr is one resolved attribute of the html or body element, as collected
// from h.HTMLAttr, h.BindHTMLAttr, h.BodyAttr or h.BindBodyAttr during SSR.
type Attr struct {
	Name  string
	Value string
}

// NewCollector creates a new empty Collector.
func NewCollector() *Collector {
	return &Collector{
		meta:       make(map[string]string),
		prop:       make(map[string]string),
		preloads:   make(map[string]PreloadLink),
		alternates: make(map[string]string),
	}
}

// Add merges a single view.HeadDirective into the Collector.
// Subsequent calls for the same key overwrite earlier values (deepest-wins).
func (c *Collector) Add(d view.HeadDirective) {
	if c == nil {
		return
	}
	switch d.Kind {
	case "title":
		c.title = d.Value
	case "bindTitle":
		if d.Eval != nil {
			c.title = d.Eval(rx.Untracked())
		}
	case "titleTemplate":
		c.titleTemplate = d.Value
	case "meta":
		if d.Key == "" {
			return
		}
		if c.meta == nil {
			c.meta = make(map[string]string)
		}
		if _, exists := c.meta[d.Key]; !exists {
			c.metaOrder = append(c.metaOrder, d.Key)
		}
		c.meta[d.Key] = d.Value
	case "property":
		if d.Key == "" {
			return
		}
		if c.prop == nil {
			c.prop = make(map[string]string)
		}
		if _, exists := c.prop[d.Key]; !exists {
			c.propOrder = append(c.propOrder, d.Key)
		}
		c.prop[d.Key] = d.Value
	case "canonical":
		safe, _ := sanitize.URL(d.Value)
		c.canonical = safe
	case "preload":
		safe, _ := sanitize.URL(d.Key)
		if safe == "" {
			return
		}
		as, crossOrigin, mimeType, fetchPriority := decodePreloadValue(d.Value)
		if c.preloads == nil {
			c.preloads = make(map[string]PreloadLink)
		}
		dedupKey := safe + "\x00" + as
		if _, exists := c.preloads[dedupKey]; !exists {
			c.preloadOrder = append(c.preloadOrder, dedupKey)
		}
		c.preloads[dedupKey] = PreloadLink{
			Href:          safe,
			As:            as,
			CrossOrigin:   crossOrigin,
			Type:          mimeType,
			FetchPriority: fetchPriority,
		}
	case "alternate":
		if d.Key == "" {
			return
		}
		safe, _ := sanitize.URL(d.Value)
		if safe == "" {
			return
		}
		if c.alternates == nil {
			c.alternates = make(map[string]string)
		}
		if _, exists := c.alternates[d.Key]; !exists {
			c.altOrder = append(c.altOrder, d.Key)
		}
		c.alternates[d.Key] = safe
	case "link":
		c.addLink(d)
	case "metaMedia":
		c.addMetaMedia(d)
	case "prePaint":
		c.addPrePaint(d)
	case "jsonld":
		if d.Value != "" {
			c.jsonld = append(c.jsonld, escapeJSONLD(d.Value))
		}
	case view.HTMLAttrKind:
		c.htmlAttrs = mergeAttr(c.htmlAttrs, d)
	case view.BodyAttrKind:
		c.bodyAttrs = mergeAttr(c.bodyAttrs, d)
	}
}

// mergeAttr applies a document attribute directive with last-wins precedence.
// A bound directive that evaluates to "" removes the attribute, matching
// h.BindAttr. Static values are kept, including "".
func mergeAttr(attrs []Attr, d view.HeadDirective) []Attr {
	if d.Key == "" {
		return attrs
	}
	value := d.Value
	if d.Eval != nil {
		value = d.Eval(rx.Untracked())
	}
	for i := range attrs {
		if attrs[i].Name == d.Key {
			if d.Eval != nil && value == "" {
				return append(attrs[:i], attrs[i+1:]...)
			}
			attrs[i].Value = value
			return attrs
		}
	}
	if d.Eval != nil && value == "" {
		return attrs
	}
	return append(attrs, Attr{Name: d.Key, Value: value})
}

// HTMLAttrs returns the html element attributes in collection order.
// DocumentSlots.HTMLAttrs carries them to a DocumentFunc.
func (c *Collector) HTMLAttrs() []Attr {
	if c == nil {
		return nil
	}
	return append([]Attr(nil), c.htmlAttrs...)
}

// BodyAttrs returns the body element attributes in collection order.
// DocumentSlots.BodyAttrs carries them to a DocumentFunc.
func (c *Collector) BodyAttrs() []Attr {
	if c == nil {
		return nil
	}
	return append([]Attr(nil), c.bodyAttrs...)
}

// ResolvedTitle returns the final <title> string with TitleTemplate applied.
func (c *Collector) ResolvedTitle() string {
	if c == nil || c.title == "" {
		return ""
	}
	if c.titleTemplate != "" && strings.Contains(c.titleTemplate, "%s") {
		return strings.ReplaceAll(c.titleTemplate, "%s", c.title)
	}
	return c.title
}

// RenderHTML serializes the collected <head> tags as HTML for SSR injection.
func (c *Collector) RenderHTML() string {
	if c == nil {
		return ""
	}
	var b strings.Builder
	if title := c.ResolvedTitle(); title != "" {
		b.WriteString("<title data-fw-head>")
		b.WriteString(html.EscapeString(title))
		b.WriteString("</title>")
	}
	for _, k := range c.metaOrder {
		b.WriteString(`<meta name="`)
		b.WriteString(html.EscapeString(k))
		b.WriteString(`" content="`)
		b.WriteString(html.EscapeString(c.meta[k]))
		b.WriteString(`" data-fw-head>`)
	}
	c.writeMetaMedia(&b)
	for _, k := range c.propOrder {
		b.WriteString(`<meta property="`)
		b.WriteString(html.EscapeString(k))
		b.WriteString(`" content="`)
		b.WriteString(html.EscapeString(c.prop[k]))
		b.WriteString(`" data-fw-head>`)
	}
	if c.canonical != "" {
		b.WriteString(`<link rel="canonical" href="`)
		b.WriteString(html.EscapeString(c.canonical))
		b.WriteString(`" data-fw-head>`)
	}
	for _, k := range c.preloadOrder {
		p := c.preloads[k]
		b.WriteString(`<link rel="preload" href="`)
		b.WriteString(html.EscapeString(p.Href))
		b.WriteByte('"')
		if p.As != "" {
			b.WriteString(` as="`)
			b.WriteString(html.EscapeString(p.As))
			b.WriteByte('"')
		}
		if p.Type != "" {
			b.WriteString(` type="`)
			b.WriteString(html.EscapeString(p.Type))
			b.WriteByte('"')
		}
		if p.CrossOrigin != "" {
			b.WriteString(` crossorigin="`)
			b.WriteString(html.EscapeString(p.CrossOrigin))
			b.WriteByte('"')
		}
		if p.FetchPriority != "" {
			b.WriteString(` fetchpriority="`)
			b.WriteString(html.EscapeString(p.FetchPriority))
			b.WriteByte('"')
		}
		b.WriteString(` data-fw-head>`)
	}
	for _, lang := range c.altOrder {
		b.WriteString(`<link rel="alternate" hreflang="`)
		b.WriteString(html.EscapeString(lang))
		b.WriteString(`" href="`)
		b.WriteString(html.EscapeString(c.alternates[lang]))
		b.WriteString(`" data-fw-head>`)
	}
	c.writeLinks(&b)
	for _, raw := range c.jsonld {
		b.WriteString(`<script type="application/ld+json" data-fw-head>`)
		b.WriteString(raw)
		b.WriteString(`</script>`)
	}
	return b.String()
}

// Snapshot returns a detached copy of the Collector's current state.
func (c *Collector) Snapshot() Snapshot {
	if c == nil {
		return Snapshot{}
	}
	meta := make(map[string]string, len(c.meta))
	for k, v := range c.meta {
		meta[k] = v
	}
	prop := make(map[string]string, len(c.prop))
	for k, v := range c.prop {
		prop[k] = v
	}
	var preloads []PreloadLink
	if len(c.preloadOrder) > 0 {
		preloads = make([]PreloadLink, 0, len(c.preloadOrder))
		for _, k := range c.preloadOrder {
			preloads = append(preloads, c.preloads[k])
		}
	}
	var alternates []AlternateLink
	if len(c.altOrder) > 0 {
		alternates = make([]AlternateLink, 0, len(c.altOrder))
		for _, lang := range c.altOrder {
			alternates = append(alternates, AlternateLink{
				Hreflang: lang,
				Href:     c.alternates[lang],
			})
		}
	}
	var jsonld []string
	if len(c.jsonld) > 0 {
		jsonld = make([]string, len(c.jsonld))
		copy(jsonld, c.jsonld)
	}
	return Snapshot{
		Title:         c.ResolvedTitle(),
		TitleTemplate: c.titleTemplate,
		Meta:          meta,
		Property:      prop,
		Canonical:     c.canonical,
		Preloads:      preloads,
		Alternates:    alternates,
		Links:         c.linkTags(),
		MetaMedia:     c.metaMediaTags(),
		JSONLD:        jsonld,
	}
}
