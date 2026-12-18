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

var localeKey = rx.NewContextKey[*rx.Signal[string]]("i18n.locale")

// Config configures locale negotiation and optional message bundle wiring.
type Config struct {
	DefaultLocale string
	Supported     []string
	CookieName    string
	Bundle        *Bundle
}

func (c Config) defaultLocale() string {
	if c.DefaultLocale != "" {
		return c.DefaultLocale
	}
	return "en"
}

// Negotiate resolves the best locale tag and text direction ("ltr" or "rtl")
// using precedence: URL prefix -> cookieVal -> Accept-Language -> DefaultLocale.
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
	if cookieVal != "" {
		if matched, ok := matchSupported(strings.TrimSpace(cookieVal), supported); ok {
			return matched, Dir(matched)
		}
	}

	// 3. Accept-Language header with quality weights.
	if acceptLang != "" {
		for _, cand := range parseAcceptLanguage(acceptLang) {
			if matched, ok := matchSupported(cand.tag, supported); ok {
				return matched, Dir(matched)
			}
		}
	}

	// 4. Default locale.
	return def, Dir(def)
}

// Dir returns "rtl" for right-to-left locales (ar, he, fa, ur) and "ltr" otherwise.
func Dir(locale string) string {
	primary := strings.TrimSpace(locale)
	if idx := strings.IndexAny(primary, "-_"); idx >= 0 {
		primary = primary[:idx]
	}
	switch strings.ToLower(primary) {
	case "ar", "he", "fa", "ur":
		return "rtl"
	default:
		return "ltr"
	}
}

// WithLocale binds a reactive locale signal initialized to locale on ctx.
func WithLocale(ctx context.Context, locale string) context.Context {
	if locale == "" {
		locale = "en"
	}
	return rx.Provide(ctx, localeKey, rx.NewSignal(locale))
}

// Locale returns the reactive Read[string] for the current locale on ctx,
// defaulting to rx.Const("en") if WithLocale was not called.
func Locale(ctx context.Context) rx.Read[string] {
	if sig, ok := rx.Use(ctx, localeKey); ok && sig != nil {
		return sig
	}
	return rx.Const("en")
}

// SetLocale updates the reactive locale signal bound on ctx.
func SetLocale(ctx context.Context, tag string) {
	if tag == "" {
		return
	}
	if sig, ok := rx.Use(ctx, localeKey); ok && sig != nil {
		sig.Set(tag)
	}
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
					if err != nil || parsed < 0 || parsed > 1 {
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
