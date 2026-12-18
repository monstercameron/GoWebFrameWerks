// Package head provides reactive and SSR document <head> directives
// (Title, TitleTemplate, BindTitle, Meta, Property, Canonical, JSONLD)
// and a deepest-wins Collector for SSR pass-1 head synthesis.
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

// Snapshot is an immutable point-in-time copy of collected <head> directives.
type Snapshot struct {
	Title         string
	TitleTemplate string
	Meta          map[string]string
	Property      map[string]string
	Canonical     string
	JSONLD        []string
}

// Collector accumulates view.HeadDirective values in RootLayout -> NestedLayout -> Page
// order, applying deepest-wins merge semantics per key.
type Collector struct {
	title         string
	titleTemplate string
	meta          map[string]string
	metaOrder     []string
	prop          map[string]string
	propOrder     []string
	canonical     string
	jsonld        []string
}

// NewCollector creates a new empty Collector.
func NewCollector() *Collector {
	return &Collector{
		meta: make(map[string]string),
		prop: make(map[string]string),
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
	case "jsonld":
		if d.Value != "" {
			c.jsonld = append(c.jsonld, escapeJSONLD(d.Value))
		}
	}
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
		b.WriteString("<title>")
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
		JSONLD:        jsonld,
	}
}
