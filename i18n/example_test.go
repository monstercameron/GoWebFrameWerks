package i18n_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
)

func ExampleNewBundle() {
	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{
		"welcome": "Welcome, {name}!",
	})
	b.AddMessages("fr", map[string]string{
		"welcome": "Bienvenue, {name} !",
	})

	ctx := i18n.WithBundle(context.Background(), b)
	ctx = i18n.WithLocale(ctx, "en")
	fmt.Println(i18n.T(ctx, "welcome", i18n.Str("name", "Ada")))

	i18n.SetLocale(ctx, "fr")
	fmt.Println(i18n.T(ctx, "welcome", i18n.Str("name", "Ada")))
	// Output:
	// Welcome, Ada!
	// Bienvenue, Ada !
}

func ExamplePlural() {
	b := i18n.NewBundle("en")
	b.AddPlurals("en", map[string]i18n.PluralForms{
		"items": {
			One:   "{count} item",
			Other: "{count} items",
		},
	})

	ctx := i18n.WithBundle(context.Background(), b)
	ctx = i18n.WithLocale(ctx, "en")

	fmt.Println(i18n.Plural(ctx, "items", 1))
	fmt.Println(i18n.Plural(ctx, "items", 5))
	// Output:
	// 1 item
	// 5 items
}

func ExampleNegotiate() {
	cfg := i18n.Config{
		DefaultLocale: "en",
		Supported:     []string{"en", "fr", "ar"},
	}

	loc1, dir1 := i18n.Negotiate("/fr/docs", "", "en", cfg)
	loc2, dir2 := i18n.Negotiate("/docs", "", "ar;q=0.9, en;q=0.5", cfg)

	fmt.Println(loc1, dir1)
	fmt.Println(loc2, dir2)
	// Output:
	// fr ltr
	// ar rtl
}
