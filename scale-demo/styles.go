package main

import (
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
)

// Semantic CSS custom property references backed by scaleThemeGlobals().
const (
	tokBg           = "var(--fw-bg)"
	tokSurface      = "var(--fw-surface)"
	tokSurfaceAlt   = "var(--fw-surface-alt)"
	tokSurfaceElev  = "var(--fw-surface-elev)"
	tokSurfaceHover = "var(--fw-surface-hover)"
	tokNavBg        = "var(--fw-nav-bg)"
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
	tokShadowDrawer = "var(--fw-shadow-drawer)"
	tokAccentTint   = "var(--fw-accent-tint)"
	tokEmeraldTint  = "var(--fw-emerald-tint)"
	tokAmberTint    = "var(--fw-amber-tint)"
	tokRoseTint     = "var(--fw-rose-tint)"
	tokSubtleHover  = "var(--fw-subtle-hover)"
	tokBackdrop     = "var(--fw-backdrop)"
)

func scaleThemeGlobals() []css.GlobalRule {
	return []css.GlobalRule{
		css.Reset(
			css.BoxSizing("border-box"),
			css.AttrSel(`class~="fw-scale-canvas"`,
				css.WidthFull(),
				css.HeightFull(),
				css.DisplayBlock(),
			),
		),
		css.RootVars(
			css.VarDecl{Name: "--fw-bg", Value: "#0B1120"},
			css.VarDecl{Name: "--fw-surface", Value: "#111827"},
			css.VarDecl{Name: "--fw-surface-alt", Value: "#0F172A"},
			css.VarDecl{Name: "--fw-surface-elev", Value: "#1E293B"},
			css.VarDecl{Name: "--fw-surface-hover", Value: "#152238"},
			css.VarDecl{Name: "--fw-nav-bg", Value: "rgba(11, 17, 32, 0.90)"},
			css.VarDecl{Name: "--fw-border", Value: "rgba(148, 163, 184, 0.18)"},
			css.VarDecl{Name: "--fw-border-strong", Value: "rgba(0, 173, 216, 0.50)"},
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
			css.VarDecl{Name: "--fw-shadow-card", Value: "0 14px 36px rgba(2, 6, 23, 0.36)"},
			css.VarDecl{Name: "--fw-shadow-drawer", Value: "-18px 0 48px rgba(2, 6, 23, 0.65)"},
			css.VarDecl{Name: "--fw-accent-tint", Value: "rgba(0, 173, 216, 0.14)"},
			css.VarDecl{Name: "--fw-emerald-tint", Value: "rgba(16, 185, 129, 0.15)"},
			css.VarDecl{Name: "--fw-amber-tint", Value: "rgba(245, 158, 11, 0.15)"},
			css.VarDecl{Name: "--fw-rose-tint", Value: "rgba(244, 63, 94, 0.15)"},
			css.VarDecl{Name: "--fw-subtle-hover", Value: "rgba(148, 163, 184, 0.11)"},
			css.VarDecl{Name: "--fw-backdrop", Value: "rgba(2, 6, 23, 0.62)"},
			css.VarDecl{Name: "--fw-space-xs", Value: "0.35rem"},
			css.VarDecl{Name: "--fw-space-sm", Value: "0.65rem"},
			css.VarDecl{Name: "--fw-space-md", Value: "1rem"},
			css.VarDecl{Name: "--fw-space-lg", Value: "1.4rem"},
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
			css.VarDecl{Name: "--fw-nav-bg", Value: "rgba(248, 250, 252, 0.92)"},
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
			css.VarDecl{Name: "--fw-shadow-card", Value: "0 10px 26px rgba(15, 23, 42, 0.08)"},
			css.VarDecl{Name: "--fw-shadow-drawer", Value: "-14px 0 36px rgba(15, 23, 42, 0.16)"},
			css.VarDecl{Name: "--fw-accent-tint", Value: "rgba(2, 132, 199, 0.11)"},
			css.VarDecl{Name: "--fw-emerald-tint", Value: "rgba(5, 150, 105, 0.12)"},
			css.VarDecl{Name: "--fw-amber-tint", Value: "rgba(217, 119, 6, 0.12)"},
			css.VarDecl{Name: "--fw-rose-tint", Value: "rgba(225, 29, 72, 0.11)"},
			css.VarDecl{Name: "--fw-subtle-hover", Value: "rgba(15, 23, 42, 0.06)"},
			css.VarDecl{Name: "--fw-backdrop", Value: "rgba(15, 23, 42, 0.35)"},
		),
	}
}

var (
	bannerTrans = anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateY(-6px) scale(0.99)"},
			{"opacity": "1", "transform": "translateY(0px) scale(1)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateY(0px) scale(1)"},
			{"opacity": "0", "transform": "translateY(-6px) scale(0.99)"},
		},
		Duration: 190 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	drawerTrans = anim.Transition{
		Enter: []anim.Keyframe{
			{"opacity": "0", "transform": "translateX(32px)"},
			{"opacity": "1", "transform": "translateX(0px)"},
		},
		Exit: []anim.Keyframe{
			{"opacity": "1", "transform": "translateX(0px)"},
			{"opacity": "0", "transform": "translateX(32px)"},
		},
		Duration: 210 * time.Millisecond,
		Easing:   "cubic-bezier(0.2, 0, 0, 1)",
	}

	flipOpts = anim.FLIPOpts{
		Duration:  220 * time.Millisecond,
		Easing:    "cubic-bezier(0.2, 0, 0, 1)",
		PopLayout: true,
	}
)

var (
	// Outer shell
	shellStyle = css.Style(
		css.MinHeightScreen(),
		css.Bg(tokBg),
		css.Color(tokFg),
		css.FontSans(),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Transition("background-color 180ms ease, color 180ms ease"),
	)

	// Sticky Header & Telemetry HUD
	stickyHeaderStyle = css.Style(
		css.Position("sticky"),
		css.Top(css.Zero),
		css.ZIndex(40),
		css.Bg(tokNavBg),
		css.RawDecl("backdrop-filter", "blur(14px)"),
		css.RawDecl("-webkit-backdrop-filter", "blur(14px)"),
		css.RawDecl("border-bottom", "1px solid "+tokBorder),
	)

	headerInnerStyle = css.Style(
		css.MaxWidth(css.Px(1340)),
		css.MarginAuto(),
		css.PaddingX(css.Var("--fw-space-lg")),
		css.PaddingY(css.Rem(0.7)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-sm")),
	)

	headerTopRowStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-sm")),
	)

	brandGroupStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Var("--fw-space-sm")),
	)

	brandLogoStyle = css.Style(
		css.Width(css.Px(34)),
		css.Height(css.Px(34)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.RawDecl("object-fit", "contain"),
	)

	brandTitleStyle = css.Style(
		css.Margin(css.Px(0)),
		css.FontBold(),
		css.FontSizeLG(),
		css.Color(tokFg),
		css.RawDecl("letter-spacing", "-0.02em"),
	)

	hudStripStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-xs")),
	)

	hudPillStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.35)),
		css.PaddingX(css.Rem(0.6)),
		css.PaddingY(css.Rem(0.28)),
		css.RadiusFull(),
		css.Bg(tokSurface),
		css.Border("1px solid "+tokBorder),
		css.FontMono(),
		css.FontSizeXS(),
		css.Color(tokFgSoft),
		css.RawDecl("font-variant-numeric", "tabular-nums"),
	)

	hudPillEmeraldStyle = css.Style(
		hudPillStyle,
		css.Bg(tokEmeraldTint),
		css.BorderColor(tokEmerald),
		css.Color(tokEmeraldHi),
		css.FontSemibold(),
	)

	hudPillWarnStyle = css.Style(
		hudPillStyle,
		css.Bg(tokAmberTint),
		css.BorderColor(tokAmber),
		css.Color(tokAmberHi),
		css.FontSemibold(),
	)

	hudPillCyanStyle = css.Style(
		hudPillStyle,
		css.Bg(tokAccentTint),
		css.BorderColor(tokBorderStrong),
		css.Color(tokCyanHi),
		css.FontSemibold(),
	)

	// Main container
	mainContainerStyle = css.Style(
		css.WidthFull(),
		css.MaxWidth(css.Px(1340)),
		css.MarginAuto(),
		css.PaddingX(css.Var("--fw-space-lg")),
		css.PaddingY(css.Rem(1.2)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-lg")),
		css.Flex1(),
	)

	// Multi-binary architecture banner
	archBannerStyle = css.Style(
		css.Padding(css.Rem(1.0)),
		css.Radius(css.Var("--fw-radius-lg")),
		css.Bg(tokSurface),
		css.Border("1px solid "+tokBorderStrong),
		css.Shadow(tokShadowCard),
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-md")),
	)

	// Card & panels
	cardStyle = css.Style(
		css.Padding(css.Rem(1.15)),
		css.Radius(css.Var("--fw-radius-lg")),
		css.Bg(tokSurface),
		css.Border("1px solid "+tokBorder),
		css.Shadow(tokShadowCard),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-md")),
	)

	subPanelStyle = css.Style(
		css.Padding(css.Rem(0.9)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokSurfaceAlt),
		css.Border("1px solid "+tokBorder),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-xs")),
	)

	twoColGridStyle = css.Style(
		css.DisplayGrid(),
		css.GridCols(2),
		css.Gap(css.Var("--fw-space-lg")),
		css.Media("(max-width: 960px)", css.GridCols(1)),
	)

	fourColKpiStyle = css.Style(
		css.DisplayGrid(),
		css.GridCols(4),
		css.Gap(css.Var("--fw-space-sm")),
		css.Media("(max-width: 900px)", css.GridCols(2)),
	)

	rowWrapStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-xs")),
	)

	rowBetweenStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-sm")),
	)

	colTightStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-xs")),
	)

	// Typography
	sectionTitleStyle = css.Style(
		css.Margin(css.Zero),
		css.FontSizeLG(),
		css.FontBold(),
		css.Color(tokFg),
		css.RawDecl("letter-spacing", "-0.015em"),
	)

	sectionSubStyle = css.Style(
		css.Margin(css.Zero),
		css.FontSizeSM(),
		css.Color(tokMuted),
		css.LineHeight("1.45"),
	)

	kpiLabelStyle = css.Style(
		css.FontSizeXS(),
		css.Color(tokMuted),
		css.FontMedium(),
	)

	kpiValueStyle = css.Style(
		css.FontMono(),
		css.FontSizeXL(),
		css.FontBold(),
		css.Color(tokFg),
		css.RawDecl("font-variant-numeric", "tabular-nums"),
	)

	// Buttons & Controls
	btnBaseStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.JustifyCenter(),
		css.Gap(css.Rem(0.35)),
		css.PaddingX(css.Rem(0.78)),
		css.PaddingY(css.Rem(0.42)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.FontSans(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.CursorPointer(),
		css.Bg(tokSurfaceAlt),
		css.Color(tokFg),
		css.Border("1px solid "+tokBorder),
		css.TextDecoration("none"),
		css.TransitionAll(),
		css.Hover(css.Bg(tokSurfaceHover), css.BorderColor(tokBorderStrong)),
		css.Focus(css.Outline("2px solid "+tokCyan)),
		css.Disabled(css.Opacity(0.55), css.CursorNotAllowed()),
	)

	btnPrimaryStyle = css.Style(
		btnBaseStyle,
		css.Bg(tokCyan),
		css.Color(tokCyanInk),
		css.BorderColor(tokCyan),
		css.Hover(css.Bg(tokCyanHi), css.BorderColor(tokCyanHi)),
	)

	btnEmeraldStyle = css.Style(
		btnBaseStyle,
		css.Bg(tokEmeraldTint),
		css.Color(tokEmeraldHi),
		css.BorderColor(tokEmerald),
		css.Hover(css.Bg(tokEmerald), css.Color("#FFFFFF")),
	)

	btnAmberStyle = css.Style(
		btnBaseStyle,
		css.Bg(tokAmberTint),
		css.Color(tokAmberHi),
		css.BorderColor(tokAmber),
		css.Hover(css.Bg(tokAmber), css.Color("#04131C")),
	)

	btnDangerStyle = css.Style(
		btnBaseStyle,
		css.Bg(tokRoseTint),
		css.Color(tokRoseHi),
		css.BorderColor(tokRose),
		css.Hover(css.Bg(tokRose), css.Color("#FFFFFF")),
	)

	chipBtnStyle = css.Style(
		css.PaddingX(css.Rem(0.6)),
		css.PaddingY(css.Rem(0.3)),
		css.RadiusFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.FontMedium(),
		css.CursorPointer(),
		css.Bg(tokSurfaceAlt),
		css.Color(tokMuted),
		css.Border("1px solid "+tokBorder),
		css.TransitionAll(),
		css.Hover(css.Color(tokFg), css.BorderColor(tokBorderStrong)),
		css.Focus(css.Outline("2px solid "+tokCyan)),
	)

	inputStyle = css.Style(
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.45)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Bg(tokBg),
		css.Color(tokFg),
		css.Border("1px solid "+tokBorder),
		css.FontMono(),
		css.FontSizeXS(),
		css.MinWidth(css.Px(220)),
		css.Focus(css.Outline("2px solid "+tokCyan), css.BorderColor(tokCyan)),
	)

	// Badges & Status
	badgeBaseStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.PaddingX(css.Rem(0.48)),
		css.PaddingY(css.Rem(0.14)),
		css.RadiusFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
	)

	badgeCyanStyle = css.Style(
		badgeBaseStyle,
		css.Bg(tokAccentTint),
		css.Color(tokCyanHi),
		css.Border("1px solid "+tokBorderStrong),
	)

	badgeEmeraldStyle = css.Style(
		badgeBaseStyle,
		css.Bg(tokEmeraldTint),
		css.Color(tokEmeraldHi),
		css.Border("1px solid "+tokEmerald),
	)

	badgeAmberStyle = css.Style(
		badgeBaseStyle,
		css.Bg(tokAmberTint),
		css.Color(tokAmberHi),
		css.Border("1px solid "+tokAmber),
	)

	badgeRoseStyle = css.Style(
		badgeBaseStyle,
		css.Bg(tokRoseTint),
		css.Color(tokRoseHi),
		css.Border("1px solid "+tokRose),
	)

	// Spring-animated KPI Meter Bars
	meterTrackStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(10)),
		css.RadiusFull(),
		css.Bg(tokSurfaceElev),
		css.Overflow("hidden"),
	)

	meterFillSingleStyle = css.Style(
		css.HeightFull(),
		css.RadiusFull(),
		css.Bg(tokAmber),
		css.Width(css.Var("--scale-bar-single")),
	)

	meterFillMultiStyle = css.Style(
		css.HeightFull(),
		css.RadiusFull(),
		css.Bg(tokEmerald),
		css.Width(css.Var("--scale-bar-multi")),
	)

	meterFillHeapStyle = css.Style(
		css.HeightFull(),
		css.RadiusFull(),
		css.Bg(tokCyan),
		css.Width(css.Var("--scale-bar-heap")),
	)

	// Virtualized 100k Grid
	gridHeaderRowStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "86px 96px 90px 92px 92px 94px 86px 1fr 94px"),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.5)),
		css.PaddingX(css.Rem(0.8)),
		css.PaddingY(css.Rem(0.52)),
		css.Bg(tokSurfaceAlt),
		css.RawDecl("border-bottom", "1px solid "+tokBorder),
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.Color(tokMuted),
	)

	gridViewportFrameStyle = css.Style(
		css.Radius(css.Var("--fw-radius-md")),
		css.Border("1px solid "+tokBorder),
		css.Bg(tokBg),
		css.Overflow("hidden"),
	)

	gridScrollWrapStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-rows", "minmax(0, 1fr)"),
		css.Height(css.Px(440)),
		css.Overflow("hidden"),
	)

	springMarkerDotStyle = css.Style(
		css.Width(css.Px(12)),
		css.Height(css.Px(12)),
		css.RadiusFull(),
		css.Bg(tokCyanHi),
		css.Transform("translateX(var(--scale-spring-px, 0px))"),
	)

	gridRowStyle = css.Style(
		css.Height(css.Px(40)),
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "86px 96px 90px 92px 92px 94px 86px 1fr 94px"),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.5)),
		css.PaddingX(css.Rem(0.8)),
		css.RawDecl("border-bottom", "1px solid "+tokBorder),
		css.FontMono(),
		css.FontSizeXS(),
		css.Color(tokFgSoft),
		css.CursorPointer(),
		css.RawDecl("font-variant-numeric", "tabular-nums"),
		css.Hover(css.Bg(tokSurfaceHover)),
		css.FocusVisible(css.Outline("2px solid "+tokCyan), css.RawDecl("outline-offset", "-2px")),
	)

	// Chart widget host
	chartHostStyle = css.Style(
		css.WidthFull(),
		css.Height(css.Px(250)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Border("1px solid "+tokBorder),
		css.Bg(tokBg),
		css.Overflow("hidden"),
	)

	// FLIP Pinned Watchlist
	pinnedListStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-xs")),
		css.Position("relative"),
	)

	pinnedCardStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.5)),
		css.PaddingX(css.Rem(0.65)),
		css.PaddingY(css.Rem(0.35)),
		css.Radius(css.Var("--fw-radius-sm")),
		css.Bg(tokSurfaceAlt),
		css.Border("1px solid "+tokBorderStrong),
		css.FontMono(),
		css.FontSizeXS(),
		css.Color(tokFg),
	)

	// Portal Inspector Drawer
	drawerBackdropStyle = css.Style(
		css.Position("fixed"),
		css.Top(css.Zero),
		css.Right(css.Zero),
		css.Bottom(css.Zero),
		css.Left(css.Zero),
		css.ZIndex(90),
		css.Bg(tokBackdrop),
		css.DisplayFlex(),
		css.JustifyEnd(),
	)

	drawerPanelStyle = css.Style(
		css.Width(css.Px(420)),
		css.MaxWidth(css.Length("94vw")),
		css.HeightFull(),
		css.Bg(tokSurface),
		css.Color(tokFg),
		css.RawDecl("border-left", "1px solid "+tokBorderStrong),
		css.Shadow(tokShadowDrawer),
		css.Padding(css.Rem(1.35)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Var("--fw-space-md")),
		css.RawDecl("overflow-y", "auto"),
	)

	// Status banner
	statusBannerStyle = css.Style(
		css.PaddingX(css.Rem(0.85)),
		css.PaddingY(css.Rem(0.55)),
		css.Radius(css.Var("--fw-radius-md")),
		css.Bg(tokAccentTint),
		css.Border("1px solid "+tokBorderStrong),
		css.Color(tokCyanHi),
		css.FontMono(),
		css.FontSizeXS(),
		css.DisplayFlex(),
		css.JustifyBetween(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Var("--fw-space-xs")),
	)

	footerStyle = css.Style(
		css.PaddingY(css.Rem(1.1)),
		css.PaddingX(css.Var("--fw-space-lg")),
		css.RawDecl("border-top", "1px solid "+tokBorder),
		css.Bg(tokSurfaceAlt),
		css.FontSizeXS(),
		css.Color(tokMuted),
		css.TextAlign("center"),
	)
)
