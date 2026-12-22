package h

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// IFrameOpts describes an embedded frame for IFrame. Every field is validated;
// see IFrame for the rules.
type IFrameOpts struct {
	// Src is the absolute http or https URL to embed. It must name an origin
	// listed in Origins.
	Src string
	// Origins lists the origins Src may use, for example
	// "https://www.youtube-nocookie.com". Each entry is scheme, host and
	// optional port with no path, query, fragment or userinfo.
	Origins []string
	// Title is the accessible name of the frame. It is required.
	Title string
	// Allow lists the Permissions Policy features the frame may use, such as
	// "autoplay" or "fullscreen". Only the known feature names are accepted.
	Allow []string
	// Sandbox lists the sandbox permissions. A nil or empty list emits the
	// most restrictive sandbox="" attribute. Only the known tokens are accepted.
	Sandbox []string
	// ReferrerPolicy sets referrerpolicy. Empty means
	// "strict-origin-when-cross-origin".
	ReferrerPolicy string
	// Loading sets loading to "lazy" or "eager". Empty means "lazy".
	Loading string
}

// iframeSandboxTokens lists the sandbox tokens the HTML standard defines.
var iframeSandboxTokens = map[string]bool{
	"allow-downloads":                          true,
	"allow-forms":                              true,
	"allow-modals":                             true,
	"allow-orientation-lock":                   true,
	"allow-pointer-lock":                       true,
	"allow-popups":                             true,
	"allow-popups-to-escape-sandbox":           true,
	"allow-presentation":                       true,
	"allow-same-origin":                        true,
	"allow-scripts":                            true,
	"allow-storage-access-by-user-activation":  true,
	"allow-top-navigation":                     true,
	"allow-top-navigation-by-user-activation":  true,
	"allow-top-navigation-to-custom-protocols": true,
}

// iframeAllowFeatures lists the Permissions Policy features an allow attribute
// may name here. Add a feature when a real embed needs it.
var iframeAllowFeatures = map[string]bool{
	"accelerometer":             true,
	"autoplay":                  true,
	"camera":                    true,
	"clipboard-read":            true,
	"clipboard-write":           true,
	"display-capture":           true,
	"encrypted-media":           true,
	"fullscreen":                true,
	"gamepad":                   true,
	"geolocation":               true,
	"gyroscope":                 true,
	"magnetometer":              true,
	"microphone":                true,
	"midi":                      true,
	"payment":                   true,
	"picture-in-picture":        true,
	"publickey-credentials-get": true,
	"screen-wake-lock":          true,
	"serial":                    true,
	"usb":                       true,
	"web-share":                 true,
	"xr-spatial-tracking":       true,
}

// iframeReferrerPolicies lists the referrerpolicy values the HTML standard defines.
var iframeReferrerPolicies = map[string]bool{
	"no-referrer":                     true,
	"no-referrer-when-downgrade":      true,
	"origin":                          true,
	"origin-when-cross-origin":        true,
	"same-origin":                     true,
	"strict-origin":                   true,
	"strict-origin-when-cross-origin": true,
	"unsafe-url":                      true,
}

// iframeOwnedAttrs are attributes IFrame sets from IFrameOpts. Caller items
// may not set them, because the generic attribute path would otherwise replace
// the checked value. The list is matched after normalizeAttrName.
var iframeOwnedAttrs = map[string]bool{
	"src":             true,
	"srcdoc":          true,
	"sandbox":         true,
	"allow":           true,
	"allowfullscreen": true,
	"csp":             true,
	"credentialless":  true,
	"referrerpolicy":  true,
	"loading":         true,
	"title":           true,
}

// IFrame builds a typed, allow-listed <iframe> for an embed such as a video
// player, a map or a sandboxed preview. It is the supported way to put a frame
// on a page: h.Elem refuses "iframe", and h.RawHTML needs sanitize.TrustedHTML.
//
// The frame is rendered only when all of these hold:
//   - Src passes sanitize.URL unchanged and is an absolute http or https URL.
//     Relative, protocol-relative, scheme-less, data:, javascript:, about: and
//     blob: URLs are rejected, as are backslashes, control characters and
//     whitespace. Origin matching needs an absolute URL.
//   - The scheme, host and port of Src equal the scheme, host and port of one
//     of Origins. The comparison is on the parsed parts, not on a string
//     prefix, so https://good.com.evil.com and https://good.com@evil.com do not
//     match https://good.com. Userinfo, percent-encoded hosts and IPv6 literals
//     are rejected outright. The default port of the scheme is implied, so
//     https://good.com:443 matches https://good.com.
//   - Title is not empty.
//   - Sandbox and Allow hold only the known tokens, and ReferrerPolicy and
//     Loading hold only the known values.
//   - No extra item sets src, srcdoc or any attribute in IFrameOpts. An item
//     that does is rejected, so a generic attribute cannot override the checked
//     values.
//
// Otherwise a dev build panics with an FW-* code (FW-SEC-UNSAFE-URL for Src
// and its origin, FW-SEC-UNSAFE-ATTR for srcdoc or src in an extra item,
// FW-IFRAME-INVALID for the rest), and a production build renders nothing.
//
// Items after opts are applied to the frame like any element's items, so
// h.ID, h.TestID, h.On("load", ...) and h.Ref all work in SSR, client mount and
// hydration alike. A server-rendered frame that loads before Wasm boots fires
// its load event before hydration attaches the handler, so the handler sees it
// only when the page uses the boot replay (app.BootReplayScript with
// app.OnMountReplayBootEvents). A lazy frame is no exception: the browser starts
// it up to a few thousand pixels ahead of the viewport. Frames that load after
// hydration, or that the client mounts, deliver load without the replay.
//
// Sandbox has no default allow-list. A frame that needs scripts usually lists
// allow-scripts; combining allow-scripts with allow-same-origin lets the
// embedded document remove its own sandbox, so pair them only for embeds you
// trust.
func IFrame(opts IFrameOpts, items ...Item) Node {
	origins, ok := parseIFrameOrigins(opts.Origins)
	if !ok {
		return iframeFail(errcode.IFrameInvalid, "h.IFrame: Origins must be absolute http or https origins with no path, query, fragment or userinfo")
	}
	src, ok := iframeSrc(opts.Src)
	if !ok {
		return iframeFail(errcode.SecUnsafeURL, "h.IFrame: Src must be an absolute http or https URL")
	}
	if !iframeOriginAllowed(src, origins) {
		return iframeFail(errcode.SecUnsafeURL, "h.IFrame: Src origin is not in Origins")
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		return iframeFail(errcode.IFrameInvalid, "h.IFrame: Title is required")
	}
	sandbox, ok := iframeTokens(opts.Sandbox, iframeSandboxTokens, " ")
	if !ok {
		return iframeFail(errcode.IFrameInvalid, "h.IFrame: Sandbox holds an unknown token")
	}
	allow, ok := iframeTokens(opts.Allow, iframeAllowFeatures, "; ")
	if !ok {
		return iframeFail(errcode.IFrameInvalid, "h.IFrame: Allow holds an unknown feature")
	}
	referrer := opts.ReferrerPolicy
	if referrer == "" {
		referrer = "strict-origin-when-cross-origin"
	}
	if !iframeReferrerPolicies[referrer] {
		return iframeFail(errcode.IFrameInvalid, "h.IFrame: ReferrerPolicy is not a known value")
	}
	loading := opts.Loading
	switch loading {
	case "":
		loading = "lazy"
	case "lazy", "eager":
	default:
		return iframeFail(errcode.IFrameInvalid, "h.IFrame: Loading must be lazy or eager")
	}

	extra := compactItems(items)
	for _, it := range extra {
		name, ok := iframeAttrName(it)
		if !ok {
			continue
		}
		if !iframeOwnedAttrs[normalizeAttrName(name)] {
			continue
		}
		if n := normalizeAttrName(name); n == "src" || n == "srcdoc" {
			return iframeFail(errcode.SecUnsafeAttr, "h.IFrame: "+name+" cannot be set on the frame; use IFrameOpts")
		}
		return iframeFail(errcode.IFrameInvalid, "h.IFrame: "+name+" is set by IFrameOpts and cannot be set again")
	}

	frame := make([]Item, 0, 7+len(extra))
	frame = append(frame, strAttr("src", src), strAttr("title", title), strAttr("sandbox", sandbox))
	if allow != "" {
		frame = append(frame, strAttr("allow", allow))
	}
	frame = append(frame, strAttr("referrerpolicy", referrer), strAttr("loading", loading))
	frame = append(frame, extra...)
	return elem("iframe", frame...)
}

// iframeFail panics with code in a dev build and renders nothing in production,
// matching how blocked elements and attributes are reported.
func iframeFail(code errcode.Code, msg string) Node {
	if !isProduction {
		panic(errcode.New(code, msg, nil))
	}
	return None()
}

// iframeSrc returns raw when it is an absolute http or https URL that
// sanitize.URL passes unchanged. Anything else is rejected before origin
// matching, so no relative or unusual form reaches the origin check.
func iframeSrc(raw string) (string, bool) {
	if raw == "" || !iframeURLCharsOK(raw) {
		return "", false
	}
	safe, ok := sanitize.URL(raw)
	if !ok || safe != raw {
		return "", false
	}
	if _, ok := parseIFrameOrigin(raw, false); !ok {
		return "", false
	}
	return raw, true
}

// iframeURLCharsOK rejects control characters, spaces, backslashes and non-ASCII
// bytes anywhere in s. A backslash is read as a slash by browsers, so it is
// refused everywhere. Percent signs are allowed here: query strings and paths
// legitimately carry them (origin=https%3A%2F%2F..., Google Maps "pb="). The
// authority is checked separately, where a percent sign can only be a host
// or userinfo trick and fails the host and userinfo checks.
func iframeURLCharsOK(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f || c >= 0x80 || c == '\\' {
			return false
		}
	}
	return true
}

// iframeOrigin is the parsed scheme, host and port of an origin. The port is
// the explicit port or the scheme default, so equal origins compare equal.
type iframeOrigin struct {
	scheme string
	host   string
	port   int
}

// parseIFrameOrigins parses each entry as an origin. It fails on the first
// entry that is not a plain origin, so a typo cannot silently drop an allowed
// origin.
func parseIFrameOrigins(raw []string) ([]iframeOrigin, bool) {
	out := make([]iframeOrigin, 0, len(raw))
	for _, s := range raw {
		if !iframeURLCharsOK(s) {
			return nil, false
		}
		o, ok := parseIFrameOrigin(s, true)
		if !ok {
			return nil, false
		}
		out = append(out, o)
	}
	return out, true
}

// parseIFrameOrigin parses an absolute http or https URL into its origin. Only
// the scheme, host and port are kept. When originOnly is set, a path other than
// "" or "/" is rejected too. The input must already pass iframeURLCharsOK.
//
// The parser is written by hand because net/url pulls in fmt, which the Wasm
// core packages do not import.
func parseIFrameOrigin(raw string, originOnly bool) (iframeOrigin, bool) {
	var o iframeOrigin
	sep := strings.Index(raw, "://")
	if sep <= 0 {
		return o, false
	}
	o.scheme = strings.ToLower(raw[:sep])
	if o.scheme != "https" && o.scheme != "http" {
		return o, false
	}
	rest := raw[sep+3:]
	authEnd := strings.IndexAny(rest, "/?#")
	auth := rest
	tail := ""
	if authEnd >= 0 {
		auth = rest[:authEnd]
		tail = rest[authEnd:]
	}
	if originOnly && tail != "" && tail != "/" {
		return o, false
	}
	// Userinfo ("good.com@evil.com") and IPv6 literals are refused outright:
	// the first is the classic origin-confusion trick, and neither form is
	// needed for a third-party embed.
	if auth == "" || strings.ContainsAny(auth, "@[]") {
		return o, false
	}

	host := auth
	portStr := ""
	if colon := strings.LastIndexByte(auth, ':'); colon >= 0 {
		host = auth[:colon]
		portStr = auth[colon+1:]
		if portStr == "" {
			return o, false
		}
	}
	if strings.ContainsRune(host, ':') || !iframeHostOK(host) {
		return o, false
	}
	o.host = strings.ToLower(host)

	if portStr == "" {
		o.port = 443
		if o.scheme == "http" {
			o.port = 80
		}
		return o, true
	}
	for i := 0; i < len(portStr); i++ {
		if portStr[i] < '0' || portStr[i] > '9' {
			return o, false
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return o, false
	}
	o.port = port
	return o, true
}

// iframeHostOK accepts a dotted ASCII host name whose labels are letters,
// digits and hyphens, with no empty label, so "good.com..", ".good.com" and
// "good..com" are rejected.
func iframeHostOK(host string) bool {
	if host == "" {
		return false
	}
	label := 0
	for i := 0; i < len(host); i++ {
		c := host[i]
		switch {
		case c == '.':
			if label == 0 {
				return false
			}
			label = 0
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-':
			label++
		default:
			return false
		}
	}
	return label > 0
}

// iframeOriginAllowed reports whether src's origin equals one of origins.
func iframeOriginAllowed(src string, origins []iframeOrigin) bool {
	want, ok := parseIFrameOrigin(src, false)
	if !ok {
		return false
	}
	for _, o := range origins {
		if o == want {
			return true
		}
	}
	return false
}

// iframeTokens checks every token in list against known and joins the
// accepted ones with sep, in order and without duplicates. An unknown, empty or
// padded token fails the whole list. An empty list gives "" and ok.
func iframeTokens(list []string, known map[string]bool, sep string) (string, bool) {
	var b strings.Builder
	seen := make(map[string]bool, len(list))
	for _, tok := range list {
		if !known[tok] {
			return "", false
		}
		if seen[tok] {
			continue
		}
		seen[tok] = true
		if b.Len() > 0 {
			b.WriteString(sep)
		}
		b.WriteString(tok)
	}
	return b.String(), true
}

// iframeAttrName returns the attribute name of a plain or dynamic attribute
// item, or false for any other item.
func iframeAttrName(it Item) (string, bool) {
	switch v := it.(type) {
	case view.Attr:
		return v.Name, true
	case view.DynamicAttr:
		return v.Name, true
	case view.DynamicBoolAttr:
		return v.Name, true
	}
	return "", false
}
