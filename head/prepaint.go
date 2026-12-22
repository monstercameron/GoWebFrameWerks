package head

import (
	"html"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// PrePaintOption configures PrePaint.
type PrePaintOption func(*prePaintConfig)

type prePaintConfig struct {
	storageKey string
	cookieName string
	values     []string
	fallback   string
	light      string
	dark       string
	scheme     bool
}

// WithPrePaintStorage makes the pre-paint script read the value from
// localStorage under key. A storage error, such as a blocked storage, is
// treated as no stored value.
func WithPrePaintStorage(key string) PrePaintOption {
	return func(cfg *prePaintConfig) {
		cfg.storageKey = key
	}
}

// WithPrePaintCookie makes the pre-paint script read the value from the cookie
// name. It is used when WithPrePaintStorage is not set.
func WithPrePaintCookie(name string) PrePaintOption {
	return func(cfg *prePaintConfig) {
		cfg.cookieName = name
	}
}

// WithPrePaintValues lists every value the pre-paint script may write. A stored
// value is used only when it equals one of these exactly; anything else is
// ignored. The list is required: without it the directive does nothing.
func WithPrePaintValues(values ...string) PrePaintOption {
	return func(cfg *prePaintConfig) {
		cfg.values = append(cfg.values, values...)
	}
}

// WithPrePaintFallback sets the value used when no stored value is valid and
// no color scheme is configured. It must be one of the WithPrePaintValues.
func WithPrePaintFallback(value string) PrePaintOption {
	return func(cfg *prePaintConfig) {
		cfg.fallback = value
	}
}

// WithPrePaintColorScheme chooses light or dark from prefers-color-scheme when
// no stored value is valid. Both values must be among WithPrePaintValues.
func WithPrePaintColorScheme(light, dark string) PrePaintOption {
	return func(cfg *prePaintConfig) {
		cfg.scheme = true
		cfg.light = light
		cfg.dark = dark
	}
}

// prePaintMaxValue bounds one value written by the pre-paint script.
const prePaintMaxValue = 64

// PrePaint sets attr on the <html> element before the first paint, so a theme
// chosen on the client is applied before the page is drawn. attr is data-*
// (for example "data-theme"), "class" or "color-scheme". The value comes from,
// in order: the stored value (WithPrePaintStorage or WithPrePaintCookie) when it
// is one of WithPrePaintValues; the prefers-color-scheme choice
// (WithPrePaintColorScheme); the WithPrePaintFallback value.
//
// The framework writes the script, with the page's CSP nonce, into the SSR
// document ahead of the styles. The application supplies only the data above,
// never script text. Values are restricted to letters, digits, '-', '_' and
// spaces (no spaces for "class"), and a value that fails that check, or an
// attr other than the three above, is dropped. "class" adds the chosen value
// and removes the other listed values, so the two can be switched.
//
// The script runs once, when the document loads. Hydration does not touch the
// attribute. A PrePaint directive is only read from a page's head, so put it in
// the root layout to cover every route. The CSR shell has no page head, so the
// directive has no effect there. An attr or value that is dropped produces
// an empty directive.
func PrePaint(attr string, opts ...PrePaintOption) view.Item {
	if !prePaintAttrAllowed(attr) {
		return view.HeadDirective{}
	}
	var cfg prePaintConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	values := validPrePaintValues(attr, cfg.values)
	if len(values) == 0 {
		return view.HeadDirective{}
	}
	cfg.fallback = listedValue(values, cfg.fallback)
	if cfg.scheme {
		cfg.light = listedValue(values, cfg.light)
		cfg.dark = listedValue(values, cfg.dark)
		if cfg.light == "" || cfg.dark == "" {
			cfg.scheme = false
		}
	}
	storage, cookie := cleanPreloadField(cfg.storageKey), cleanPreloadField(cfg.cookieName)
	if storage != "" {
		cookie = ""
	}
	scheme := ""
	if cfg.scheme {
		scheme = "1"
	}
	return view.HeadDirective{
		Kind:  "prePaint",
		Key:   attr,
		Value: encodeFields(storage, cookie, scheme, cfg.light, cfg.dark, cfg.fallback, strings.Join(values, "\x01")),
	}
}

// prePaintAttrAllowed reports whether the pre-paint script may set attr.
func prePaintAttrAllowed(attr string) bool {
	if attr == "class" || attr == "color-scheme" {
		return true
	}
	rest, ok := strings.CutPrefix(attr, "data-")
	if !ok || rest == "" {
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// validPrePaintValues returns the listed values that the script may write,
// without duplicates and in their listed order.
func validPrePaintValues(attr string, in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !prePaintValueOK(attr, v) || listedValue(out, v) != "" {
			continue
		}
		out = append(out, v)
	}
	return out
}

// prePaintValueOK reports whether v is a value the script may write to attr.
func prePaintValueOK(attr, v string) bool {
	if v == "" || len(v) > prePaintMaxValue {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		case c == ' ' && attr != "class":
		default:
			return false
		}
	}
	return true
}

// listedValue returns v when it is one of list, and "" otherwise.
func listedValue(list []string, v string) string {
	for _, s := range list {
		if s == v && v != "" {
			return v
		}
	}
	return ""
}

// prePaintSpec is one decoded PrePaint directive.
type prePaintSpec struct {
	attr     string
	storage  string
	cookie   string
	scheme   bool
	light    string
	dark     string
	fallback string
	values   []string
}

// addPrePaint records a PrePaint directive. Two directives for the same
// attribute are one: the deeper one wins.
func (c *Collector) addPrePaint(d view.HeadDirective) {
	if !prePaintAttrAllowed(d.Key) {
		return
	}
	f := decodeFields(d.Value, 7)
	spec := prePaintSpec{
		attr:     d.Key,
		storage:  f[0],
		cookie:   f[1],
		scheme:   f[2] == "1",
		light:    f[3],
		dark:     f[4],
		fallback: f[5],
	}
	if f[6] != "" {
		spec.values = strings.Split(f[6], "\x01")
	}
	if len(validPrePaintValues(d.Key, spec.values)) == 0 {
		return
	}
	if c.prePaints == nil {
		c.prePaints = make(map[string]prePaintSpec)
	}
	if _, exists := c.prePaints[d.Key]; !exists {
		c.prePaintOrder = append(c.prePaintOrder, d.Key)
	}
	c.prePaints[d.Key] = spec
}

// RenderPrePaint returns the one <script> that applies the page's PrePaint
// directives before the first paint, with nonce as its CSP nonce. It returns ""
// when the page has no PrePaint directive. The script text is fixed; the
// directives appear only as JSON data, escaped the same way as JSON-LD.
func (c *Collector) RenderPrePaint(nonce string) string {
	if c == nil || len(c.prePaintOrder) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<script`)
	if nonce != "" {
		b.WriteString(` nonce="`)
		b.WriteString(html.EscapeString(nonce))
		b.WriteByte('"')
	}
	b.WriteByte('>')
	b.WriteString(prePaintScript)
	b.WriteString(escapeJSONLD(c.prePaintJSON()))
	b.WriteString(`);</script>`)
	return b.String()
}

// prePaintJSON encodes the collected directives as the argument of prePaintScript.
func (c *Collector) prePaintJSON() string {
	var b strings.Builder
	b.WriteByte('[')
	for i, attr := range c.prePaintOrder {
		s := c.prePaints[attr]
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"a":`)
		writeJSONString(&b, s.attr)
		b.WriteString(`,"s":`)
		writeJSONString(&b, s.storage)
		b.WriteString(`,"c":`)
		writeJSONString(&b, s.cookie)
		b.WriteString(`,"p":`)
		if s.scheme {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
		b.WriteString(`,"l":`)
		writeJSONString(&b, s.light)
		b.WriteString(`,"d":`)
		writeJSONString(&b, s.dark)
		b.WriteString(`,"f":`)
		writeJSONString(&b, s.fallback)
		b.WriteString(`,"v":[`)
		for j, v := range s.values {
			if j > 0 {
				b.WriteByte(',')
			}
			writeJSONString(&b, v)
		}
		b.WriteString("]}")
	}
	b.WriteByte(']')
	return b.String()
}

// writeJSONString writes s as a JSON string literal. Only the characters JSON
// requires are escaped here; escapeJSONLD then covers the script-context ones.
func writeJSONString(b *strings.Builder, s string) {
	const hex = "0123456789abcdef"
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
}

// prePaintScript applies every directive in the array it is called with. It
// reads only what the data names, validates stored values against the listed
// values, and never evaluates anything. Each step is wrapped so a throwing
// storage, cookie or matchMedia call leaves the attribute at its fallback.
const prePaintScript = `(function(list){var root=document.documentElement;` +
	`for(var n=0;n<list.length;n++){(function(c){var a=c.v,i,val=null,ok=function(x){` +
	`for(var j=0;j<a.length;j++){if(a[j]===x){return true}}return false};` +
	`try{if(c.s){val=window.localStorage.getItem(c.s)}else if(c.c){` +
	`var pre=c.c+"=",parts=document.cookie.split(";");` +
	`for(i=0;i<parts.length;i++){var p=parts[i].replace(/^ +/,"");` +
	`if(p.indexOf(pre)===0){val=decodeURIComponent(p.substring(pre.length));break}}}}catch(e){val=null}` +
	`if(!ok(val)){val=null;` +
	`if(c.p){try{val=window.matchMedia("(prefers-color-scheme: dark)").matches?c.d:c.l}catch(e){val=null}}` +
	`if(!ok(val)){val=c.f}}` +
	`if(!ok(val)){return}` +
	`try{if(c.a==="class"){for(i=0;i<a.length;i++){root.classList.remove(a[i])}root.classList.add(val)}` +
	`else{root.setAttribute(c.a,val)}}catch(e){}` +
	`})(list[n])}})(`
