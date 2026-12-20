package h

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func strAttr(name, val string) Item {
	return view.Attr{Name: name, Value: val, Set: true}
}

func urlAttr(name, raw string) Item {
	safe, _ := sanitize.URL(raw)
	return view.Attr{Name: name, Value: safe, Set: true}
}

func boolAttr(name string, on bool) Item {
	return view.Attr{Name: name, Bool: true, Set: on}
}

func bindBoolAttr(name string, fn rx.Getter[bool]) Item {
	if fn == nil {
		return nil
	}
	return view.DynamicBoolAttr{
		Name: name,
		Eval: func(tok view.TrackToken) bool {
			return fn(toTrack(tok))
		},
	}
}

func normalizeAttrName(name string) string {
	trimmed := strings.TrimSpace(name)
	hasCtrl := false
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			hasCtrl = true
			break
		}
	}
	if !hasCtrl {
		return strings.ToLower(trimmed)
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c >= 0x20 && c != 0x7f {
			b.WriteByte(c)
		}
	}
	return strings.ToLower(b.String())
}

func isValidAttrName(name string) bool {
	if len(name) == 0 {
		return false
	}
	c0 := name[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || c0 == '_' || c0 == ':') {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '_' && c != '.' && c != ':' && c != '-' {
			return false
		}
	}
	return true
}

func rejectBlockedAttr(name string) bool {
	if isValidAttrName(name) && !sanitize.IsBlockedAttr(name) && normalizeAttrName(name) != "style" {
		return false
	}
	if !isProduction {
		panic(errcode.New(errcode.SecUnsafeAttr, "", nil))
	}
	return true
}

func isSVGAnimAttr(normName string) bool {
	switch normName {
	case "values", "to", "from", "by":
		return true
	default:
		return false
	}
}

func hasUnsafeAnimScheme(candidate string) bool {
	// Cap normalization to 11 bytes (len("javascript:")) on the stack so
	// arbitrarily large untrusted attribute values cannot trigger large allocations.
	var buf [11]byte
	n := 0
	for i := 0; i < len(candidate) && n < len(buf); i++ {
		c := candidate[i]
		if c < 0x20 || c == 0x7f {
			continue
		}
		if n == 0 && c == ' ' {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[n] = c
		n++
	}
	s := string(buf[:n])
	return strings.HasPrefix(s, "javascript:") ||
		strings.HasPrefix(s, "vbscript:") ||
		strings.HasPrefix(s, "data:")
}

func sanitizeSVGAnimValue(normName, val string) string {
	// SMIL `values` lists are semicolon-delimited keyframes; sanitize each
	// item independently so an unsafe leading entry is neutralized without
	// discarding valid subsequent keyframes.
	if normName == "values" && strings.ContainsRune(val, ';') {
		parts := strings.Split(val, ";")
		changed := false
		for i, p := range parts {
			if hasUnsafeAnimScheme(p) {
				parts[i] = "about:blank"
				changed = true
			}
		}
		if !changed {
			return val
		}
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		return strings.Join(parts, "; ")
	}
	if hasUnsafeAnimScheme(val) {
		return "about:blank"
	}
	return val
}

// ID sets the id attribute.
func ID(v string) Item { return strAttr("id", v) }

// Type sets the type attribute.
func Type(v string) Item { return strAttr("type", v) }

// Href sets the href attribute after sanitizing the URL protocol.
func Href(v string) Item { return urlAttr("href", v) }

// Src sets the src attribute after sanitizing the URL protocol.
func Src(v string) Item { return urlAttr("src", v) }

// Srcset sets the srcset attribute after sanitizing each candidate URL via sanitize.Srcset.
func Srcset(v string) Item { return strAttr("srcset", sanitize.Srcset(v)) }

// Action sets the action attribute after sanitizing the URL protocol.
func Action(v string) Item { return urlAttr("action", v) }

// FormAction sets the formaction attribute after sanitizing the URL protocol.
func FormAction(v string) Item { return urlAttr("formaction", v) }

// Poster sets the poster attribute after sanitizing the URL protocol.
func Poster(v string) Item { return urlAttr("poster", v) }

// Cite sets the cite attribute after sanitizing the URL protocol.
func Cite(v string) Item { return urlAttr("cite", v) }

// UnsafeURL sets a URL attribute bypassing protocol sanitization.
// Audited by `fw vet`; still rejects blocked on*/srcdoc attributes.
func UnsafeURL(attr, raw string) Item {
	if rejectBlockedAttr(attr) {
		return nil
	}
	return view.Attr{Name: attr, Value: raw, Set: true, BypassURLSanitize: true}
}

// Alt sets the alt attribute.
func Alt(v string) Item { return strAttr("alt", v) }

// Name sets the name attribute.
func Name(v string) Item { return strAttr("name", v) }

// HtmlFor sets the for attribute (named HtmlFor to avoid colliding with h.For).
func HtmlFor(v string) Item { return strAttr("for", v) }

// Value sets the static value attribute.
func Value(v string) Item { return strAttr("value", v) }

// Placeholder sets the placeholder attribute.
func Placeholder(v string) Item { return strAttr("placeholder", v) }

// Role sets the ARIA role attribute.
func Role(v string) Item { return strAttr("role", v) }

// TabIndex sets the tabindex attribute.
func TabIndex(v int) Item { return strAttr("tabindex", strconv.Itoa(v)) }

// TestID sets the data-testid attribute.
func TestID(v string) Item { return strAttr("data-testid", v) }

func isValidAttrSuffix(suffix string) bool {
	if len(suffix) == 0 {
		return false
	}
	for i := 0; i < len(suffix); i++ {
		c := suffix[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '_' && c != '.' && c != ':' && c != '-' {
			return false
		}
	}
	return true
}

// Aria sets an aria-<k> attribute.
func Aria(k, v string) Item {
	switch k {
	case "hidden", "aria-hidden":
		return strAttr("aria-hidden", v)
	case "label", "aria-label":
		return strAttr("aria-label", v)
	case "selected", "aria-selected":
		return strAttr("aria-selected", v)
	case "expanded", "aria-expanded":
		return strAttr("aria-expanded", v)
	case "controls", "aria-controls":
		return strAttr("aria-controls", v)
	case "current", "aria-current":
		return strAttr("aria-current", v)
	case "live", "aria-live":
		return strAttr("aria-live", v)
	case "disabled", "aria-disabled":
		return strAttr("aria-disabled", v)
	case "pressed", "aria-pressed":
		return strAttr("aria-pressed", v)
	case "describedby", "aria-describedby":
		return strAttr("aria-describedby", v)
	}
	suffix := strings.TrimPrefix(k, "aria-")
	if !isValidAttrSuffix(suffix) {
		if !isProduction {
			panic(errcode.New(errcode.SecUnsafeAttr, "", nil))
		}
		return nil
	}
	if len(suffix) == len(k) {
		return strAttr("aria-"+suffix, v)
	}
	return strAttr(k, v)
}

// dataValue lists the exact (not ~-approximated) scalar types DataValue accepts.
// Exact types keep the type switch in DataValue total over the constraint.
type dataValue interface {
	string | bool | int | int8 | int16 | int32 | int64 |
		uint | uint8 | uint16 | uint32 | uint64 | float32 | float64
}

// Data sets a data-<k> attribute.
func Data(k, v string) Item { return dataString(k, v) }

// DataValue sets a data-<k> attribute to the textual form of v: strings are
// used as-is, booleans as "true"/"false", integers in decimal, and floats in
// the shortest 'g' form that round-trips. It accepts the same key rules as Data.
func DataValue[T dataValue](k string, v T) Item {
	var value string
	switch n := any(v).(type) {
	case string:
		value = n
	case bool:
		value = strconv.FormatBool(n)
	case int:
		value = strconv.Itoa(n)
	case int8:
		value = strconv.FormatInt(int64(n), 10)
	case int16:
		value = strconv.FormatInt(int64(n), 10)
	case int32:
		value = strconv.FormatInt(int64(n), 10)
	case int64:
		value = strconv.FormatInt(n, 10)
	case uint:
		value = strconv.FormatUint(uint64(n), 10)
	case uint8:
		value = strconv.FormatUint(uint64(n), 10)
	case uint16:
		value = strconv.FormatUint(uint64(n), 10)
	case uint32:
		value = strconv.FormatUint(uint64(n), 10)
	case uint64:
		value = strconv.FormatUint(n, 10)
	case float32:
		value = strconv.FormatFloat(float64(n), 'g', -1, 32)
	case float64:
		value = strconv.FormatFloat(n, 'g', -1, 64)
	}
	return dataString(k, value)
}

func dataString(k, v string) Item {
	suffix := strings.TrimPrefix(k, "data-")
	if !isValidAttrSuffix(suffix) {
		if !isProduction {
			panic(errcode.New(errcode.SecUnsafeAttr, "", nil))
		}
		return nil
	}
	if len(suffix) == len(k) {
		return strAttr("data-"+suffix, v)
	}
	return strAttr(k, v)
}

// Attr sets an arbitrary HTML/SVG attribute, blocking on*/srcdoc/style and
// sanitizing URL, srcset, and SVG animation value attributes automatically.
func Attr(k, v string) Item {
	if rejectBlockedAttr(k) {
		return nil
	}
	norm := normalizeAttrName(k)
	if norm == "srcset" {
		return strAttr(k, sanitize.Srcset(v))
	}
	if sanitize.IsURLAttr(norm) {
		return urlAttr(k, v)
	}
	if isSVGAnimAttr(norm) {
		return strAttr(k, sanitizeSVGAnimValue(norm, v))
	}
	return strAttr(k, v)
}

// BindAttr reactively binds a string attribute, blocking on*/srcdoc/style and
// sanitizing URL, srcset, and SVG animation value attributes automatically.
// An empty string from fn removes the attribute on the server, in testkit and
// on the client, so a bound attribute cannot hold an empty value (for example
// alt="" on a decorative image). Static h.Alt("") and h.Attr keep alt="".
func BindAttr(k string, fn rx.Getter[string]) Item {
	return bindAttr(k, fn, false)
}

// BindEmptyAttr reactively binds a string attribute and preserves it when the
// bound value is empty. Attribute blocking and sanitization match BindAttr.
func BindEmptyAttr(k string, fn rx.Getter[string]) Item {
	return bindAttr(k, fn, true)
}

func bindAttr(k string, fn rx.Getter[string], keepEmpty bool) Item {
	if k == "class" {
		if fn == nil {
			return nil
		}
		return view.DynamicAttr{
			Name:      "class",
			KeepEmpty: keepEmpty,
			Eval: func(tok view.TrackToken) string {
				return fn(toTrack(tok))
			},
		}
	}
	if rejectBlockedAttr(k) {
		return nil
	}
	if fn == nil {
		return nil
	}
	norm := normalizeAttrName(k)
	if norm == "srcset" {
		return view.DynamicAttr{
			Name:      k,
			KeepEmpty: keepEmpty,
			Eval: func(tok view.TrackToken) string {
				return sanitize.Srcset(fn(toTrack(tok)))
			},
		}
	}
	if sanitize.IsURLAttr(norm) {
		return view.DynamicAttr{
			Name:      k,
			KeepEmpty: keepEmpty,
			Eval: func(tok view.TrackToken) string {
				safe, _ := sanitize.URL(fn(toTrack(tok)))
				return safe
			},
		}
	}
	if isSVGAnimAttr(norm) {
		return view.DynamicAttr{
			Name:      k,
			KeepEmpty: keepEmpty,
			Eval: func(tok view.TrackToken) string {
				return sanitizeSVGAnimValue(norm, fn(toTrack(tok)))
			},
		}
	}
	return view.DynamicAttr{
		Name:      k,
		KeepEmpty: keepEmpty,
		Eval: func(tok view.TrackToken) string {
			return fn(toTrack(tok))
		},
	}
}

// BindBoolAttr reactively toggles a boolean attribute, blocking on*/srcdoc.
func BindBoolAttr(k string, fn rx.Getter[bool]) Item {
	if rejectBlockedAttr(k) {
		return nil
	}
	return bindBoolAttr(k, fn)
}

// Rel sets the rel attribute.
func Rel(v string) Item { return strAttr("rel", v) }

// Target sets the target attribute.
func Target(v string) Item { return strAttr("target", v) }

// Lang sets the lang attribute.
func Lang(v string) Item { return strAttr("lang", v) }

// Dir sets the dir attribute.
func Dir(v string) Item { return strAttr("dir", v) }

// Charset sets the charset attribute.
func Charset(v string) Item { return strAttr("charset", v) }

// Content sets the content attribute.
func Content(v string) Item { return strAttr("content", v) }

// CrossOrigin sets the crossorigin attribute.
func CrossOrigin(v string) Item { return strAttr("crossorigin", v) }

// As sets the as attribute.
func As(v string) Item { return strAttr("as", v) }

// Nonce sets the CSP nonce attribute.
func Nonce(v string) Item { return strAttr("nonce", v) }

// Width sets the width attribute.
func Width(v string) Item { return strAttr("width", v) }

// Height sets the height attribute.
func Height(v string) Item { return strAttr("height", v) }

// ViewBox sets the SVG viewBox attribute with exact camelCase preservation.
func ViewBox(v string) Item { return strAttr("viewBox", v) }

// D sets the SVG path d attribute.
func D(v string) Item { return strAttr("d", v) }

// Fill sets the SVG fill attribute.
func Fill(v string) Item { return strAttr("fill", v) }

// Stroke sets the SVG stroke attribute.
func Stroke(v string) Item { return strAttr("stroke", v) }

// StrokeWidth sets the SVG stroke-width attribute.
func StrokeWidth(v string) Item { return strAttr("stroke-width", v) }

// CX sets the SVG cx attribute.
func CX(v string) Item { return strAttr("cx", v) }

// CY sets the SVG cy attribute.
func CY(v string) Item { return strAttr("cy", v) }

// R sets the SVG r attribute.
func R(v string) Item { return strAttr("r", v) }

// X sets the SVG x attribute.
func X(v string) Item { return strAttr("x", v) }

// Y sets the SVG y attribute.
func Y(v string) Item { return strAttr("y", v) }

// X1 sets the SVG x1 attribute.
func X1(v string) Item { return strAttr("x1", v) }

// Y1 sets the SVG y1 attribute.
func Y1(v string) Item { return strAttr("y1", v) }

// X2 sets the SVG x2 attribute.
func X2(v string) Item { return strAttr("x2", v) }

// Y2 sets the SVG y2 attribute.
func Y2(v string) Item { return strAttr("y2", v) }

// Points sets the SVG points attribute.
func Points(v string) Item { return strAttr("points", v) }

// ColSpan sets the table cell colspan attribute.
func ColSpan(n int) Item { return strAttr("colspan", strconv.Itoa(n)) }

// RowSpan sets the table cell rowspan attribute.
func RowSpan(n int) Item { return strAttr("rowspan", strconv.Itoa(n)) }

// AutoComplete sets the autocomplete attribute.
func AutoComplete(v string) Item { return strAttr("autocomplete", v) }

// TitleAttr sets the title attribute (named TitleAttr to avoid colliding with h.Title element).
func TitleAttr(v string) Item { return strAttr("title", v) }

// Download sets the download attribute.
func Download(v string) Item { return strAttr("download", v) }

// Disabled sets the disabled boolean attribute.
func Disabled(v bool) Item { return boolAttr("disabled", v) }

// DisabledIf reactively toggles the disabled boolean attribute.
func DisabledIf(fn rx.Getter[bool]) Item { return bindBoolAttr("disabled", fn) }

// Checked sets the checked boolean attribute.
func Checked(v bool) Item { return boolAttr("checked", v) }

// CheckedIf reactively toggles the checked boolean attribute.
func CheckedIf(fn rx.Getter[bool]) Item { return bindBoolAttr("checked", fn) }

// Selected sets the selected boolean attribute.
func Selected(v bool) Item { return boolAttr("selected", v) }

// SelectedIf reactively toggles the selected boolean attribute.
func SelectedIf(fn rx.Getter[bool]) Item { return bindBoolAttr("selected", fn) }

// ReadOnly sets the readonly boolean attribute.
func ReadOnly(v bool) Item { return boolAttr("readonly", v) }

// ReadOnlyIf reactively toggles the readonly boolean attribute.
func ReadOnlyIf(fn rx.Getter[bool]) Item { return bindBoolAttr("readonly", fn) }

// Required sets the required boolean attribute.
func Required(v bool) Item { return boolAttr("required", v) }

// RequiredIf reactively toggles the required boolean attribute.
func RequiredIf(fn rx.Getter[bool]) Item { return bindBoolAttr("required", fn) }

// Hidden sets the hidden boolean attribute.
func Hidden(v bool) Item { return boolAttr("hidden", v) }

// HiddenIf reactively toggles the hidden boolean attribute.
func HiddenIf(fn rx.Getter[bool]) Item { return bindBoolAttr("hidden", fn) }

// Open sets the open boolean attribute.
func Open(v bool) Item { return boolAttr("open", v) }

// OpenIf reactively toggles the open boolean attribute.
func OpenIf(fn rx.Getter[bool]) Item { return bindBoolAttr("open", fn) }

// Multiple sets the multiple boolean attribute.
func Multiple(v bool) Item { return boolAttr("multiple", v) }

// MultipleIf reactively toggles the multiple boolean attribute.
func MultipleIf(fn rx.Getter[bool]) Item { return bindBoolAttr("multiple", fn) }
