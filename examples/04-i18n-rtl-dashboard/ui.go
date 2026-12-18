// Package i18ndash implements a multi-locale, RTL-aware reactive dashboard
// demonstrating GoWebFrameWerks i18n, CLDR plurals, Intl formatting, and SSR
// Accept-Language negotiation.
package i18ndash

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

// SupportedLocales lists the locales supported by the dashboard.
var SupportedLocales = []string{"en", "es", "de", "ar", "ru"}

type localeOption struct {
	Code  string
	Label string
}

var localeOptions = []localeOption{
	{Code: "en", Label: "English (EN)"},
	{Code: "es", Label: "Español (ES)"},
	{Code: "de", Label: "Deutsch (DE)"},
	{Code: "ar", Label: "العربية (AR)"},
	{Code: "ru", Label: "Русский (RU)"},
}

var (
	shellStyle = css.Style(
		css.FontSans(),
		css.MaxWidth(css.Px(960)),
		css.MarginAuto(),
		css.RawDecl("padding-inline", "1.5rem"),
		css.RawDecl("padding-block", "2rem"),
		css.Color("#0f172a"),
	)

	headerStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.Gap(css.Rem(1)),
		css.PaddingBottom(css.Rem(1)),
		css.RawDecl("border-bottom", "1px solid #e2e8f0"),
		css.RawDecl("margin-bottom", "1.5rem"),
	)

	switcherStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.Gap(css.Rem(0.5)),
		css.ItemsCenter(),
	)

	btnStyle = css.Style(
		css.PaddingX(css.Rem(0.85)),
		css.PaddingY(css.Rem(0.45)),
		css.Radius(css.Px(8)),
		css.Border("1px solid #cbd5e1"),
		css.Bg("#ffffff"),
		css.Color("#0f172a"),
		css.RawDecl("cursor", "pointer"),
		css.FontSizeSM(),
		css.FontMedium(),
	)

	gridStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "repeat(auto-fit, minmax(210px, 1fr))"),
		css.Gap(css.Rem(1)),
		css.RawDecl("margin-block", "1.5rem"),
	)

	cardStyle = css.Style(
		css.Bg("#f8fafc"),
		css.Border("1px solid #e2e8f0"),
		css.Radius(css.Px(12)),
		css.Padding(css.Rem(1.1)),
		css.RawDecl("border-inline-start", "4px solid #2563eb"),
	)

	labelStyle = css.Style(
		css.FontSize(css.Rem(0.8)),
		css.Color("#475569"),
		css.RawDecl("margin-bottom", "0.35rem"),
	)

	valueStyle = css.Style(
		css.FontSizeXL(),
		css.FontSemibold(),
		css.Color("#0f172a"),
	)

	badgeStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.4)),
		css.PaddingX(css.Rem(0.65)),
		css.PaddingY(css.Rem(0.25)),
		css.Radius(css.Px(999)),
		css.Bg("#e0f2fe"),
		css.Color("#0369a1"),
		css.FontSize(css.Rem(0.8)),
		css.FontSemibold(),
	)
)

// NewBundle builds the multi-locale message and CLDR plural catalog for en, es,
// de, ar, and ru with zero missing keys across all locales.
func NewBundle() *i18n.Bundle {
	b := i18n.NewBundle("en")

	b.AddCatalog("en", i18n.Catalog{
		Messages: map[string]string{
			"app.title":      "Global Operations Dashboard",
			"app.subtitle":   "Reactive i18n, CLDR plurals, and RTL layout",
			"welcome":        "Welcome back, {name}",
			"nav.switcher":   "Language",
			"dir.label":      "Direction",
			"locale.name":    "English",
			"metric.revenue": "Monthly Revenue",
			"metric.updated": "Last Updated",
			"metric.synced":  "Sync Status",
			"metric.alerts":  "Alert Queue",
			"alerts.add":     "+1 Alert",
			"alerts.clear":   "-1 Alert",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				One:   "{count} unread alert",
				Other: "{count} unread alerts",
			},
		},
	})

	b.AddCatalog("es", i18n.Catalog{
		Messages: map[string]string{
			"app.title":      "Panel de Operaciones Globales",
			"app.subtitle":   "i18n reactivo, plurales CLDR y diseño RTL",
			"welcome":        "Bienvenido de nuevo, {name}",
			"nav.switcher":   "Idioma",
			"dir.label":      "Dirección",
			"locale.name":    "Español",
			"metric.revenue": "Ingresos Mensuales",
			"metric.updated": "Última Actualización",
			"metric.synced":  "Estado de Sincronización",
			"metric.alerts":  "Cola de Alertas",
			"alerts.add":     "+1 Alerta",
			"alerts.clear":   "-1 Alerta",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				One:   "{count} alerta sin leer",
				Other: "{count} alertas sin leer",
			},
		},
	})

	b.AddCatalog("de", i18n.Catalog{
		Messages: map[string]string{
			"app.title":      "Globales Betriebs-Dashboard",
			"app.subtitle":   "Reaktives i18n, CLDR-Plurale und RTL-Layout",
			"welcome":        "Willkommen zurück, {name}",
			"nav.switcher":   "Sprache",
			"dir.label":      "Richtung",
			"locale.name":    "Deutsch",
			"metric.revenue": "Monatsumsatz",
			"metric.updated": "Zuletzt Aktualisiert",
			"metric.synced":  "Synchronisationsstatus",
			"metric.alerts":  "Meldungswarteschlange",
			"alerts.add":     "+1 Meldung",
			"alerts.clear":   "-1 Meldung",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				One:   "{count} ungelesene Meldung",
				Other: "{count} ungelesene Meldungen",
			},
		},
	})

	b.AddCatalog("ar", i18n.Catalog{
		Messages: map[string]string{
			"app.title":      "لوحة العمليات العالمية",
			"app.subtitle":   "تدويل تفاعلي وصيغ الجمع وتخطيط من اليمين لليسار",
			"welcome":        "مرحبًا بعودتك، {name}",
			"nav.switcher":   "اللغة",
			"dir.label":      "الاتجاه",
			"locale.name":    "العربية",
			"metric.revenue": "الإيرادات الشهرية",
			"metric.updated": "آخر تحديث",
			"metric.synced":  "حالة المزامنة",
			"metric.alerts":  "قائمة التنبيهات",
			"alerts.add":     "+1 تنبيه",
			"alerts.clear":   "-1 تنبيه",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				Zero:  "لا توجد تنبيهات غير مقروءة ({count})",
				One:   "تنبيه واحد غير مقروء ({count})",
				Two:   "تنبيهان غير مقروءين ({count})",
				Few:   "{count} تنبيهات غير مقروءة",
				Many:  "{count} تنبيهًا غير مقروء",
				Other: "{count} تنبيه غير مقروء",
			},
		},
	})

	b.AddCatalog("ru", i18n.Catalog{
		Messages: map[string]string{
			"app.title":      "Панель глобальных операций",
			"app.subtitle":   "Реактивный i18n, формы множественного числа CLDR и RTL",
			"welcome":        "С возвращением, {name}",
			"nav.switcher":   "Язык",
			"dir.label":      "Направление",
			"locale.name":    "Русский",
			"metric.revenue": "Месячная выручка",
			"metric.updated": "Последнее обновление",
			"metric.synced":  "Статус синхронизации",
			"metric.alerts":  "Очередь уведомлений",
			"alerts.add":     "+1 Уведомление",
			"alerts.clear":   "-1 Уведомление",
		},
		Plurals: map[string]i18n.PluralForms{
			"alerts.unread": {
				One:   "{count} непрочитанное уведомление",
				Few:   "{count} непрочитанных уведомления",
				Many:  "{count} непрочитанных уведомлений",
				Other: "{count} непрочитанного уведомления",
			},
		},
	})

	return b
}

// NewApp constructs the shared SSR + CSR GoWebFrameWerks application.
func NewApp() *app.App {
	bundle := NewBundle()
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, rc *router.Context) h.Node {
		return Dashboard(ctx, rc, bundle)
	})

	return app.New(
		mux,
		app.WithBuildHash("ex04-i18n-rtl"),
		app.WithI18n(i18n.Config{
			DefaultLocale: "en",
			Supported:     SupportedLocales,
			CookieName:    "fw_locale",
			Bundle:        bundle,
		}),
	)
}

// Dashboard renders the reactive multi-locale & RTL dashboard page.
func Dashboard(ctx context.Context, _ *router.Context, bundle *i18n.Bundle) h.Node {
	if bundle == nil {
		bundle = NewBundle()
	}
	ctx = i18n.WithBundle(ctx, bundle)

	alertCount := rx.New(3.0)
	revenue := rx.New(128450.75)
	updatedAt := rx.New(time.Date(2026, 12, 17, 15, 30, 0, 0, time.UTC))
	syncAge := rx.New(-5.0)

	dtOpts := intl.DateTimeOptions{
		DateStyle: "medium",
		TimeStyle: "short",
		TimeZone:  "UTC",
	}

	switchers := make([]h.Item, 0, len(localeOptions)+1)
	switchers = append(switchers, h.Span(
		h.Data("testid", "switcher-label"),
		h.BindText(i18n.BindT(ctx, "nav.switcher")),
	))
	for _, opt := range localeOptions {
		code := opt.Code
		isActive := func(t *rx.Track) bool {
			return i18n.Locale(ctx).Get(t) == code
		}
		switchers = append(switchers, h.Button(
			btnStyle,
			css.When(isActive, css.Bg("#0f172a"), css.Color("#ffffff"), css.BorderColor("#0f172a")),
			h.Type("button"),
			h.Data("testid", "locale-"+code),
			h.BindBoolAttr("aria-pressed", isActive),
			h.Text(opt.Label),
			h.OnClick(func(_ h.Event) {
				i18n.SetLocale(ctx, code)
			}),
		))
	}

	return h.Main(
		shellStyle,
		h.Data("testid", "dashboard-root"),
		h.BindAttr("dir", i18n.BindDir(ctx)),
		h.BindAttr("lang", i18n.Locale(ctx).Get),
		head.Title("GoWebFrameWerks i18n & RTL Dashboard"),

		h.Header(
			headerStyle,
			h.Div(
				h.H1(h.Data("testid", "app-title"), h.BindText(i18n.BindT(ctx, "app.title"))),
				h.P(h.Data("testid", "app-subtitle"), h.BindText(i18n.BindT(ctx, "app.subtitle"))),
				h.P(h.Data("testid", "welcome-msg"), h.BindText(i18n.BindT(ctx, "welcome", i18n.Str("name", "Amira")))),
			),
			h.Div(
				badgeStyle,
				h.Span(h.BindText(i18n.BindT(ctx, "locale.name"))),
				h.Span(h.Text("·")),
				h.Span(h.BindText(i18n.BindT(ctx, "dir.label"))),
				h.Span(h.Data("testid", "dir-value"), h.BindText(i18n.BindDir(ctx))),
			),
		),

		h.Nav(
			switcherStyle,
			h.Attr("aria-label", "Locale switcher"),
			h.Fragment(switchers...),
		),

		h.Section(
			gridStyle,
			h.Div(
				cardStyle,
				h.Div(labelStyle, h.BindText(i18n.BindT(ctx, "metric.revenue"))),
				h.Div(valueStyle, h.Data("testid", "revenue-value"), h.BindText(i18n.BindCurrency(ctx, "USD", revenue.Get))),
			),
			h.Div(
				cardStyle,
				h.Div(labelStyle, h.BindText(i18n.BindT(ctx, "metric.updated"))),
				h.Div(valueStyle, h.Data("testid", "updated-value"), h.BindText(i18n.BindDateTime(ctx, updatedAt.Get, dtOpts))),
			),
			h.Div(
				cardStyle,
				h.Div(labelStyle, h.BindText(i18n.BindT(ctx, "metric.synced"))),
				h.Div(valueStyle, h.Data("testid", "synced-value"), h.BindText(i18n.BindRelativeTime(ctx, syncAge.Get, intl.UnitMinute))),
			),
			h.Div(
				cardStyle,
				h.Div(labelStyle, h.BindText(i18n.BindT(ctx, "metric.alerts"))),
				h.Div(valueStyle, h.Data("testid", "alerts-plural"), h.BindText(i18n.BindPlural(ctx, "alerts.unread", alertCount.Get))),
				h.Div(
					switcherStyle,
					h.Button(
						btnStyle,
						h.Type("button"),
						h.Data("testid", "alerts-inc"),
						h.BindText(i18n.BindT(ctx, "alerts.add")),
						h.OnClick(func(_ h.Event) {
							alertCount.Update(func(n float64) float64 { return n + 1 })
						}),
					),
					h.Button(
						btnStyle,
						h.Type("button"),
						h.Data("testid", "alerts-dec"),
						h.BindText(i18n.BindT(ctx, "alerts.clear")),
						h.OnClick(func(_ h.Event) {
							alertCount.Update(func(n float64) float64 {
								if n <= 0 {
									return 0
								}
								return n - 1
							})
						}),
					),
				),
			),
		),
	)
}
