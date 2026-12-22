//go:build !js || !wasm

package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
)

// routeLocaleHandler binds locale on the request context, the way a
// per-language route wrapper does before the app renders the page.
func routeLocaleHandler(next http.Handler, locale string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(i18n.WithLocale(r.Context(), locale)))
	})
}

func TestDocumentLangFollowsRouteBoundLocale(t *testing.T) {
	cfg := i18n.Config{DefaultLocale: "en", Supported: []string{"en", "es"}, NoAcceptLanguage: true}
	a := secTestApp(t, WithI18n(cfg))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Language", "en")
	rec := secServe(t, routeLocaleHandler(a.Handler(WithSSRMode(SSRBuffered)), "es"), req)
	if !strings.Contains(rec.Body.String(), `lang="es"`) {
		t.Errorf("document lang: want lang=\"es\" from the route-bound locale, body starts %.120q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Language"); got != "es" {
		t.Errorf("Content-Language got %q, want es", got)
	}
}

func TestDocumentLangWithoutNoAcceptLanguageStillNegotiates(t *testing.T) {
	a := secTestApp(t, WithI18n(i18n.Config{DefaultLocale: "en", Supported: []string{"en", "es"}}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Language", "es")
	rec := secServe(t, a.Handler(WithSSRMode(SSRBuffered)), req)
	if !strings.Contains(rec.Body.String(), `lang="es"`) {
		t.Errorf("document lang: want lang=\"es\" from Accept-Language, body starts %.120q", rec.Body.String())
	}
}

func TestDocumentLangNoAcceptLanguageUnprefixedGetsDefault(t *testing.T) {
	cfg := i18n.Config{DefaultLocale: "en", Supported: []string{"en", "es"}, NoAcceptLanguage: true}
	a := secTestApp(t, WithI18n(cfg))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Language", "es")
	rec := secServe(t, a.Handler(WithSSRMode(SSRBuffered)), req)
	if !strings.Contains(rec.Body.String(), `lang="en"`) {
		t.Errorf("document lang: want lang=\"en\" with NoAcceptLanguage, body starts %.120q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Language"); got != "en" {
		t.Errorf("Content-Language got %q, want en", got)
	}
}
