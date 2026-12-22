//go:build !js || !wasm

package app

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// defaultPermissionsPolicy turns off browser features that no web/* package and
// no common app uses. It deliberately leaves geolocation, camera, microphone,
// sensors, fullscreen, clipboard, notifications and payment alone, because
// web/device, web/media, web/push and web/graphics ask for them at runtime and
// a header default would silently break them. browsing-topics and bluetooth are
// also left out: Chrome 159 does not recognize them and logs "Unrecognized
// feature" on every page, which fails the clean-console check.
const defaultPermissionsPolicy = "hid=(), midi=(), serial=(), usb=(), xr-spatial-tracking=()"

// defaultHSTSMaxAge is one year, the minimum the HSTS preload list accepts. It
// is sent only over HTTPS, and without includeSubDomains or preload.
const defaultHSTSMaxAge = 365 * 24 * time.Hour

// hstsPolicy describes the Strict-Transport-Security header.
type hstsPolicy struct {
	// maxAge below zero omits the header. Zero sends max-age=0, which tells a
	// browser that already stored the policy to forget it.
	maxAge            time.Duration
	includeSubDomains bool
	preload           bool
}

// securityHeaders is the response header set App.Handler adds to SSR pages. It
// is built from the defaults and changed by the With* options in this file. An
// empty string omits the header.
type securityHeaders struct {
	permissionsPolicy string
	coop              string
	corp              string
	hsts              hstsPolicy
	contentLanguage   bool
	csp               cspSettings
}

func defaultSecurityHeaders() securityHeaders {
	return securityHeaders{
		permissionsPolicy: defaultPermissionsPolicy,
		// Off by default. same-origin-allow-popups is the value that keeps OAuth
		// and payment popups working, and it is the one to choose with
		// WithCrossOriginOpenerPolicy. same-origin would cut the window.opener
		// link those popups use to return a result. Existing exact-header tests
		// pin COOP as absent outside cross-origin isolation.
		coop: "",
		// same-origin stops other sites from loading the HTML as a no-cors
		// subresource. Browsers do not apply CORP to iframe navigations, so
		// cross-origin embedding still works. Public files get no CORP header, so
		// they stay usable from other origins.
		corp: "same-origin",
		hsts: hstsPolicy{maxAge: defaultHSTSMaxAge},
		// Content-Language is sent only when WithI18n is configured. Without
		// i18n the app renders "en" but cannot know the content language.
		contentLanguage: true,
	}
}

// WithPermissionsPolicy sets the Permissions-Policy header on SSR pages. The
// default turns off hid, midi, serial, usb and xr-spatial-tracking. It leaves out
// browsing-topics and bluetooth, which Chrome 159 reports as unrecognized. Pass "" to omit the header. An invalid value panics with
// FW-APP-INVALID-CONFIG when the option is applied.
func WithPermissionsPolicy(policy string) HandlerOption {
	checkHeaderValue("Permissions-Policy", policy)
	return handlerOptFn(func(c *handlerConfig) { c.security.permissionsPolicy = policy })
}

// WithCrossOriginOpenerPolicy sets the Cross-Origin-Opener-Policy header on SSR
// pages. By default the app sends no COOP header unless cross-origin isolation is
// on. same-origin-allow-popups is the value to choose for a site that needs
// OAuth or payment popups to keep their opener. Cross-origin isolation
// (WithCrossOriginIsolation) always sends same-origin, because browsers require
// it, so this option does not affect isolated pages. Accepted values are
// unsafe-none, same-origin-allow-popups, same-origin and noopener-allow-popups.
// Pass "" to omit the header.
func WithCrossOriginOpenerPolicy(policy string) HandlerOption {
	checkEnum("Cross-Origin-Opener-Policy", policy, "unsafe-none", "same-origin-allow-popups", "same-origin", "noopener-allow-popups")
	return handlerOptFn(func(c *handlerConfig) { c.security.coop = policy })
}

// WithCrossOriginResourcePolicy sets Cross-Origin-Resource-Policy on SSR pages.
// The default is same-origin. Accepted values are same-site, same-origin and
// cross-origin. Pass "" to omit the header. Public files served with
// WithPublicFiles are not affected, so other origins can keep loading them.
func WithCrossOriginResourcePolicy(policy string) HandlerOption {
	checkEnum("Cross-Origin-Resource-Policy", policy, "same-site", "same-origin", "cross-origin")
	return handlerOptFn(func(c *handlerConfig) { c.security.corp = policy })
}

// WithHSTS sets Strict-Transport-Security on SSR responses served over HTTPS.
// The default is max-age=31536000 with neither includeSubDomains nor preload.
//
// The header is never sent for a loopback host (localhost, *.localhost) or an IP
// literal, even over TLS. One HSTS header on a development https://localhost
// would make the browser refuse http://localhost on every port until max-age
// runs out. The host is the validated peer host when ResolvePeer ran.
//
// The header is sent only when the request arrived over TLS, or when
// ResolvePeer has validated an https scheme from a trusted proxy. A raw
// X-Forwarded-Proto header is never trusted. A maxAge below zero omits the
// header. A maxAge of zero sends max-age=0, which clears a policy that browsers
// already stored.
//
// Set includeSubDomains or preload only when every subdomain serves HTTPS.
// Browsers keep these flags until max-age expires, and preload needs a removal
// request to the preload list, so they are hard to undo.
func WithHSTS(maxAge time.Duration, includeSubDomains, preload bool) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.security.hsts = hstsPolicy{maxAge: maxAge, includeSubDomains: includeSubDomains, preload: preload}
	})
}

// WithContentLanguage controls the Content-Language header. It is on by default
// and is set from the locale that the SSR render negotiated for the request, the
// same value that fills the html lang attribute. It is sent only when WithI18n
// is configured. Pass false to omit it.
func WithContentLanguage(enabled bool) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) { c.security.contentLanguage = enabled })
}

// checkHeaderValue panics with FW-APP-INVALID-CONFIG when value cannot be sent as
// a header line. Control characters, including CR and LF, would let a value
// start a new header.
func checkHeaderValue(name, value string) {
	for i := 0; i < len(value); i++ {
		if c := value[i]; c < 0x20 || c == 0x7f {
			panic(errcode.New(errcode.AppInvalidConfig, "app: "+name+" value contains a control character", nil))
		}
	}
}

// checkEnum panics when a non-empty policy is not one of allowed. The empty
// string is accepted and means "omit the header".
func checkEnum(name, policy string, allowed ...string) {
	if policy == "" {
		return
	}
	for _, a := range allowed {
		if policy == a {
			return
		}
	}
	panic(errcode.New(errcode.AppInvalidConfig, "app: unsupported "+name+" value "+strconv.Quote(policy), nil))
}

// render returns the Strict-Transport-Security value for p.
func (p hstsPolicy) render() string {
	var b strings.Builder
	b.WriteString("max-age=")
	b.WriteString(strconv.FormatInt(int64(p.maxAge/time.Second), 10))
	if p.includeSubDomains {
		b.WriteString("; includeSubDomains")
	}
	if p.preload {
		b.WriteString("; preload")
	}
	return b.String()
}

// contentLanguage returns the locale to send as Content-Language, or "" when the
// header is off or the app has no i18n. It negotiates the same way the render
// does, so the header names the locale in the page.
func (a *App) contentLanguage(r *http.Request, s securityHeaders) string {
	if !s.contentLanguage || !a.hasI18n {
		return ""
	}
	locale, _ := a.negotiateLocale(r)
	return locale
}

// requestIsHTTPS reports whether the request reached the client over HTTPS. The
// TLS state of the connection counts. So does a scheme that ResolvePeer
// validated, which comes from a trusted proxy's X-Forwarded-Proto. A raw
// forwarded header from an untrusted peer does not count.
func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	peer, ok := PeerFrom(r.Context())
	return ok && peer.Scheme == "https"
}

// hstsHostEligible reports whether HSTS may be sent for the request's host. The
// host is the validated peer host when ResolvePeer ran, and otherwise r.Host
// without its port. Loopback names and IP literals are refused. A single HSTS
// header on https://localhost would make the browser refuse http://localhost
// on every port for the max-age, and browsers ignore HSTS on IP addresses anyway.
func hstsHostEligible(r *http.Request) bool {
	host := r.Host
	if peer, ok := PeerFrom(r.Context()); ok && peer.Host != "" {
		host = peer.Host
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil {
		return false
	}
	lower := strings.ToLower(host)
	return lower != "localhost" && !strings.HasSuffix(lower, ".localhost")
}

// applyPageHeaders writes the non-CSP security headers for one SSR response.
// Cross-origin isolation overrides the opener policy with same-origin, because
// browsers require that for crossOriginIsolated. locale, when not empty, becomes
// Content-Language. r may be nil, and then no HSTS header is written.
func (s securityHeaders) applyPageHeaders(h http.Header, r *http.Request, locale string, coi bool, coep COEPMode) {
	if s.permissionsPolicy != "" {
		h.Set("Permissions-Policy", s.permissionsPolicy)
	}
	coop := s.coop
	if coi {
		coop = "same-origin"
	}
	if coop != "" {
		h.Set("Cross-Origin-Opener-Policy", coop)
	}
	if coi {
		if coep == COEPRequireCorp {
			h.Set("Cross-Origin-Embedder-Policy", "require-corp")
		} else {
			h.Set("Cross-Origin-Embedder-Policy", "credentialless")
		}
	}
	if s.corp != "" {
		h.Set("Cross-Origin-Resource-Policy", s.corp)
	}
	if locale != "" {
		h.Set("Content-Language", locale)
	}
	if r != nil && s.hsts.maxAge >= 0 && requestIsHTTPS(r) && hstsHostEligible(r) {
		h.Set("Strict-Transport-Security", s.hsts.render())
	}
}
