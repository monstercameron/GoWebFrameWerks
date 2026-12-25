package sanitize

import (
	"strings"
)

// Policy configures allowlist HTML sanitization.
//
// Naming an attribute in AllowedAttrs lets it through, and its value is
// escaped. A policy built as a literal passes every allowed attribute through
// unchanged, so existing policies keep their behaviour. Only ProsePolicy adds
// value rules, and Clone and With keep them:
//   - id values must match [A-Za-z0-9_:-]+, and any other id is dropped.
//   - class tokens must start with one of classPrefixes, when it is set.
//     A nil slice leaves class unrestricted. A non-nil, empty slice allows
//     no class tokens at all.
type Policy struct {
	AllowedTags  map[string]bool
	AllowedAttrs map[string]bool

	// restrictID applies the id charset rule. Set only by ProsePolicy.
	restrictID bool
	// allowTaskCheckbox permits read-only GFM task-list checkboxes
	// (<input type="checkbox"[ checked=""] disabled="">) without adding
	// input to AllowedTags. Set only by ProsePolicy.
	allowTaskCheckbox bool
	// classPrefixes is nil for an unrestricted class attribute.
	classPrefixes []string
}

// Clone returns a deep copy of p. Changing the maps or rules of the copy never
// changes p, and the reverse holds too. A nil map stays nil, so HTML still
// falls back to DefaultPolicy for a zero Policy.
func (p Policy) Clone() Policy {
	return Policy{
		AllowedTags:       cloneSet(p.AllowedTags),
		AllowedAttrs:      cloneSet(p.AllowedAttrs),
		restrictID:        p.restrictID,
		allowTaskCheckbox: p.allowTaskCheckbox,
		classPrefixes:     cloneStrings(p.classPrefixes),
	}
}

// With returns a copy of p that also allows the given tags and attributes.
// Names are lowercased, as the sanitizer matches them that way, and p is not
// changed. Extend DefaultPolicy or ProsePolicy with With rather than copying
// their maps by hand. On a zero Policy, With creates both maps, so only the
// names given are allowed afterwards. Dangerous names stay blocked whatever
// they are: on* and srcdoc are rejected, style is always dropped, and
// script, iframe and the other forbidden tags are never emitted.
func (p Policy) With(tags, attrs []string) Policy {
	out := p.Clone()
	if out.AllowedTags == nil {
		out.AllowedTags = make(map[string]bool, len(tags))
	}
	if out.AllowedAttrs == nil {
		out.AllowedAttrs = make(map[string]bool, len(attrs))
	}
	for _, tag := range tags {
		out.AllowedTags[strings.ToLower(tag)] = true
	}
	for _, attr := range attrs {
		out.AllowedAttrs[strings.ToLower(attr)] = true
	}
	return out
}

func cloneSet(m map[string]bool) map[string]bool {
	if m == nil {
		return nil
	}
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	return append(make([]string, 0, len(s)), s...)
}

// DefaultPolicy returns a strict safe allowlist policy for prose/rich text.
// Its tags and attributes are fixed; use ProsePolicy or With for more.
func DefaultPolicy() Policy {
	return Policy{
		AllowedTags: map[string]bool{
			"p": true, "br": true, "hr": true, "b": true, "i": true, "strong": true, "em": true,
			"u": true, "s": true, "code": true, "pre": true, "blockquote": true, "mark": true, "small": true,
			"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
			"ul": true, "ol": true, "li": true, "a": true, "span": true, "div": true,
			"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "th": true, "td": true,
			"img": true,
		},
		AllowedAttrs: map[string]bool{
			"href": true, "src": true, "srcset": true, "alt": true, "title": true, "rel": true, "target": true,
			"colspan": true, "rowspan": true, "width": true, "height": true,
		},
	}
}

// ProsePolicy returns the allowlist for long-form rich text, such as HTML that a
// Markdown renderer produced from author content. It is DefaultPolicy plus the
// elements and attributes Markdown output needs, which DefaultPolicy drops:
//
//   - Tags: del, sup, sub, kbd, abbr, figure, figcaption, caption, dl, dt, dd,
//     details, summary, picture, source.
//   - Attributes: id, class, loading and decoding (lazy images), start and
//     reversed (ordered lists), align (table cells), datetime, cite (a URL,
//     sanitized like href), lang, sizes, media, type, and open (details).
//   - id values must match [A-Za-z0-9_:-]+. Anything else drops the attribute.
//     The colon is allowed because goldmark's footnote ids ("fn:1",
//     "fnref:1") contain it, and dropping it would break footnote links.
//   - class tokens must start with language-, lang- or footnote, and may
//     contain only [A-Za-z0-9_+#-]. Other tokens are removed, and the
//     attribute goes when none remain, so highlighters get language-go and
//     language-c++ while arbitrary class names are stripped.
//   - srcset on img and source is sanitized candidate by candidate: a
//     candidate whose URL is unsafe is dropped and the rest are kept.
//
// DOM clobbering: an id also becomes a named property of window and document,
// so an element with id "config" answers window.config when the page never
// declared that global. The policy does not namespace ids, because
// prefixing them would break heading anchors and footnote fragments. Do not
// rely on undeclared globals in a page that renders untrusted HTML. name is
// never allowed, so forms cannot be clobbered through their controls.
func ProsePolicy() Policy {
	p := DefaultPolicy().With(
		[]string{
			"del", "sup", "sub", "kbd", "abbr", "figure", "figcaption", "caption",
			"dl", "dt", "dd", "details", "summary", "picture", "source",
		},
		[]string{
			"id", "class", "loading", "decoding", "start", "reversed", "align",
			"datetime", "cite", "lang", "sizes", "media", "type", "open",
		},
	)
	p.restrictID = true
	p.allowTaskCheckbox = true
	p.classPrefixes = []string{"language-", "lang-", "footnote"}
	return p
}

func isVoidTag(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "frame", "hr",
		"img", "input", "link", "meta", "param", "source", "track", "wbr":
		return true
	default:
		return false
	}
}

// isForbiddenTag reports tags that are never permitted in sanitize.HTML even if
// listed in a custom Policy.AllowedTags. Void tags in this set drop only the
// tag; raw-text and container tags drop their entire body until the matching
// closing tag.
func isForbiddenTag(tag string) bool {
	switch tag {
	case "script", "style", "iframe", "object", "embed",
		"applet", "base", "meta", "frame", "frameset",
		"svg", "math", "template", "textarea", "title",
		"noscript", "xmp", "noembed", "noframes", "plaintext":
		return true
	default:
		return false
	}
}

// isRawTextTag reports HTML5 script-data, RAWTEXT, RCDATA, and PLAINTEXT
// elements whose contents are parsed as raw text until their matching closing
// tag (or EOF for plaintext), preventing nested tags/quotes from confusing
// sanitization.
func isRawTextTag(tag string) bool {
	switch tag {
	case "script", "style", "textarea", "title",
		"xmp", "iframe", "noembed", "noframes", "plaintext":
		return true
	default:
		return false
	}
}
