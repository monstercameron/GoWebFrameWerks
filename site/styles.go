package main

import (
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
)

// Semantic CSS custom property references backed by siteThemeGlobals().
const (
	tokBg           = "var(--fw-bg)"
	tokSurface      = "var(--fw-surface)"
	tokSurfaceAlt   = "var(--fw-surface-alt)"
	tokSurfaceElev  = "var(--fw-surface-elev)"
	tokSurfaceHover = "var(--fw-surface-hover)"
	tokCodeBg       = "var(--fw-code-bg)"
	tokCodeFg       = "var(--fw-code-fg)"
	tokNavBg        = "var(--fw-nav-bg)"
	tokFooterBg     = "var(--fw-footer-bg)"
	tokBorder       = "var(--fw-border)"
	tokBorderStrong = "var(--fw-border-strong)"
	tokFg           = "var(--fw-fg)"
	tokFgSoft       = "var(--fw-fg-soft)"
	tokMuted        = "var(--fw-muted)"
	tokCyan         = "var(--fw-cyan)"
	tokCyanHi       = "var(--fw-cyan-hi)"
	tokCyanInk      = "var(--fw-cyan-ink)"
	tokCobalt       = "var(--fw-cobalt)"
	tokEmerald      = "var(--fw-emerald)"
	tokEmeraldHi    = "var(--fw-emerald-hi)"
	tokAmber        = "var(--fw-amber)"
	tokAmberHi      = "var(--fw-amber-hi)"
	tokRose         = "var(--fw-rose)"
	tokRoseHi       = "var(--fw-rose-hi)"
	tokShadowCard   = "var(--fw-shadow-card)"
	tokShadowHero   = "var(--fw-shadow-hero)"
	tokAccentTint   = "var(--fw-accent-tint)"
	tokEmeraldTint  = "var(--fw-emerald-tint)"
	tokAmberTint    = "var(--fw-amber-tint)"
	tokRoseTint     = "var(--fw-rose-tint)"
	tokSubtleHover  = "var(--fw-subtle-hover)"
)

// siteThemeGlobals registers the reset rule, dark midnight-slate :root design
// tokens, and light-mode [data-theme="light"] token overrides inside @layer fw-tokens.
func siteThemeGlobals() []css.GlobalRule {
	return []css.GlobalRule{
		css.Reset(
			css.BoxSizing("border-box"),
		),
		css.RootVars(
			css.VarDecl{Name: "--fw-bg", Value: "#0B1120"},
			css.VarDecl{Name: "--fw-surface", Value: "#111827"},
			css.VarDecl{Name: "--fw-surface-alt", Value: "#0F172A"},
			css.VarDecl{Name: "--fw-surface-elev", Value: "#1E293B"},
			css.VarDecl{Name: "--fw-surface-hover", Value: "#152036"},
			css.VarDecl{Name: "--fw-code-bg", Value: "#070C18"},
			css.VarDecl{Name: "--fw-code-fg", Value: "#E2E8F0"},
			css.VarDecl{Name: "--fw-nav-bg", Value: "rgba(11, 17, 32, 0.86)"},
			css.VarDecl{Name: "--fw-footer-bg", Value: "rgba(15, 23, 42, 0.78)"},
			css.VarDecl{Name: "--fw-border", Value: "rgba(148, 163, 184, 0.18)"},
			css.VarDecl{Name: "--fw-border-strong", Value: "rgba(0, 173, 216, 0.48)"},
			css.VarDecl{Name: "--fw-fg", Value: "#F8FAFC"},
			css.VarDecl{Name: "--fw-fg-soft", Value: "#CBD5E1"},
			css.VarDecl{Name: "--fw-muted", Value: "#94A3B8"},
			css.VarDecl{Name: "--fw-cyan", Value: "#00ADD8"},
			css.VarDecl{Name: "--fw-cyan-hi", Value: "#38BDF8"},
			css.VarDecl{Name: "--fw-cyan-ink", Value: "#04131C"},
			css.VarDecl{Name: "--fw-cobalt", Value: "#3B82F6"},
			css.VarDecl{Name: "--fw-emerald", Value: "#10B981"},
			css.VarDecl{Name: "--fw-emerald-hi", Value: "#34D399"},
			css.VarDecl{Name: "--fw-amber", Value: "#F59E0B"},
			css.VarDecl{Name: "--fw-amber-hi", Value: "#FBBF24"},
			css.VarDecl{Name: "--fw-rose", Value: "#F43F5E"},
			css.VarDecl{Name: "--fw-rose-hi", Value: "#FB7185"},
			css.VarDecl{Name: "--fw-shadow-card", Value: "0 12px 32px rgba(2, 6, 23, 0.32)"},
			css.VarDecl{Name: "--fw-shadow-hero", Value: "0 20px 50px rgba(2, 6, 23, 0.55)"},
			css.VarDecl{Name: "--fw-accent-tint", Value: "rgba(0, 173, 216, 0.14)"},
			css.VarDecl{Name: "--fw-emerald-tint", Value: "rgba(16, 185, 129, 0.16)"},
			css.VarDecl{Name: "--fw-amber-tint", Value: "rgba(245, 158, 11, 0.16)"},
			css.VarDecl{Name: "--fw-rose-tint", Value: "rgba(244, 63, 94, 0.16)"},
			css.VarDecl{Name: "--fw-subtle-hover", Value: "rgba(148, 163, 184, 0.11)"},
			css.VarDecl{Name: "--fw-space-xs", Value: "0.35rem"},
			css.VarDecl{Name: "--fw-space-sm", Value: "0.65rem"},
			css.VarDecl{Name: "--fw-space-md", Value: "1rem"},
			css.VarDecl{Name: "--fw-space-lg", Value: "1.5rem"},
			css.VarDecl{Name: "--fw-radius-sm", Value: "8px"},
			css.VarDecl{Name: "--fw-radius-md", Value: "12px"},
			css.VarDecl{Name: "--fw-radius-lg", Value: "16px"},
		),
		css.Theme(`[data-theme="light"]`,
			css.VarDecl{Name: "--fw-bg", Value: "#F8FAFC"},
			css.VarDecl{Name: "--fw-surface", Value: "#FFFFFF"},
			css.VarDecl{Name: "--fw-surface-alt", Value: "#F1F5F9"},
			css.VarDecl{Name: "--fw-surface-elev", Value: "#E2E8F0"},
			css.VarDecl{Name: "--fw-surface-hover", Value: "#EFF6FF"},
			css.VarDecl{Name: "--fw-code-bg", Value: "#0F172A"},
			css.VarDecl{Name: "--fw-code-fg", Value: "#E2E8F0"},
			css.VarDecl{Name: "--fw-nav-bg", Value: "rgba(248, 250, 252, 0.90)"},
			css.VarDecl{Name: "--fw-footer-bg", Value: "rgba(241, 245, 249, 0.92)"},
			css.VarDecl{Name: "--fw-border", Value: "rgba(15, 23, 42, 0.14)"},
			css.VarDecl{Name: "--fw-border-strong", Value: "rgba(2, 132, 199, 0.48)"},
			css.VarDecl{Name: "--fw-fg", Value: "#0F172A"},
			css.VarDecl{Name: "--fw-fg-soft", Value: "#334155"},
			css.VarDecl{Name: "--fw-muted", Value: "#475569"},
			css.VarDecl{Name: "--fw-cyan", Value: "#0284C7"},
			css.VarDecl{Name: "--fw-cyan-hi", Value: "#0369A1"},
			css.VarDecl{Name: "--fw-cyan-ink", Value: "#FFFFFF"},
			css.VarDecl{Name: "--fw-cobalt", Value: "#2563EB"},
			css.VarDecl{Name: "--fw-emerald", Value: "#059669"},
			css.VarDecl{Name: "--fw-emerald-hi", Value: "#047857"},
			css.VarDecl{Name: "--fw-amber", Value: "#D97706"},
			css.VarDecl{Name: "--fw-amber-hi", Value: "#B45309"},
			css.VarDecl{Name: "--fw-rose", Value: "#E11D48"},
			css.VarDecl{Name: "--fw-rose-hi", Value: "#BE123C"},
			css.VarDecl{Name: "--fw-shadow-card", Value: "0 10px 28px rgba(15, 23, 42, 0.08)"},
			css.VarDecl{Name: "--fw-shadow-hero", Value: "0 18px 42px rgba(15, 23, 42, 0.12)"},
			css.VarDecl{Name: "--fw-accent-tint", Value: "rgba(2, 132, 199, 0.11)"},
			css.VarDecl{Name: "--fw-emerald-tint", Value: "rgba(5, 150, 105, 0.12)"},
			css.VarDecl{Name: "--fw-amber-tint", Value: "rgba(217, 119, 6, 0.13)"},
			css.VarDecl{Name: "--fw-rose-tint", Value: "rgba(225, 29, 72, 0.12)"},
			css.VarDecl{Name: "--fw-subtle-hover", Value: "rgba(15, 23, 42, 0.06)"},
		),
	}
}

// Reusable WAAPI motion presets shared across the hero and all 10 live demos.
var (
	siteBannerTrans = anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(-6px) scale(0.99)"},
			{"opacity": "1", "transform": "translateY(0px) scale(1)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px) scale(1)"},
			{"opacity": "0", "transform": "translateY(-6px) scale(0.99)"},
		},
		Duration: 200 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	sitePillTrans = anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(4px) scale(0.94)"},
			{"opacity": "1", "transform": "translateY(0px) scale(1)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px) scale(1)"},
			{"opacity": "0", "transform": "translateY(4px) scale(0.94)"},
		},
		Duration: 180 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	siteDrawerTrans = anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateX(28px)"},
			{"opacity": "1", "transform": "translateX(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateX(0px)"},
			{"opacity": "0", "transform": "translateX(28px)"},
		},
		Duration: 220 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	siteFlipOpts = anim.FLIPOpts{
		Duration:  240 * time.Millisecond,
		Easing:    "cubic-bezier(0.2, 0, 0, 1)",
		PopLayout: true,
	}
)

var (
	// Shell & Navigation
	shellWrapStyle = css.Style(
		css.MinHeightScreen(),
		css.Bg(tokBg),
		css.Color(tokFg),
		css.FontSans(),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Transition("background-color 200ms ease, color 200ms ease"),
	)

	navbarStyle = css.Style(
		css.Position("sticky"),
		css.Top(css.Zero),
		css.ZIndex(40),
		css.Bg(tokNavBg),
		css.RawDecl("backdrop-filter", "blur(14px)"),
		css.RawDecl("-webkit-backdrop-filter", "blur(14px)"),
		css.RawDecl("border-bottom", "1px solid "+tokBorder),
	)

	navInnerStyle = css.Style(
		css.MaxWidth(css.Px(1240)),
		css.MarginAuto(),
		css.PaddingX(css.Var("--fw-space-lg")),
		css.PaddingY(css.Rem(0.8)),
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-sm")),
	)

	brandLinkStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--fw-space-sm")),
		css.Color(tokFg),
		css.TextDecoration("none"),
		css.FontBold(),
		css.FontSizeLG(),
		css.RawDecl("letter-spacing", "-0.02em"),
	)

	brandLogoStyle = css.Style(
		css.Width(css.Px(32)),
		css.Height(css.Px(32)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.RawDecl("object-fit", "contain"),
	)

	versionBadgeStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.PaddingX(css.Rem(0.45)),
		css.PaddingY(css.Rem(0.15)),
		css.RadiusFull(),
		css.Bg(tokAccentTint),
		css.Color(tokCyanHi),
		css.Border("1px solid "+tokBorderStrong),
	)

	navLinksStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-xs")),
	)

	navLinkStyle = css.Style(
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.42)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Color(tokMuted),
		css.TextDecoration("none"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.TransitionAll(),
		css.Hover(css.Color(tokFg), css.Bg(tokSubtleHover)),
	)

	navExternalStyle = css.Style(
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.42)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Color(tokFgSoft),
		css.TextDecoration("none"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.Border("1px solid "+tokBorder),
		css.Bg(tokSurface),
		css.TransitionAll(),
		css.Hover(css.BorderColor(tokBorderStrong), css.Color(tokFg)),
	)

	themeToggleBtnStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--fw-space-xs")),
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.42)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Bg(tokAccentTint),
		css.Color(tokCyanHi),
		css.Border("1px solid "+tokBorderStrong),
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg(tokCyan), css.Color(tokCyanInk)),
	)

	mainWrapStyle = css.Style(
		css.Flex1(),
		css.WidthFull(),
		css.MaxWidth(css.Px(1240)),
		css.MarginAuto(),
		css.PaddingX(css.Var("--fw-space-lg")),
		css.PaddingY(css.Rem(2)),
		css.Media("(max-width: 680px)", css.PaddingX(css.Var("--fw-space-md")), css.PaddingY(css.Rem(1.25))),
	)

	footerStyle = css.Style(
		css.RawDecl("border-top", "1px solid "+tokBorder),
		css.Bg(tokFooterBg),
		css.PaddingY(css.Var("--fw-space-lg")),
		css.PaddingX(css.Var("--fw-space-lg")),
		css.MarginY(css.Zero),
	)

	footerInnerStyle = css.Style(
		css.MaxWidth(css.Px(1240)),
		css.MarginAuto(),
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-md")),
		css.FontSizeSM(),
		css.Color(tokMuted),
	)

	// Typography & Surfaces
	eyebrowStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--fw-space-xs")),
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.3)),
		css.RadiusFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.Bg(tokAccentTint),
		css.Color(tokCyanHi),
		css.Border("1px solid "+tokBorderStrong),
	)

	heroTitleStyle = css.Style(
		css.FontSize(css.Rem(3.15)),
		css.FontBold(),
		css.LineHeight("1.08"),
		css.RawDecl("letter-spacing", "-0.035em"),
		css.Color(tokFg),
		css.Margin(css.Zero),
		css.Media("(max-width: 760px)", css.FontSize(css.Rem(2.15))),
	)

	sectionTitleStyle = css.Style(
		css.FontSize(css.Rem(1.75)),
		css.FontBold(),
		css.RawDecl("letter-spacing", "-0.025em"),
		css.Color(tokFg),
		css.Margin(css.Zero),
	)

	subTitleStyle = css.Style(
		css.FontSizeBase(),
		css.LineHeight("1.6"),
		css.Color(tokMuted),
		css.Margin(css.Zero),
	)

	cardStyle = css.Style(
		css.Bg(tokSurface),
		css.Border("1px solid "+tokBorder),
		css.Radius(css.Var("--fw-radius-lg")),
		css.Padding(css.Rem(1.35)),
		css.Shadow(tokShadowCard),
	)

	interactiveCardStyle = css.Style(
		cardStyle,
		css.TransitionAll(),
		css.CursorPointer(),
		css.TextDecoration("none"),
		css.Color(tokFg),
		css.Hover(
			css.BorderColor(tokBorderStrong),
			css.Bg(tokSurfaceHover),
			css.Transform("translateY(-2px)"),
		),
	)

	surfacePanelStyle = css.Style(
		css.Bg(tokSurfaceAlt),
		css.Border("1px solid "+tokBorder),
		css.Radius(css.Var("--fw-radius-md")),
		css.Padding(css.Rem(1.15)),
	)

	// Shared Reactive Spring Meter Bar
	meterTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(10)),
		css.Bg(tokBg),
		css.Border("1px solid "+tokBorder),
		css.RadiusFull(),
		css.Overflow("hidden"),
	)

	meterFillBaseStyle = css.Style(
		css.HeightFull(),
		css.RawDecl("background", "linear-gradient(90deg, var(--fw-cyan), var(--fw-emerald))"),
		css.RadiusFull(),
	)

	// Shared Presence Banners
	bannerInfoStyle = css.Style(
		css.Padding(css.Rem(0.75)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokAccentTint),
		css.Color(tokCyanHi),
		css.Border("1px solid "+tokBorderStrong),
		css.FontSizeXS(),
		css.FontMono(),
	)

	bannerEmeraldStyle = css.Style(
		css.Padding(css.Rem(0.75)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokEmeraldTint),
		css.Color(tokEmeraldHi),
		css.Border("1px solid "+tokEmerald),
		css.FontSizeXS(),
		css.FontMono(),
	)

	bannerAmberStyle = css.Style(
		css.Padding(css.Rem(0.75)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokAmberTint),
		css.Color(tokAmberHi),
		css.Border("1px solid "+tokAmber),
		css.FontSizeXS(),
		css.FontMono(),
	)

	bannerRoseStyle = css.Style(
		css.Padding(css.Rem(0.75)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokRoseTint),
		css.Color(tokRoseHi),
		css.Border("1px solid "+tokRose),
		css.FontSizeXS(),
		css.FontMono(),
	)

	// Buttons
	btnPrimaryStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.JustifyCenter(),
		css.Gap(css.Var("--fw-space-xs")),
		css.PaddingX(css.Rem(1.15)),
		css.PaddingY(css.Var("--fw-space-sm")),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Bg(tokCyan),
		css.Color(tokCyanInk),
		css.Border("1px solid "+tokCyanHi),
		css.FontSizeSM(),
		css.FontBold(),
		css.TextDecoration("none"),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg(tokCyanHi), css.Shadow("0 0 24px rgba(0, 173, 216, 0.32)")),
		css.Disabled(css.Opacity(0.55), css.CursorNotAllowed()),
	)

	btnSecondaryStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.JustifyCenter(),
		css.Gap(css.Var("--fw-space-xs")),
		css.PaddingX(css.Rem(1.05)),
		css.PaddingY(css.Rem(0.62)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Bg(tokSurfaceElev),
		css.Color(tokFg),
		css.Border("1px solid "+tokBorder),
		css.FontSizeSM(),
		css.FontSemibold(),
		css.TextDecoration("none"),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg(tokSurfaceHover), css.BorderColor(tokBorderStrong)),
		css.Disabled(css.Opacity(0.55), css.CursorNotAllowed()),
	)

	btnSmallStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.JustifyCenter(),
		css.Gap(css.Var("--fw-space-xs")),
		css.PaddingX(css.Rem(0.72)),
		css.PaddingY(css.Rem(0.42)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Bg(tokSurfaceElev),
		css.Color(tokFgSoft),
		css.Border("1px solid "+tokBorder),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg(tokSurfaceHover), css.Color(tokFg), css.BorderColor(tokBorderStrong)),
		css.Disabled(css.Opacity(0.5), css.CursorNotAllowed()),
	)

	btnDangerStyle = css.Style(
		btnSmallStyle,
		css.Bg(tokRoseTint),
		css.Color(tokRoseHi),
		css.Border("1px solid "+tokRose),
		css.Hover(css.Bg(tokRose), css.Color("#FFFFFF")),
	)

	btnEmeraldStyle = css.Style(
		btnSmallStyle,
		css.Bg(tokEmeraldTint),
		css.Color(tokEmeraldHi),
		css.Border("1px solid "+tokEmerald),
		css.Hover(css.Bg(tokEmerald), css.Color("#FFFFFF")),
	)

	// Chips & Badges
	chipStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Rem(0.55)),
		css.PaddingY(css.Rem(0.2)),
		css.Radius(css.Px(6)),
		css.FontMono(),
		css.FontSizeXS(),
		css.Bg(tokSurfaceElev),
		css.Color(tokCyanHi),
		css.Border("1px solid "+tokBorder),
	)

	badgeEmeraldStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Rem(0.6)),
		css.PaddingY(css.Rem(0.22)),
		css.RadiusFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.Bg(tokEmeraldTint),
		css.Color(tokEmeraldHi),
		css.Border("1px solid "+tokEmerald),
	)

	badgeAmberStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Rem(0.6)),
		css.PaddingY(css.Rem(0.22)),
		css.RadiusFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.Bg(tokAmberTint),
		css.Color(tokAmberHi),
		css.Border("1px solid "+tokAmber),
	)

	badgeRoseStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Rem(0.6)),
		css.PaddingY(css.Rem(0.22)),
		css.RadiusFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.Bg(tokRoseTint),
		css.Color(tokRoseHi),
		css.Border("1px solid "+tokRose),
	)

	// Grids & Flex Helpers
	heroGridStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "minmax(0, 1.25fr) minmax(0, 0.9fr)"),
		css.Gap(css.Rem(2)),
		css.ItemsCenter(),
		css.Media("(max-width: 960px)", css.GridCols(1)),
	)

	kpiGridStyle = css.Style(
		css.DisplayGrid(),
		css.GridCols(5),
		css.Gap(css.Rem(0.85)),
		css.Media("(max-width: 960px)", css.GridCols(2)),
	)

	grid3Style = css.Style(
		css.DisplayGrid(),
		css.GridCols(3),
		css.Gap(css.Var("--fw-space-md")),
		css.Media("(max-width: 920px)", css.GridCols(2)),
		css.Media("(max-width: 640px)", css.GridCols(1)),
	)

	grid2Style = css.Style(
		css.DisplayGrid(),
		css.GridCols(2),
		css.Gap(css.Var("--fw-space-md")),
		css.Media("(max-width: 780px)", css.GridCols(1)),
	)

	playgroundLayoutStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "280px minmax(0, 1fr)"),
		css.Gap(css.Rem(1.25)),
		css.ItemsStart(),
		css.Media("(max-width: 960px)", css.GridCols(1)),
	)

	colStackStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-md")),
	)

	colTightStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-xs")),
	)

	rowWrapStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.Gap(css.Var("--fw-space-sm")),
	)

	rowBetweenStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Var("--fw-space-sm")),
	)

	// Inputs & Code
	inputDarkStyle = css.Style(
		css.WidthFull(),
		css.PaddingX(css.Rem(0.8)),
		css.PaddingY(css.Rem(0.55)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Bg(tokBg),
		css.Color(tokFg),
		css.Border("1px solid "+tokBorder),
		css.FontSizeSM(),
		css.Outline("none"),
		css.Focus(css.BorderColor(tokCyan), css.Shadow("0 0 0 2px rgba(0, 173, 216, 0.22)")),
	)

	codeBlockStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.LineHeight("1.65"),
		css.Padding(css.Rem(1.15)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokCodeBg),
		css.Color(tokCodeFg),
		css.Border("1px solid "+tokBorder),
		css.RawDecl("overflow-x", "auto"),
		css.Margin(css.Zero),
	)

	installPillStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Var("--fw-space-sm")),
		css.PaddingX(css.Rem(0.85)),
		css.PaddingY(css.Rem(0.55)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokCodeBg),
		css.Border("1px solid "+tokBorder),
		css.FontMono(),
		css.FontSizeXS(),
		css.Color(tokCodeFg),
	)

	// Tables
	tableWrapStyle = css.Style(
		css.Bg(tokSurfaceAlt),
		css.Radius(css.Var("--fw-radius-md")),
		css.Border("1px solid "+tokBorder),
		css.Overflow("auto"),
	)

	tableStyle = css.Style(
		css.WidthFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.RawDecl("border-collapse", "collapse"),
	)

	thStyle = css.Style(
		css.Bg(tokSurface),
		css.Color(tokMuted),
		css.TextAlign("left"),
		css.PaddingX(css.Rem(0.8)),
		css.PaddingY(css.Rem(0.6)),
		css.FontSemibold(),
		css.RawDecl("border-bottom", "1px solid "+tokBorder),
		css.WhiteSpace("nowrap"),
	)

	tdStyle = css.Style(
		css.PaddingX(css.Rem(0.8)),
		css.PaddingY(css.Rem(0.55)),
		css.RawDecl("border-bottom", "1px solid "+tokBorder),
		css.RawDecl("font-variant-numeric", "tabular-nums"),
		css.WhiteSpace("nowrap"),
	)

	// Mascot Frame
	mascotCardStyle = css.Style(
		css.RawDecl("background", "linear-gradient(155deg, var(--fw-accent-tint), var(--fw-surface) 52%, var(--fw-surface-alt))"),
		css.Border("1px solid "+tokBorderStrong),
		css.Radius(css.Var("--fw-radius-lg")),
		css.Padding(css.Rem(1.15)),
		css.Shadow(tokShadowHero),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-md")),
	)

	mascotImgStyle = css.Style(
		css.WidthFull(),
		css.Radius(css.Var("--fw-radius-md")),
		css.Border("1px solid "+tokBorder),
		css.DisplayBlock(),
		css.RawDecl("aspect-ratio", "16 / 10"),
		css.RawDecl("object-fit", "cover"),
	)

	// Sidebar Items
	sidebarCardStyle = css.Style(
		css.Bg(tokSurface),
		css.Border("1px solid "+tokBorder),
		css.Radius(css.Var("--fw-radius-lg")),
		css.Padding(css.Rem(0.75)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-xs")),
	)

	sidebarItemStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--fw-space-sm")),
		css.PaddingX(css.Rem(0.7)),
		css.PaddingY(css.Rem(0.55)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Color(tokFgSoft),
		css.TextDecoration("none"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.Border("1px solid transparent"),
		css.TransitionAll(),
		css.Hover(css.Bg(tokSubtleHover), css.Color(tokFg)),
	)
)
