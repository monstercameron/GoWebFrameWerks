package head

import (
	"html"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// LinkOption configures optional attributes on a Link directive.
type LinkOption func(*linkConfig)

type linkConfig struct {
	mimeType string
	title    string
	hreflang string
	media    string
	sizes    string
}

// WithLinkType sets the type attribute of a Link (for example "image/svg+xml"
// or "application/atom+xml").
func WithLinkType(mimeType string) LinkOption {
	return func(cfg *linkConfig) {
		cfg.mimeType = mimeType
	}
}

// WithLinkTitle sets the title attribute of a Link, such as the name of a feed.
func WithLinkTitle(title string) LinkOption {
	return func(cfg *linkConfig) {
		cfg.title = title
	}
}

// WithLinkHreflang sets the hreflang attribute of a Link.
func WithLinkHreflang(lang string) LinkOption {
	return func(cfg *linkConfig) {
		cfg.hreflang = lang
	}
}

// WithLinkMedia sets the media attribute of a Link, for example to choose an
// icon by color scheme.
func WithLinkMedia(media string) LinkOption {
	return func(cfg *linkConfig) {
		cfg.media = media
	}
}

// WithLinkSizes sets the sizes attribute of a Link, for example "192x192" on
// an icon.
func WithLinkSizes(sizes string) LinkOption {
	return func(cfg *linkConfig) {
		cfg.sizes = sizes
	}
}

// allowedLinkRel reports whether rel is one head.Link emits. The list covers
// document identity and metadata links. canonical, preload and the
// hreflang alternate have their own directives, and stylesheet or prefetch
// would fetch a resource the framework does not track.
func allowedLinkRel(rel string) bool {
	switch rel {
	case "icon", "apple-touch-icon", "manifest", "mask-icon", "me", "author", "license", "alternate":
		return true
	}
	return false
}

// Link sets a <link rel="..." href="..."> directive for an icon, web manifest,
// feed or profile link. rel must be one of icon, apple-touch-icon, manifest,
// mask-icon, me, author, license or alternate; the match is case-insensitive
// and the output uses the lower-case form. Use WithLinkType, WithLinkTitle,
// WithLinkHreflang, WithLinkMedia and WithLinkSizes for the other attributes.
//
// The href is sanitized via sanitize.URL. An unlisted rel or an unsafe href
// produces no tag, and Link returns an empty directive. Two Links with the same
// rel and href are one tag: the later attributes win.
func Link(rel, href string, opts ...LinkOption) view.Item {
	rel = strings.ToLower(strings.TrimSpace(rel))
	safe, ok := sanitize.URL(href)
	if !allowedLinkRel(rel) || !ok || safe == "" {
		return view.HeadDirective{}
	}
	var cfg linkConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return view.HeadDirective{
		Kind:  "link",
		Key:   encodeKeyPair(rel, safe),
		Value: encodeFields(cfg.mimeType, cfg.title, cfg.hreflang, cfg.media, cfg.sizes),
	}
}

// MetaMedia sets a <meta name="..." content="..." media="..."> directive. It
// is keyed by name and media, so two theme-color metas can coexist, one for
// each color scheme. With an empty media it is the same tag as Meta.
func MetaMedia(name, content, media string) view.Item {
	if media == "" {
		return Meta(name, content)
	}
	return view.HeadDirective{
		Kind:  "metaMedia",
		Key:   encodeKeyPair(name, media),
		Value: content,
	}
}

// LinkTag describes a collected <link> directive from Link.
type LinkTag struct {
	Rel      string
	Href     string
	Type     string
	Title    string
	Hreflang string
	Media    string
	Sizes    string
}

// MetaMediaTag describes a collected <meta> directive from MetaMedia.
type MetaMediaTag struct {
	Name    string
	Content string
	Media   string
}

// linkKey is the dedup key of a Link: its rel and href.
type linkKey struct {
	rel  string
	href string
}

// metaMediaKey is the dedup key of a MetaMedia: its name and media query.
type metaMediaKey struct {
	name  string
	media string
}

// encodeKeyPair joins two strings into one directive Key. NUL bytes are
// removed first, so the separator cannot be forged by a field.
func encodeKeyPair(a, b string) string {
	return cleanPreloadField(a) + "\x00" + cleanPreloadField(b)
}

// decodeKeyPair splits a Key built by encodeKeyPair.
func decodeKeyPair(k string) (string, string) {
	parts := strings.SplitN(k, "\x00", 2)
	if len(parts) < 2 {
		return parts[0], ""
	}
	return parts[0], parts[1]
}

// encodeFields joins the optional Link attributes. The field order is fixed
// by the decoder, so an empty field keeps its place.
func encodeFields(fields ...string) string {
	for i, f := range fields {
		fields[i] = cleanPreloadField(f)
	}
	return strings.Join(fields, "\x00")
}

// decodeFields returns exactly n fields of a value built by encodeFields.
func decodeFields(v string, n int) []string {
	out := make([]string, n)
	for i, f := range strings.SplitN(v, "\x00", n) {
		out[i] = f
	}
	return out
}

// addLink records a Link directive. A directive built by hand with Kind
// "link" goes through the same rel allowlist and URL check as Link.
func (c *Collector) addLink(d view.HeadDirective) {
	rel, href := decodeKeyPair(d.Key)
	rel = strings.ToLower(strings.TrimSpace(rel))
	safe, ok := sanitize.URL(href)
	if !allowedLinkRel(rel) || !ok || safe == "" {
		return
	}
	f := decodeFields(d.Value, 5)
	key := linkKey{rel: rel, href: safe}
	if c.links == nil {
		c.links = make(map[linkKey]LinkTag)
	}
	if _, exists := c.links[key]; !exists {
		c.linkOrder = append(c.linkOrder, key)
	}
	c.links[key] = LinkTag{
		Rel:      rel,
		Href:     safe,
		Type:     f[0],
		Title:    f[1],
		Hreflang: f[2],
		Media:    f[3],
		Sizes:    f[4],
	}
}

// addMetaMedia records a MetaMedia directive, deepest-wins per name and media.
func (c *Collector) addMetaMedia(d view.HeadDirective) {
	name, media := decodeKeyPair(d.Key)
	if name == "" {
		return
	}
	if c.metaMedia == nil {
		c.metaMedia = make(map[metaMediaKey]string)
	}
	key := metaMediaKey{name: name, media: media}
	if _, exists := c.metaMedia[key]; !exists {
		c.metaMediaOrder = append(c.metaMediaOrder, key)
	}
	c.metaMedia[key] = d.Value
}

// writeLinks serializes the collected Link tags for SSR.
func (c *Collector) writeLinks(b *strings.Builder) {
	for _, k := range c.linkOrder {
		t := c.links[k]
		b.WriteString(`<link rel="`)
		b.WriteString(html.EscapeString(t.Rel))
		b.WriteString(`" href="`)
		b.WriteString(html.EscapeString(t.Href))
		b.WriteByte('"')
		writeOptionalAttr(b, "type", t.Type)
		writeOptionalAttr(b, "title", t.Title)
		writeOptionalAttr(b, "hreflang", t.Hreflang)
		writeOptionalAttr(b, "media", t.Media)
		writeOptionalAttr(b, "sizes", t.Sizes)
		// data-fw-link marks the node as a head.Link, so the client never
		// matches it when it upserts the head.Alternate with the same hreflang.
		b.WriteString(` data-fw-head data-fw-link>`)
	}
}

// writeMetaMedia serializes the collected MetaMedia tags for SSR. They follow
// the plain metas, so the two never interleave in the output.
func (c *Collector) writeMetaMedia(b *strings.Builder) {
	for _, k := range c.metaMediaOrder {
		b.WriteString(`<meta name="`)
		b.WriteString(html.EscapeString(k.name))
		b.WriteString(`" content="`)
		b.WriteString(html.EscapeString(c.metaMedia[k]))
		b.WriteString(`" media="`)
		b.WriteString(html.EscapeString(k.media))
		b.WriteString(`" data-fw-head>`)
	}
}

// writeOptionalAttr writes ` name="value"` when value is not empty.
func writeOptionalAttr(b *strings.Builder, name, value string) {
	if value == "" {
		return
	}
	b.WriteByte(' ')
	b.WriteString(name)
	b.WriteString(`="`)
	b.WriteString(html.EscapeString(value))
	b.WriteByte('"')
}

// linkTags returns the collected Link tags in insertion order.
func (c *Collector) linkTags() []LinkTag {
	if len(c.linkOrder) == 0 {
		return nil
	}
	out := make([]LinkTag, 0, len(c.linkOrder))
	for _, k := range c.linkOrder {
		out = append(out, c.links[k])
	}
	return out
}

// metaMediaTags returns the collected MetaMedia tags in insertion order.
func (c *Collector) metaMediaTags() []MetaMediaTag {
	if len(c.metaMediaOrder) == 0 {
		return nil
	}
	out := make([]MetaMediaTag, 0, len(c.metaMediaOrder))
	for _, k := range c.metaMediaOrder {
		out = append(out, MetaMediaTag{Name: k.name, Content: c.metaMedia[k], Media: k.media})
	}
	return out
}
