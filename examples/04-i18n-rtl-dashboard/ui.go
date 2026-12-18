// Package i18ndash implements a multi-locale, RTL-aware reactive dashboard
// demonstrating GoWebFrameWerks i18n, CLDR plurals, Intl formatting, SSR
// Accept-Language negotiation, typed CSS tokens, and anim SpringSignal/Presence/MotionPreference.
package i18ndash

import (
	"context"
	"math"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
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
	pageStyle = css.Style(
		css.MinHeightScreen(),
		css.Bg("var(--bg)"),
		css.Color("var(--fg)"),
		css.FontSans(),
	)

	shellStyle = css.Style(
		css.MaxWidth(css.Px(960)),
		css.MarginAuto(),
		css.PaddingX(css.Var("--space-lg")),
		css.PaddingY(css.Var("--space-xl")),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-lg")),
		css.Color("var(--fg)"),
	)

	headerStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-md")),
		css.PaddingBottom(css.Var("--space-md")),
		css.RawDecl("border-bottom", "1px solid var(--border)"),
	)

	headerTextStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-xs")),
	)

	titleStyle = css.Style(
		css.FontSize2XL(),
		css.FontBold(),
		css.Color("var(--fg)"),
		css.Margin(css.Zero),
	)

	subtitleStyle = css.Style(
		css.FontSizeSM(),
		css.Color("var(--muted)"),
		css.Margin(css.Zero),
	)

	badgeGroupStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-sm")),
	)

	switcherStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.Gap(css.Var("--space-sm")),
		css.ItemsCenter(),
	)

	btnStyle = css.Style(
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-sm")),
		css.Radius(css.Var("--radius-md")),
		css.Border("1px solid var(--border-strong)"),
		css.Bg("var(--surface)"),
		css.Color("var(--fg)"),
		css.CursorPointer(),
		css.FontSizeSM(),
		css.FontMedium(),
		css.TransitionAll(),
		css.Hover(css.Bg("var(--surface-subtle)")),
		css.Focus(css.Outline("none"), css.BorderColor("var(--accent)")),
	)

	statusBannerStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Var("--space-md")),
		css.Padding(css.Var("--space-md")),
		css.Radius(css.Var("--radius-md")),
		css.Bg("var(--accent-soft)"),
		css.Color("var(--accent)"),
		css.Border("1px solid var(--border-strong)"),
		css.FontSizeSM(),
		css.FontMedium(),
	)

	gridStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "repeat(auto-fit, minmax(210px, 1fr))"),
		css.Gap(css.Var("--space-md")),
	)

	cardStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--space-sm")),
		css.Bg("var(--surface)"),
		css.Border("1px solid var(--border)"),
		css.Radius(css.Var("--radius-lg")),
		css.Padding(css.Var("--space-md")),
		css.RawDecl("border-inline-start", "4px solid var(--accent)"),
	)

	labelStyle = css.Style(
		css.FontSizeXS(),
		css.Color("var(--muted)"),
		css.FontMedium(),
	)

	valueStyle = css.Style(
		css.FontSizeXL(),
		css.FontSemibold(),
		css.Color("var(--fg)"),
	)

	gaugeTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(8)),
		css.Bg("var(--surface-subtle)"),
		css.RadiusFull(),
		css.Overflow("hidden"),
	)

	gaugeFillStyle = css.Style(
		css.HeightFull(),
		css.Width(css.Var("--alert-level")),
		css.Bg("var(--accent)"),
		css.RadiusFull(),
	)

	badgeStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--space-xs")),
		css.PaddingX(css.Var("--space-md")),
		css.PaddingY(css.Var("--space-xs")),
		css.RadiusFull(),
		css.Bg("var(--accent-soft)"),
		css.Color("var(--accent)"),
		css.FontSizeXS(),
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
			"motion.full":    "Motion: Full",
			"motion.reduced": "Motion: Reduced",
			"banner.rtl":     "RTL layout mirrored for bidirectional reading",
			"banner.alerts":  "Active alert queue requires attention",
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
			"motion.full":    "Movimiento: Completo",
			"motion.reduced": "Movimiento: Reducido",
			"banner.rtl":     "Diseño RTL invertido para lectura bidireccional",
			"banner.alerts":  "La cola de alertas activas requiere atención",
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
			"motion.full":    "Bewegung: Voll",
			"motion.reduced": "Bewegung: Reduziert",
			"banner.rtl":     "RTL-Layout für bidirektionales Lesen gespiegelt",
			"banner.alerts":  "Aktive Meldungswarteschlange erfordert Aufmerksamkeit",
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
			"motion.full":    "الحركة: كاملة",
			"motion.reduced": "الحركة: مخفضة",
			"banner.rtl":     "تم عكس التخطيط للاتجاه من اليمين إلى اليسار",
			"banner.alerts":  "تتطلب قائمة التنبيهات النشطة انتباهًا",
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
			"motion.full":    "Анимация: Полная",
			"motion.reduced": "Анимация: Уменьшенная",
			"banner.rtl":     "Макет RTL зеркально отражён для чтения справа налево",
			"banner.alerts":  "Активная очередь уведомлений требует внимания",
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
		app.WithGlobalCSS(
			css.Reset(css.BoxSizing("border-box"), css.Margin(css.Zero)),
			css.RootVars(
				css.VarDecl{Name: "--bg", Value: "#f8fafc"},
				css.VarDecl{Name: "--surface", Value: "#ffffff"},
				css.VarDecl{Name: "--surface-subtle", Value: "#f1f5f9"},
				css.VarDecl{Name: "--border", Value: "#e2e8f0"},
				css.VarDecl{Name: "--border-strong", Value: "#cbd5e1"},
				css.VarDecl{Name: "--fg", Value: "#0f172a"},
				css.VarDecl{Name: "--muted", Value: "#475569"},
				css.VarDecl{Name: "--accent", Value: "#2563eb"},
				css.VarDecl{Name: "--accent-hover", Value: "#1d4ed8"},
				css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
				css.VarDecl{Name: "--accent-soft", Value: "#e0f2fe"},
				css.VarDecl{Name: "--danger", Value: "#dc2626"},
				css.VarDecl{Name: "--danger-bg", Value: "#fef2f2"},
				css.VarDecl{Name: "--danger-border", Value: "#fecaca"},
				css.VarDecl{Name: "--success", Value: "#059669"},
				css.VarDecl{Name: "--success-bg", Value: "#ecfdf5"},
				css.VarDecl{Name: "--success-border", Value: "#a7f3d0"},
				css.VarDecl{Name: "--space-xs", Value: "0.35rem"},
				css.VarDecl{Name: "--space-sm", Value: "0.5rem"},
				css.VarDecl{Name: "--space-md", Value: "1rem"},
				css.VarDecl{Name: "--space-lg", Value: "1.5rem"},
				css.VarDecl{Name: "--space-xl", Value: "2rem"},
				css.VarDecl{Name: "--radius-md", Value: "8px"},
				css.VarDecl{Name: "--radius-lg", Value: "12px"},
			),
			css.Theme(`[data-theme="dark"]`,
				css.VarDecl{Name: "--bg", Value: "#0f172a"},
				css.VarDecl{Name: "--surface", Value: "#1e293b"},
				css.VarDecl{Name: "--surface-subtle", Value: "#334155"},
				css.VarDecl{Name: "--border", Value: "#334155"},
				css.VarDecl{Name: "--border-strong", Value: "#475569"},
				css.VarDecl{Name: "--fg", Value: "#f8fafc"},
				css.VarDecl{Name: "--muted", Value: "#94a3b8"},
				css.VarDecl{Name: "--accent", Value: "#3b82f6"},
				css.VarDecl{Name: "--accent-hover", Value: "#60a5fa"},
				css.VarDecl{Name: "--accent-fg", Value: "#ffffff"},
				css.VarDecl{Name: "--accent-soft", Value: "#1e3a5f"},
				css.VarDecl{Name: "--danger", Value: "#f87171"},
				css.VarDecl{Name: "--danger-bg", Value: "#450a0a"},
				css.VarDecl{Name: "--danger-border", Value: "#7f1d1d"},
				css.VarDecl{Name: "--success", Value: "#34d399"},
				css.VarDecl{Name: "--success-bg", Value: "#064e3b"},
				css.VarDecl{Name: "--success-border", Value: "#065f46"},
			),
		),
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

	reducedMotion := anim.MotionPreference(ctx)
	alertGauge := anim.NewSpringSignal(ctx, anim.SpringSnappy, func(t *rx.Track) float64 {
		return math.Min(100, math.Max(0, alertCount.Get(t)*10))
	})

	bannerTransition := anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(-6px)"},
			{"opacity": "1", "transform": "translateY(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px)"},
			{"opacity": "0", "transform": "translateY(-6px)"},
		},
		Duration: 200 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	dtOpts := intl.DateTimeOptions{
		DateStyle: "medium",
		TimeStyle: "short",
		TimeZone:  "UTC",
	}

	dirGetter := i18n.BindDir(ctx)
	motionFullT := i18n.BindT(ctx, "motion.full")
	motionReducedT := i18n.BindT(ctx, "motion.reduced")
	bannerRTLT := i18n.BindT(ctx, "banner.rtl")
	bannerAlertsT := i18n.BindT(ctx, "banner.alerts")

	switchers := make([]h.Item, 0, len(localeOptions)+1)
	switchers = append(switchers, h.Span(
		labelStyle,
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
			css.When(isActive, css.Bg("var(--accent)"), css.Color("var(--accent-fg)"), css.BorderColor("var(--accent)")),
			h.Type("button"),
			h.Data("testid", "locale-"+code),
			h.BindBoolAttr("aria-pressed", isActive),
			h.Text(opt.Label),
			h.OnClick(func(_ h.Event) {
				i18n.SetLocale(ctx, code)
			}),
		))
	}

	return h.Div(
		pageStyle,
		h.Main(
			shellStyle,
			h.Data("testid", "dashboard-root"),
			h.BindAttr("dir", dirGetter),
			h.BindAttr("lang", i18n.Locale(ctx).Get),
			head.Title("GoWebFrameWerks i18n & RTL Dashboard"),

			h.Header(
				headerStyle,
				h.Div(
					headerTextStyle,
					h.H1(titleStyle, h.Data("testid", "app-title"), h.BindText(i18n.BindT(ctx, "app.title"))),
					h.P(subtitleStyle, h.Data("testid", "app-subtitle"), h.BindText(i18n.BindT(ctx, "app.subtitle"))),
					h.P(subtitleStyle, h.Data("testid", "welcome-msg"), h.BindText(i18n.BindT(ctx, "welcome", i18n.Str("name", "Amira")))),
				),
				h.Div(
					badgeGroupStyle,
					h.Div(
						badgeStyle,
						h.Span(h.BindText(i18n.BindT(ctx, "locale.name"))),
						h.Span(h.Text("·")),
						h.Span(h.BindText(i18n.BindT(ctx, "dir.label"))),
						h.Span(h.Data("testid", "dir-value"), h.BindText(dirGetter)),
					),
					h.Span(
						badgeStyle,
						h.Data("testid", "motion-pref"),
						css.When(
							reducedMotion.Get,
							css.Bg("var(--surface-subtle)"),
							css.Color("var(--muted)"),
						),
						h.BindText(func(t *rx.Track) string {
							if reducedMotion.Get(t) {
								return motionReducedT(t)
							}
							return motionFullT(t)
						}),
					),
				),
			),

			h.Nav(
				switcherStyle,
				h.Attr("aria-label", "Locale switcher"),
				h.Fragment(switchers...),
			),

			anim.Presence(
				func(t *rx.Track) bool {
					return dirGetter(t) == "rtl" || alertCount.Get(t) > 0
				},
				bannerTransition,
				func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
					return h.Div(
						statusBannerStyle,
						h.Role("status"),
						h.Data("testid", "status-banner"),
						css.When(
							func(t *rx.Track) bool { return alertCount.Get(t) >= 5 },
							css.Bg("var(--danger-bg)"),
							css.Color("var(--danger)"),
							css.BorderColor("var(--danger-border)"),
						),
						h.Span(
							h.BindText(func(t *rx.Track) string {
								if dirGetter(t) == "rtl" {
									return bannerRTLT(t)
								}
								return bannerAlertsT(t)
							}),
						),
					)
				},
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
						gaugeTrackStyle,
						h.Div(
							gaugeFillStyle,
							h.Data("testid", "alerts-gauge"),
							h.Role("progressbar"),
							h.Aria("label", "Alert queue level"),
							h.Aria("valuemin", "0"),
							h.Aria("valuemax", "100"),
							css.When(
								func(t *rx.Track) bool { return alertCount.Get(t) >= 5 },
								css.Bg("var(--danger)"),
							),
							css.BindPercent("--alert-level", alertGauge.Get),
						),
					),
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
		),
	)
}
