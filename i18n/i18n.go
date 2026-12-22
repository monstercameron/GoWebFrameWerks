// Package i18n provides zero-reflection locale negotiation (URL prefix, cookie,
// Accept-Language quality weights), RTL direction detection, and reactive
// per-request/per-app locale state via rx.ContextKey.
package i18n

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type localeContextKey struct{}

func localeSignalFrom(ctx context.Context) *rx.Signal[string] {
	if ctx == nil {
		return nil
	}
	sig, _ := ctx.Value(localeContextKey{}).(*rx.Signal[string])
	return sig
}

// WithLocaleSignal binds sig on ctx as the locale, so the caller keeps the
// writable signal and Locale(ctx) reads it. A nil sig leaves ctx unchanged.
// Use it to switch the locale of one subtree without SetLocale, which also
// rewrites the lang and dir of the document element.
func WithLocaleSignal(ctx context.Context, sig *rx.Signal[string]) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if sig == nil {
		return ctx
	}
	return context.WithValue(ctx, localeContextKey{}, sig)
}

// Config configures locale negotiation and optional message bundle wiring.
type Config struct {
	DefaultLocale string
	Supported     []string
	CookieName    string
	Bundle        *Bundle

	// NoCookie skips the cookie step of Negotiate, even when CookieName is
	// set. Use it when the URL is the only source of the locale.
	NoCookie bool
	// NoAcceptLanguage skips the Accept-Language step of Negotiate. A site
	// that serves each language at its own URL sets it so a browser's header
	// cannot change <html lang> on an unprefixed route; such routes then get
	// DefaultLocale.
	NoAcceptLanguage bool
}

func (c Config) defaultLocale() string {
	if c.DefaultLocale != "" {
		return c.DefaultLocale
	}
	return "en"
}

// Negotiate resolves the best locale tag and text direction ("ltr" or "rtl")
// using precedence: URL prefix -> cookieVal -> Accept-Language -> DefaultLocale.
// Config.NoCookie and Config.NoAcceptLanguage remove the cookie and header steps.
func Negotiate(urlPath, cookieVal, acceptLang string, cfg Config) (locale string, dir string) {
	supported := cfg.Supported
	def := cfg.defaultLocale()
	if len(supported) == 0 {
		supported = []string{def}
	}

	// 1. URL prefix (first non-empty path segment).
	if seg := firstPathSegment(urlPath); seg != "" {
		if matched, ok := matchSupported(seg, supported); ok {
			return matched, Dir(matched)
		}
	}

	// 2. Cookie value.
	if cookieVal != "" && !cfg.NoCookie {
		if matched, ok := matchSupported(strings.TrimSpace(cookieVal), supported); ok {
			return matched, Dir(matched)
		}
	}

	// 3. Accept-Language header with quality weights.
	if acceptLang != "" && !cfg.NoAcceptLanguage {
		for _, cand := range parseAcceptLanguage(acceptLang) {
			if matched, ok := matchSupported(cand.tag, supported); ok {
				return matched, Dir(matched)
			}
		}
	}

	// 4. Default locale.
	return def, Dir(def)
}

// Dir returns "rtl" for right-to-left locales and "ltr" otherwise.
// It parses BCP-47 subtags separated by '-' or '_': an explicit 4-letter
// ISO 15924 script subtag (before any extension/private-use singleton) takes
// precedence over the primary language subtag.
func Dir(locale string) string {
	norm := normalizeTag(locale)
	if norm == "" {
		return "ltr"
	}
	parts := strings.Split(norm, "-")
	for _, sub := range parts[1:] {
		if len(sub) == 1 {
			// Singleton introduces an extension or private-use subtag; stop scanning for script.
			break
		}
		if len(sub) == 4 && isASCIIAlpha(sub) {
			switch sub {
			case "arab", "hebr", "syrc", "thaa", "nkoo", "adlm", "mand", "samr", "mend", "rohg", "yezi":
				return "rtl"
			default:
				return "ltr"
			}
		}
	}
	switch parts[0] {
	case "ar", "he", "iw", "fa", "ur", "yi", "ji", "ps", "sd", "dv", "ckb", "ug", "ks", "syr", "nqo":
		return "rtl"
	default:
		return "ltr"
	}
}

func isASCIIAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return len(s) > 0
}

// WithLocale binds a reactive locale signal initialized to locale on ctx.
func WithLocale(ctx context.Context, locale string) context.Context {
	if locale == "" {
		locale = "en"
	}
	return WithLocaleSignal(ctx, rx.New(locale))
}

// Locale returns a getter for the current locale on ctx. It yields "en" when
// no locale was bound with WithLocale or WithLocaleSignal.
func Locale(ctx context.Context) rx.Getter[string] {
	if sig := localeSignalFrom(ctx); sig != nil {
		return sig.Get
	}
	return rx.Const("en")
}

// SetLocale updates the reactive locale signal bound on ctx and, on js/wasm,
// synchronizes document.documentElement's lang and dir attributes (WCAG 3.1.1).
// It stores the locale only when WithLocalePersistence bound a Persistence on ctx; by
// default nothing is persisted.
func SetLocale(ctx context.Context, tag string) {
	if tag == "" {
		return
	}
	if sig := localeSignalFrom(ctx); sig != nil {
		sig.Set(tag)
		applyDocumentLangDir(tag)
		applyLocaleWrites(tag, planLocaleWrites(ctx, tag))
	}
}

// SyncDocumentLang keeps document.documentElement's lang and dir attributes
// synchronized with Locale(ctx) and Dir(locale) on js/wasm (WCAG 3.1.1).
// When ctx carries an rx.Owner it registers a synchronous reactive watcher via
// rx.WatchSync; otherwise it performs an immediate one-shot sync.
// On non-wasm targets applying the DOM attributes is a no-op.
func SyncDocumentLang(ctx context.Context) {
	if ctx == nil {
		return
	}
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		rx.WatchSync(ctx, func(t *rx.Track) {
			applyDocumentLangDir(Locale(ctx)(t))
		})
		return
	}
	applyDocumentLangDir(Locale(ctx)(rx.Untracked()))
}

func firstPathSegment(p string) string {
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return ""
	}
	if idx := strings.IndexByte(p, '/'); idx >= 0 {
		p = p[:idx]
	}
	if idx := strings.IndexAny(p, "?#"); idx >= 0 {
		p = p[:idx]
	}
	return p
}

func matchSupported(tag string, supported []string) (string, bool) {
	if tag == "" || tag == "*" {
		return "", false
	}
	normTag := normalizeTag(tag)
	// Exact case-insensitive match first.
	for _, s := range supported {
		if normalizeTag(s) == normTag {
			return s, true
		}
	}
	// Strip subtags progressively (e.g. "en-US" -> "en").
	for {
		idx := strings.LastIndexByte(normTag, '-')
		if idx <= 0 {
			break
		}
		normTag = normTag[:idx]
		for _, s := range supported {
			if normalizeTag(s) == normTag {
				return s, true
			}
		}
	}
	return "", false
}

func normalizeTag(tag string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"))
}

type langWeight struct {
	tag string
	q   float64
}

func parseAcceptLanguage(header string) []langWeight {
	parts := strings.Split(header, ",")
	out := make([]langWeight, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tag := part
		q := 1.0
		if semi := strings.IndexByte(part, ';'); semi >= 0 {
			tag = strings.TrimSpace(part[:semi])
			params := part[semi+1:]
			for _, param := range strings.Split(params, ";") {
				param = strings.TrimSpace(param)
				if len(param) > 2 && (param[0] == 'q' || param[0] == 'Q') && param[1] == '=' {
					parsed, err := strconv.ParseFloat(strings.TrimSpace(param[2:]), 64)
					if err != nil || !(parsed >= 0 && parsed <= 1) {
						q = 0
					} else {
						q = parsed
					}
					break
				}
			}
		}
		if tag == "" || q <= 0 {
			continue
		}
		out = append(out, langWeight{tag: tag, q: q})
	}
	slices.SortStableFunc(out, func(a, b langWeight) int {
		if a.q > b.q {
			return -1
		}
		if a.q < b.q {
			return 1
		}
		return 0
	})
	return out
}
