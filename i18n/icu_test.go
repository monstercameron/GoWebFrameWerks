package i18n_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestICUSelect(t *testing.T) {
	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{
		"liked":      "{gender, select, male{He liked it} female{She liked it} other{They liked it}}",
		"liked_name": "{gender, select, male{{name} liked his post} female{{name} liked her post} other{{name} liked their post}}",
	})

	ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), "en"), b)

	cases := []struct {
		name string
		key  string
		args []i18n.Arg
		want string
	}{
		{"male", "liked", []i18n.Arg{i18n.Str("gender", "male")}, "He liked it"},
		{"female", "liked", []i18n.Arg{i18n.Str("gender", "female")}, "She liked it"},
		{"unknown falls back to other", "liked", []i18n.Arg{i18n.Str("gender", "nb")}, "They liked it"},
		{"missing arg falls back to other", "liked", nil, "They liked it"},
		{"nested placeholder in select", "liked_name", []i18n.Arg{i18n.Str("gender", "female"), i18n.Str("name", "Ada")}, "Ada liked her post"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := i18n.T(ctx, tc.key, tc.args...); got != tc.want {
				t.Errorf("T(%q) = %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

func TestICUPluralAndOffsetAndEscaping(t *testing.T) {
	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{
		"cart":        "{count, plural, =0{Your cart is empty} one{You have # item} other{You have # items}}",
		"likes":       "{count, plural, offset:1 =0{Nobody liked this} =1{{first} liked this} one{{first} and # other liked this} other{{first} and # others liked this}}",
		"contraction": "{count, plural, one{He's got '#'# item} other{He's got '#'# items}}",
	})
	b.AddMessages("ru", map[string]string{
		"cart": "{count, plural, one{# товар} few{# товара} many{# товаров} other{# товара}}",
	})
	b.AddMessages("ar", map[string]string{
		"cart": "{count, plural, zero{لا عناصر} one{عنصر واحد} two{عنصران} few{# عناصر} many{# عنصرًا} other{# عنصر}}",
	})

	cases := []struct {
		name   string
		locale string
		key    string
		args   []i18n.Arg
		want   string
	}{
		{"en exact zero", "en", "cart", []i18n.Arg{i18n.Int("count", 0)}, "Your cart is empty"},
		{"en one", "en", "cart", []i18n.Arg{i18n.Int("count", 1)}, "You have 1 item"},
		{"en thousands", "en", "cart", []i18n.Arg{i18n.Int("count", 1250)}, "You have 1,250 items"},
		{"offset =0", "en", "likes", []i18n.Arg{i18n.Int("count", 0), i18n.Str("first", "Alice")}, "Nobody liked this"},
		{"offset =1", "en", "likes", []i18n.Arg{i18n.Int("count", 1), i18n.Str("first", "Alice")}, "Alice liked this"},
		{"offset one (2-1=1)", "en", "likes", []i18n.Arg{i18n.Int("count", 2), i18n.Str("first", "Alice")}, "Alice and 1 other liked this"},
		{"offset other (5-1=4)", "en", "likes", []i18n.Arg{i18n.Int("count", 5), i18n.Str("first", "Alice")}, "Alice and 4 others liked this"},
		{"contraction and quoted #", "en", "contraction", []i18n.Arg{i18n.Int("count", 3)}, "He's got #3 items"},
		{"ru one (21)", "ru", "cart", []i18n.Arg{i18n.Int("count", 21)}, "21 товар"},
		{"ru few (3)", "ru", "cart", []i18n.Arg{i18n.Int("count", 3)}, "3 товара"},
		{"ru many (11)", "ru", "cart", []i18n.Arg{i18n.Int("count", 11)}, "11 товаров"},
		{"ar zero", "ar", "cart", []i18n.Arg{i18n.Int("count", 0)}, "لا عناصر"},
		{"ar two", "ar", "cart", []i18n.Arg{i18n.Int("count", 2)}, "عنصران"},
		{"ar few", "ar", "cart", []i18n.Arg{i18n.Int("count", 5)}, "5 عناصر"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), tc.locale), b)
			if got := i18n.T(ctx, tc.key, tc.args...); got != tc.want {
				t.Errorf("T(%q, %q) = %q, want %q", tc.locale, tc.key, got, tc.want)
			}
		})
	}
}

func TestICUNestedSelectAndPlural(t *testing.T) {
	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{
		"select_in_plural": "{count, plural, one{{gender, select, male{He has # book} female{She has # book} other{They have # book}}} other{{gender, select, male{He has # books} female{She has # books} other{They have # books}}}}",
		"plural_in_select": "{gender, select, male{{count, plural, =0{He has no items} one{He has # item} other{He has # items}}} female{{count, plural, =0{She has no items} one{She has # item} other{She has # items}}} other{{count, plural, =0{They have no items} one{They have # item} other{They have # items}}}}",
		"nested_plurals":   "{boxes, plural, one{# box with {items, plural, one{# apple} other{# apples}}} other{# boxes with {items, plural, one{# apple} other{# apples}}}}",
	})

	ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), "en"), b)

	cases := []struct {
		name string
		key  string
		args []i18n.Arg
		want string
	}{
		{
			name: "select -> plural male 1",
			key:  "plural_in_select",
			args: []i18n.Arg{i18n.Str("gender", "male"), i18n.Int("count", 1)},
			want: "He has 1 item",
		},
		{
			name: "select -> plural male 5",
			key:  "plural_in_select",
			args: []i18n.Arg{i18n.Str("gender", "male"), i18n.Int("count", 5)},
			want: "He has 5 items",
		},
		{
			name: "select -> plural female 0",
			key:  "plural_in_select",
			args: []i18n.Arg{i18n.Str("gender", "female"), i18n.Int("count", 0)},
			want: "She has no items",
		},
		{
			name: "select -> plural other 1000",
			key:  "plural_in_select",
			args: []i18n.Arg{i18n.Str("gender", "other"), i18n.Int("count", 1000)},
			want: "They have 1,000 items",
		},
		{
			name: "plural -> select inherits # (1)",
			key:  "select_in_plural",
			args: []i18n.Arg{i18n.Int("count", 1), i18n.Str("gender", "female")},
			want: "She has 1 book",
		},
		{
			name: "plural -> select inherits # (4)",
			key:  "select_in_plural",
			args: []i18n.Arg{i18n.Int("count", 4), i18n.Str("gender", "male")},
			want: "He has 4 books",
		},
		{
			name: "nested plurals scope # independently",
			key:  "nested_plurals",
			args: []i18n.Arg{i18n.Int("boxes", 2), i18n.Int("items", 1)},
			want: "2 boxes with 1 apple",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := i18n.T(ctx, tc.key, tc.args...); got != tc.want {
				t.Errorf("T(%q) = %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

func TestICUReactiveBindTAndMalformedTemplates(t *testing.T) {
	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{
		"msg": "{gender, select, male{He has {count, plural, one{# item} other{# items}}} other{They have {count, plural, one{# item} other{# items}}}}",
	})
	b.AddMessages("es", map[string]string{
		"msg": "{gender, select, male{Él tiene {count, plural, one{# artículo} other{# artículos}}} other{Tienen {count, plural, one{# artículo} other{# artículos}}}}",
	})

	rootCtx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	ctx := i18n.WithBundle(i18n.WithLocale(rootCtx, "en"), b)

	memo := rx.NewMemo(ctx, i18n.BindT(ctx, "msg", i18n.Str("gender", "male"), i18n.Int("count", 2)))
	if got := memo.Get(rx.Untracked()); got != "He has 2 items" {
		t.Fatalf("en BindT = %q, want %q", got, "He has 2 items")
	}

	i18n.SetLocale(ctx, "es")
	rx.Flush(ctx)
	if got := memo.Get(rx.Untracked()); got != "Él tiene 2 artículos" {
		t.Fatalf("es BindT = %q, want %q", got, "Él tiene 2 artículos")
	}

	// Malformed ICU templates must not panic and preserve text gracefully.
	malformed := []string{
		"{gender, select, male{unclosed",
		"{gender, unknown, a{b}}",
		"{, select, other{x}}",
		"{count, plural, offset:bad one{#}}",
		"{gender, select, }",
		"{a, b}",
	}
	for _, tmpl := range malformed {
		got := i18n.T(ctx, tmpl, i18n.Str("gender", "male"), i18n.Int("count", 1))
		if got == "" && tmpl != "" {
			t.Errorf("malformed %q unexpectedly produced empty string", tmpl)
		}
	}

	// Deep nesting beyond maxICUDepth must not panic.
	deep := strings.Repeat("{g, select, other{", 40) + "leaf" + strings.Repeat("}}", 40)
	if got := i18n.T(ctx, deep, i18n.Str("g", "other")); !strings.Contains(got, "leaf") {
		t.Errorf("deeply nested ICU lost content: %q", got)
	}
}
