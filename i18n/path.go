package i18n

import (
	"context"
	"strings"
)

type defaultLocaleContextKey struct{}

// WithDefaultLocale binds the locale that Path leaves unprefixed. Without it
// the default is "en", the same default as Config.DefaultLocale. A nil ctx is
// replaced with context.Background, and an empty tag leaves ctx unchanged.
func WithDefaultLocale(ctx context.Context, locale string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if locale == "" {
		return ctx
	}
	return context.WithValue(ctx, defaultLocaleContextKey{}, locale)
}

func defaultLocaleFrom(ctx context.Context) string {
	if ctx == nil {
		return "en"
	}
	if def, ok := ctx.Value(defaultLocaleContextKey{}).(string); ok && def != "" {
		return def
	}
	return "en"
}

// BoundLocale reports the locale bound on ctx by WithLocale or
// WithLocaleSignal, and whether one is bound. Unlike Locale it does not fall
// back to "en", so a caller can tell an unbound context from a locale of "en".
func BoundLocale(ctx context.Context) (string, bool) {
	sig := localeSignalFrom(ctx)
	if sig == nil {
		return "", false
	}
	return sig.Peek(), true
}

// Path returns the site-relative path p for the locale bound on ctx. A locale
// other than the default (see WithDefaultLocale, "en" by default) is inserted
// as the first path segment, so Path(ctx, "/encores") is "/es/encores" in
// Spanish and "/encores" in English. The fragment and query of p are kept, so
// Path(ctx, "/#work") is "/es#work". A p that is not a root-relative path
// (absolute URLs, protocol-relative "//host" links, and relative paths) is
// returned unchanged, and so is every p when no locale is bound.
func Path(ctx context.Context, p string) string {
	loc, ok := BoundLocale(ctx)
	if !ok || loc == "" || loc == defaultLocaleFrom(ctx) {
		return p
	}
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return p
	}
	prefix := "/" + loc
	// "/", "/#frag" and "/?q" name the locale root, so the slash after the
	// prefix is dropped rather than doubled.
	if rest := p[1:]; rest == "" || rest[0] == '#' || rest[0] == '?' {
		return prefix + rest
	}
	return prefix + p
}
