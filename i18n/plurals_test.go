package i18n_test

import (
	"context"
	"maps"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
)

func TestMergePlurals(t *testing.T) {
	kit := map[string]i18n.PluralForms{
		"items":  {One: "kit one", Other: "kit other"},
		"search": {Other: "kit search"},
	}
	app := map[string]i18n.PluralForms{
		"items":   {Other: "app other"},
		"commits": {One: "app commit", Other: "app commits"},
	}

	cases := []struct {
		name    string
		sources []map[string]i18n.PluralForms
		want    map[string]i18n.PluralForms
	}{
		{
			name:    "no sources gives an empty table",
			sources: nil,
			want:    map[string]i18n.PluralForms{},
		},
		{
			name:    "nil sources are skipped",
			sources: []map[string]i18n.PluralForms{nil, kit, nil},
			want:    kit,
		},
		{
			name:    "disjoint keys are all kept",
			sources: []map[string]i18n.PluralForms{kit, {"commits": app["commits"]}},
			want: map[string]i18n.PluralForms{
				"items":   kit["items"],
				"search":  kit["search"],
				"commits": app["commits"],
			},
		},
		{
			// The later source wins and replaces the whole PluralForms: One from
			// kit is not kept beside app's Other, because the forms of one
			// source must not pair with another source's categories.
			name:    "later source wins on a shared key",
			sources: []map[string]i18n.PluralForms{kit, app},
			want: map[string]i18n.PluralForms{
				"items":   {Other: "app other"},
				"search":  kit["search"],
				"commits": app["commits"],
			},
		},
		{
			name:    "order decides the winner",
			sources: []map[string]i18n.PluralForms{app, kit},
			want: map[string]i18n.PluralForms{
				"items":   kit["items"],
				"search":  kit["search"],
				"commits": app["commits"],
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := i18n.MergePlurals(tc.sources...)
			if got == nil {
				t.Fatal("MergePlurals returned nil, want a non-nil map")
			}
			if !maps.Equal(got, tc.want) {
				t.Fatalf("MergePlurals() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMergePluralsDoesNotAlias(t *testing.T) {
	src := map[string]i18n.PluralForms{"items": {One: "one", Other: "other"}}
	got := i18n.MergePlurals(src)
	got["items"] = i18n.PluralForms{Other: "changed"}
	got["new"] = i18n.PluralForms{Other: "new"}
	if src["items"].Other != "other" {
		t.Fatalf("input changed through the result: got %q, want %q", src["items"].Other, "other")
	}
	if _, ok := src["new"]; ok {
		t.Fatal("key added to the result appeared in the input")
	}
}

// TestMergePlurals_CatalogPluralCategories drives merged tables through
// i18n.Plural in locales with several plural categories. Polish has one,
// few, many and other; Arabic has zero, one, two, few, many and other. Each
// expected category was checked against Intl.PluralRules in node.
func TestMergePlurals_CatalogPluralCategories(t *testing.T) {
	kit := map[string]i18n.PluralForms{
		"widgets": {One: "kit widget", Few: "kit widgets few", Many: "kit widgets many", Other: "kit widgets other"},
	}
	app := map[string]i18n.PluralForms{
		"commits": {
			Zero: "commits zero", One: "commits one", Two: "commits two",
			Few: "commits few", Many: "commits many", Other: "commits other",
		},
		"widgets": {One: "app widget {count}", Other: "app widgets {count}"},
	}

	b := i18n.NewBundle("en")
	b.AddCatalog("pl", i18n.Catalog{Plurals: i18n.MergePlurals(kit, app)})
	b.AddCatalog("ar", i18n.Catalog{Plurals: i18n.MergePlurals(kit, app)})

	cases := []struct {
		name   string
		locale string
		key    string
		count  float64
		want   string
	}{
		{name: "pl one", locale: "pl", key: "commits", count: 1, want: "commits one"},
		{name: "pl few 2", locale: "pl", key: "commits", count: 2, want: "commits few"},
		{name: "pl few 22", locale: "pl", key: "commits", count: 22, want: "commits few"},
		{name: "pl many 5", locale: "pl", key: "commits", count: 5, want: "commits many"},
		{name: "pl many 12", locale: "pl", key: "commits", count: 12, want: "commits many"},
		{name: "pl other 1.5", locale: "pl", key: "commits", count: 1.5, want: "commits other"},
		{name: "pl app overrides kit widget one", locale: "pl", key: "widgets", count: 1, want: "app widget 1"},
		{name: "pl app form lacks few, falls to other", locale: "pl", key: "widgets", count: 2, want: "app widgets 2"},
		{name: "ar zero", locale: "ar", key: "commits", count: 0, want: "commits zero"},
		{name: "ar one", locale: "ar", key: "commits", count: 1, want: "commits one"},
		{name: "ar two", locale: "ar", key: "commits", count: 2, want: "commits two"},
		{name: "ar few 3", locale: "ar", key: "commits", count: 3, want: "commits few"},
		{name: "ar many 11", locale: "ar", key: "commits", count: 11, want: "commits many"},
		{name: "ar other 100", locale: "ar", key: "commits", count: 100, want: "commits other"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), tc.locale), b)
			got := i18n.Plural(ctx, tc.key, tc.count)
			if got != tc.want {
				t.Fatalf("Plural(%q, %v) in %s = %q, want %q", tc.key, tc.count, tc.locale, got, tc.want)
			}
		})
	}
}

func TestPluralCLDRSuffixFallback(t *testing.T) {
	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{
		"commits.one":   "{count} commit",
		"commits.other": "{count} commits",
		"files.other":   "{count} files",
	})
	b.AddMessages("pl", map[string]string{
		"commits.one":   "{count} commit (pl)",
		"commits.few":   "{count} commits (pl few)",
		"commits.many":  "{count} commits (pl many)",
		"commits.other": "{count} commits (pl other)",
	})
	b.AddMessages("es", map[string]string{
		"commits.other": "{count} commits (es)",
	})
	b.AddMessages("ar", map[string]string{
		"commits.zero":  "zero {count}",
		"commits.one":   "one {count}",
		"commits.two":   "two {count}",
		"commits.few":   "few {count}",
		"commits.many":  "many {count}",
		"commits.other": "other {count}",
	})
	b.AddPlurals("en", map[string]i18n.PluralForms{
		"items": {One: "plural table one", Other: "plural table other"},
	})
	b.AddMessages("en", map[string]string{"items.one": "suffixed one", "items.other": "suffixed other"})

	cases := []struct {
		name   string
		locale string
		key    string
		count  float64
		want   string
	}{
		{name: "en one", locale: "en", key: "commits", count: 1, want: "1 commit"},
		{name: "en other", locale: "en", key: "commits", count: 3, want: "3 commits"},
		{name: "en falls back to other when category is absent", locale: "en", key: "files", count: 1, want: "1 files"},
		{name: "pl few", locale: "pl", key: "commits", count: 3, want: "3 commits (pl few)"},
		{name: "pl many", locale: "pl", key: "commits", count: 5, want: "5 commits (pl many)"},
		{name: "pl one", locale: "pl", key: "commits", count: 1, want: "1 commit (pl)"},
		// es has only commits.other, so its one-category falls to es other
		// before the chain moves to en's commits.one.
		{name: "es one uses es other, not en one", locale: "es", key: "commits", count: 1, want: "1 commits (es)"},
		{name: "ar zero", locale: "ar", key: "commits", count: 0, want: "zero 0"},
		{name: "ar two", locale: "ar", key: "commits", count: 2, want: "two 2"},
		{name: "ar many", locale: "ar", key: "commits", count: 11, want: "many 11"},
		{name: "plural table wins over suffixed messages", locale: "en", key: "items", count: 1, want: "plural table one"},
		{name: "missing key returns the key", locale: "en", key: "nothing", count: 1, want: "nothing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), tc.locale), b)
			got := i18n.Plural(ctx, tc.key, tc.count)
			if got != tc.want {
				t.Fatalf("Plural(%q, %v) in %s = %q, want %q", tc.key, tc.count, tc.locale, got, tc.want)
			}
		})
	}
}
