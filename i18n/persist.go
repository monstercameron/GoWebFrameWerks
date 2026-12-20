package i18n

import (
	"context"
	"strings"
)

// Persistence names where SetLocale stores the chosen locale on the client. Persistence is
// opt-in: the zero value stores nothing, and SetLocale writes nothing unless
// WithLocalePersistence binds a Persistence with a field set. Negotiate reads the cookie on
// the next request, through Config.CookieName, before it falls back to Accept-Language.
type Persistence struct {
	// CookieName is the cookie SetLocale writes, with Path=/ and a one-year Max-Age. It must
	// be a plain token (letters, digits, '-' and '_'); anything else is not written.
	CookieName string
	// LocalStorageKey is the localStorage key SetLocale writes on js/wasm. Storage errors
	// (for example in a sandboxed frame) are ignored.
	LocalStorageKey string
}

type localePersistenceKey struct{}

// WithLocalePersistence binds p on ctx so SetLocale stores the locale it sets. A nil ctx is
// treated as context.Background.
func WithLocalePersistence(ctx context.Context, p Persistence) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, localePersistenceKey{}, p)
}

func localePersistenceFrom(ctx context.Context) (Persistence, bool) {
	if ctx == nil {
		return Persistence{}, false
	}
	p, ok := ctx.Value(localePersistenceKey{}).(Persistence)
	return p, ok
}

// localeWrites is the set of client writes SetLocale performs for one locale change. It is
// planned in portable code, so the rules can be tested natively, and applied by the
// platform file.
type localeWrites struct {
	// cookie is a complete document.cookie assignment, or "" for none.
	cookie string
	// storageKey is the localStorage key to set to the locale, or "" for none.
	storageKey string
}

// planLocaleWrites returns the writes for setting tag on ctx. It returns no writes when
// ctx binds no Persistence, and it skips any write whose name or tag is unsafe.
func planLocaleWrites(ctx context.Context, tag string) localeWrites {
	p, ok := localePersistenceFrom(ctx)
	if !ok || tag == "" || !isSafeToken(tag) {
		return localeWrites{}
	}
	var w localeWrites
	if isSafeToken(p.CookieName) {
		var b strings.Builder
		b.WriteString(p.CookieName)
		b.WriteString("=")
		b.WriteString(tag)
		b.WriteString("; Path=/; Max-Age=31536000; SameSite=Lax")
		w.cookie = b.String()
	}
	w.storageKey = p.LocalStorageKey
	return w
}

// isSafeToken reports whether s is a non-empty run of at most 64 ASCII letters, digits,
// '-' or '_'. Such a value cannot end a cookie or change its attributes.
func isSafeToken(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}
