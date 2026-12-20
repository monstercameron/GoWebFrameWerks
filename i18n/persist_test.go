package i18n

import (
	"context"
	"testing"
)

// TestPlanLocaleWritesIsOptIn checks #40: nothing is written unless WithLocalePersistence
// names a cookie or a storage key.
func TestPlanLocaleWritesIsOptIn(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		tag  string
		want localeWrites
	}{
		{name: "no persistence bound writes nothing", ctx: context.Background(), tag: "fr", want: localeWrites{}},
		{name: "zero persistence writes nothing", ctx: WithLocalePersistence(context.Background(), Persistence{}), tag: "fr", want: localeWrites{}},
		{
			name: "cookie name writes a cookie",
			ctx:  WithLocalePersistence(context.Background(), Persistence{CookieName: "fw_locale"}),
			tag:  "fr-CA",
			want: localeWrites{cookie: "fw_locale=fr-CA; Path=/; Max-Age=31536000; SameSite=Lax"},
		},
		{
			name: "storage key writes localStorage only",
			ctx:  WithLocalePersistence(context.Background(), Persistence{LocalStorageKey: "fw.locale"}),
			tag:  "de",
			want: localeWrites{storageKey: "fw.locale"},
		},
		{
			name: "cookie injection in the tag is refused",
			ctx:  WithLocalePersistence(context.Background(), Persistence{CookieName: "fw_locale"}),
			tag:  "en; Path=/admin",
			want: localeWrites{},
		},
		{
			name: "unsafe cookie name is refused",
			ctx:  WithLocalePersistence(context.Background(), Persistence{CookieName: "a=b"}),
			tag:  "en",
			want: localeWrites{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := planLocaleWrites(tc.ctx, tc.tag)
			if got != tc.want {
				t.Fatalf("planLocaleWrites = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestNegotiateReadsCookieBeforeAcceptLanguage pins the read side of #40: a stored cookie wins
// over Accept-Language, and Accept-Language is used when the cookie is absent.
func TestNegotiateReadsCookieBeforeAcceptLanguage(t *testing.T) {
	cfg := Config{DefaultLocale: "en", Supported: []string{"en", "fr"}, CookieName: "fw_locale"}
	if got, _ := Negotiate("/", "fr", "en", cfg); got != "fr" {
		t.Fatalf("cookie locale = %q, want fr", got)
	}
	if got, _ := Negotiate("/", "", "fr", cfg); got != "fr" {
		t.Fatalf("Accept-Language locale = %q, want fr", got)
	}
}
