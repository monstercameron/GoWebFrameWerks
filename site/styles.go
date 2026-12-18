package main

import "github.com/monstercameron/GoWebFrameWerks/css"

const (
	colCanvas   = "#0B1120"
	colSurface  = "#111827"
	colSurface2 = "#0F172A"
	colSurface3 = "#1E293B"
	colBorder   = "rgba(148, 163, 184, 0.16)"
	colBorderHi = "rgba(0, 173, 216, 0.45)"
	colCyan     = "#00ADD8"
	colCyanDark = "#0284C7"
	colCobalt   = "#3B82F6"
	colEmerald  = "#10B981"
	colAmber    = "#F59E0B"
	colRose     = "#F43F5E"
	colText     = "#F8FAFC"
	colTextSoft = "#CBD5E1"
	colMuted    = "#94A3B8"
)

var (
	// Shell & Navigation
	shellWrapStyle = css.Style(
		css.MinHeightScreen(),
		css.Bg(colCanvas),
		css.Color(colText),
		css.FontSans(),
		css.DisplayFlex(),
		css.FlexCol(),
	)

	navbarStyle = css.Style(
		css.Position("sticky"),
		css.Top(css.Zero),
		css.ZIndex(40),
		css.Bg("rgba(11, 17, 32, 0.84)"),
		css.RawDecl("backdrop-filter", "blur(14px)"),
		css.RawDecl("-webkit-backdrop-filter", "blur(14px)"),
		css.RawDecl("border-bottom", "1px solid "+colBorder),
	)

	navInnerStyle = css.Style(
		css.MaxWidth(css.Px(1240)),
		css.MarginAuto(),
		css.PaddingX(css.Rem(1.5)),
		css.PaddingY(css.Rem(0.8)),
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Rem(0.85)),
	)

	brandLinkStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.65)),
		css.Color(colText),
		css.TextDecoration("none"),
		css.FontBold(),
		css.FontSizeLG(),
		css.RawDecl("letter-spacing", "-0.02em"),
	)

	brandLogoStyle = css.Style(
		css.Width(css.Px(32)),
		css.Height(css.Px(32)),
		css.Radius(css.Px(8)),
		css.RawDecl("object-fit", "contain"),
	)

	versionBadgeStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.PaddingX(css.Rem(0.45)),
		css.PaddingY(css.Rem(0.15)),
		css.RadiusFull(),
		css.Bg("rgba(0, 173, 216, 0.14)"),
		css.Color("#38BDF8"),
		css.Border("1px solid rgba(0, 173, 216, 0.35)"),
	)

	navLinksStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.FlexWrap(),
		css.Gap(css.Rem(0.35)),
	)

	navLinkStyle = css.Style(
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.42)),
		css.Radius(css.Px(8)),
		css.Color(colMuted),
		css.TextDecoration("none"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.TransitionAll(),
		css.Hover(css.Color(colText), css.Bg("rgba(148, 163, 184, 0.10)")),
	)

	navExternalStyle = css.Style(
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.42)),
		css.Radius(css.Px(8)),
		css.Color(colTextSoft),
		css.TextDecoration("none"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.Border("1px solid "+colBorder),
		css.Bg("rgba(17, 24, 39, 0.7)"),
		css.TransitionAll(),
		css.Hover(css.BorderColor(colBorderHi), css.Color(colText)),
	)

	mainWrapStyle = css.Style(
		css.Flex1(),
		css.WidthFull(),
		css.MaxWidth(css.Px(1240)),
		css.MarginAuto(),
		css.PaddingX(css.Rem(1.5)),
		css.PaddingY(css.Rem(2)),
		css.Media("(max-width: 680px)", css.PaddingX(css.Rem(1)), css.PaddingY(css.Rem(1.25))),
	)

	footerStyle = css.Style(
		css.RawDecl("border-top", "1px solid "+colBorder),
		css.Bg("rgba(15, 23, 42, 0.75)"),
		css.PaddingY(css.Rem(1.75)),
		css.PaddingX(css.Rem(1.5)),
		css.MarginY(css.Zero),
	)

	footerInnerStyle = css.Style(
		css.MaxWidth(css.Px(1240)),
		css.MarginAuto(),
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.FlexWrap(),
		css.Gap(css.Rem(1)),
		css.FontSizeSM(),
		css.Color(colMuted),
	)

	// Typography & Surfaces
	eyebrowStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.45)),
		css.PaddingX(css.Rem(0.75)),
		css.PaddingY(css.Rem(0.3)),
		css.RadiusFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.Bg("rgba(0, 173, 216, 0.12)"),
		css.Color("#38BDF8"),
		css.Border("1px solid rgba(0, 173, 216, 0.30)"),
	)

	heroTitleStyle = css.Style(
		css.FontSize(css.Rem(3.15)),
		css.FontBold(),
		css.LineHeight("1.08"),
		css.RawDecl("letter-spacing", "-0.035em"),
		css.Color(colText),
		css.Margin(css.Zero),
		css.Media("(max-width: 760px)", css.FontSize(css.Rem(2.15))),
	)

	sectionTitleStyle = css.Style(
		css.FontSize(css.Rem(1.75)),
		css.FontBold(),
		css.RawDecl("letter-spacing", "-0.025em"),
		css.Color(colText),
		css.Margin(css.Zero),
	)

	subTitleStyle = css.Style(
		css.FontSizeBase(),
		css.LineHeight("1.6"),
		css.Color(colMuted),
		css.Margin(css.Zero),
	)

	cardStyle = css.Style(
		css.Bg(colSurface),
		css.Border("1px solid "+colBorder),
		css.Radius(css.Px(14)),
		css.Padding(css.Rem(1.35)),
		css.Shadow("0 12px 32px rgba(2, 6, 23, 0.32)"),
	)

	interactiveCardStyle = css.Style(
		cardStyle,
		css.TransitionAll(),
		css.CursorPointer(),
		css.TextDecoration("none"),
		css.Color(colText),
		css.Hover(
			css.BorderColor(colBorderHi),
			css.Bg("#152036"),
			css.Transform("translateY(-2px)"),
		),
	)

	surfacePanelStyle = css.Style(
		css.Bg(colSurface2),
		css.Border("1px solid "+colBorder),
		css.Radius(css.Px(12)),
		css.Padding(css.Rem(1.15)),
	)

	// Buttons
	btnPrimaryStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.JustifyCenter(),
		css.Gap(css.Rem(0.45)),
		css.PaddingX(css.Rem(1.15)),
		css.PaddingY(css.Rem(0.65)),
		css.Radius(css.Px(10)),
		css.Bg(colCyan),
		css.Color("#04131C"),
		css.Border("1px solid #22D3EE"),
		css.FontSizeSM(),
		css.FontBold(),
		css.TextDecoration("none"),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("#22D3EE"), css.Shadow("0 0 24px rgba(0, 173, 216, 0.35)")),
		css.Disabled(css.Opacity(0.55), css.CursorNotAllowed()),
	)

	btnSecondaryStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.JustifyCenter(),
		css.Gap(css.Rem(0.45)),
		css.PaddingX(css.Rem(1.05)),
		css.PaddingY(css.Rem(0.62)),
		css.Radius(css.Px(10)),
		css.Bg("rgba(30, 41, 59, 0.8)"),
		css.Color(colText),
		css.Border("1px solid "+colBorder),
		css.FontSizeSM(),
		css.FontSemibold(),
		css.TextDecoration("none"),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("#334155"), css.BorderColor(colBorderHi)),
		css.Disabled(css.Opacity(0.55), css.CursorNotAllowed()),
	)

	btnSmallStyle = css.Style(
		css.DisplayInlineFlex(),
		css.ItemsCenter(),
		css.JustifyCenter(),
		css.Gap(css.Rem(0.35)),
		css.PaddingX(css.Rem(0.72)),
		css.PaddingY(css.Rem(0.42)),
		css.Radius(css.Px(8)),
		css.Bg("#1E293B"),
		css.Color(colTextSoft),
		css.Border("1px solid "+colBorder),
		css.FontSizeXS(),
		css.FontSemibold(),
		css.CursorPointer(),
		css.TransitionAll(),
		css.Hover(css.Bg("#334155"), css.Color(colText)),
		css.Disabled(css.Opacity(0.5), css.CursorNotAllowed()),
	)

	btnDangerStyle = css.Style(
		btnSmallStyle,
		css.Bg("rgba(244, 63, 94, 0.16)"),
		css.Color("#FDA4AF"),
		css.Border("1px solid rgba(244, 63, 94, 0.45)"),
		css.Hover(css.Bg("rgba(244, 63, 94, 0.28)"), css.Color("#FFF1F2")),
	)

	btnEmeraldStyle = css.Style(
		btnSmallStyle,
		css.Bg("rgba(16, 185, 129, 0.16)"),
		css.Color("#6EE7B7"),
		css.Border("1px solid rgba(16, 185, 129, 0.45)"),
		css.Hover(css.Bg("rgba(16, 185, 129, 0.28)"), css.Color("#ECFDF5")),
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
		css.Bg("rgba(30, 41, 59, 0.85)"),
		css.Color("#7DD3FC"),
		css.Border("1px solid rgba(56, 189, 248, 0.22)"),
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
		css.Bg("rgba(16, 185, 129, 0.16)"),
		css.Color("#34D399"),
		css.Border("1px solid rgba(16, 185, 129, 0.38)"),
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
		css.Bg("rgba(245, 158, 11, 0.16)"),
		css.Color("#FBBF24"),
		css.Border("1px solid rgba(245, 158, 11, 0.38)"),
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
		css.Bg("rgba(244, 63, 94, 0.16)"),
		css.Color("#FB7185"),
		css.Border("1px solid rgba(244, 63, 94, 0.4)"),
	)

	// Grids & Flex Helpers
	heroGridStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "minmax(0, 1.25fr) minmax(0, 0.9fr)"),
		css.Gap(css.Rem(2)),
		css.ItemsCenter(),
		css.Media("(max-width: 960px)", css.RawDecl("grid-template-columns", "1fr")),
	)

	kpiGridStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "repeat(5, minmax(0, 1fr))"),
		css.Gap(css.Rem(0.85)),
		css.Media("(max-width: 960px)", css.RawDecl("grid-template-columns", "repeat(2, minmax(0, 1fr))")),
	)

	grid3Style = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "repeat(3, minmax(0, 1fr))"),
		css.Gap(css.Rem(1)),
		css.Media("(max-width: 920px)", css.RawDecl("grid-template-columns", "repeat(2, minmax(0, 1fr))")),
		css.Media("(max-width: 640px)", css.RawDecl("grid-template-columns", "1fr")),
	)

	grid2Style = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "repeat(2, minmax(0, 1fr))"),
		css.Gap(css.Rem(1)),
		css.Media("(max-width: 780px)", css.RawDecl("grid-template-columns", "1fr")),
	)

	playgroundLayoutStyle = css.Style(
		css.DisplayGrid(),
		css.RawDecl("grid-template-columns", "280px minmax(0, 1fr)"),
		css.Gap(css.Rem(1.25)),
		css.RawDecl("align-items", "start"),
		css.Media("(max-width: 960px)", css.RawDecl("grid-template-columns", "1fr")),
	)

	colStackStyle = css.Style(
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(1)),
	)

	rowWrapStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.6)),
	)

	rowBetweenStyle = css.Style(
		css.DisplayFlex(),
		css.FlexWrap(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Rem(0.75)),
	)

	// Inputs & Code
	inputDarkStyle = css.Style(
		css.WidthFull(),
		css.PaddingX(css.Rem(0.8)),
		css.PaddingY(css.Rem(0.55)),
		css.Radius(css.Px(8)),
		css.Bg(colCanvas),
		css.Color(colText),
		css.Border("1px solid rgba(148, 163, 184, 0.28)"),
		css.FontSizeSM(),
		css.Outline("none"),
		css.Focus(css.BorderColor(colCyan), css.Shadow("0 0 0 2px rgba(0, 173, 216, 0.22)")),
	)

	codeBlockStyle = css.Style(
		css.FontMono(),
		css.FontSizeXS(),
		css.LineHeight("1.65"),
		css.Padding(css.Rem(1.15)),
		css.Radius(css.Px(12)),
		css.Bg("#070C18"),
		css.Color("#E2E8F0"),
		css.Border("1px solid "+colBorder),
		css.RawDecl("overflow-x", "auto"),
		css.Margin(css.Zero),
	)

	installPillStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.JustifyBetween(),
		css.Gap(css.Rem(0.75)),
		css.PaddingX(css.Rem(0.85)),
		css.PaddingY(css.Rem(0.55)),
		css.Radius(css.Px(10)),
		css.Bg("#070C18"),
		css.Border("1px solid "+colBorder),
		css.FontMono(),
		css.FontSizeXS(),
		css.Color("#E2E8F0"),
	)

	// Tables
	tableWrapStyle = css.Style(
		css.Bg(colSurface2),
		css.Radius(css.Px(12)),
		css.Border("1px solid "+colBorder),
		css.RawDecl("overflow", "auto"),
	)

	tableStyle = css.Style(
		css.WidthFull(),
		css.FontMono(),
		css.FontSizeXS(),
		css.RawDecl("border-collapse", "collapse"),
	)

	thStyle = css.Style(
		css.Bg("#09101E"),
		css.Color(colMuted),
		css.TextAlign("left"),
		css.PaddingX(css.Rem(0.8)),
		css.PaddingY(css.Rem(0.6)),
		css.FontSemibold(),
		css.RawDecl("border-bottom", "1px solid "+colBorder),
		css.RawDecl("white-space", "nowrap"),
	)

	tdStyle = css.Style(
		css.PaddingX(css.Rem(0.8)),
		css.PaddingY(css.Rem(0.55)),
		css.RawDecl("border-bottom", "1px solid rgba(148, 163, 184, 0.08)"),
		css.RawDecl("font-variant-numeric", "tabular-nums"),
		css.RawDecl("white-space", "nowrap"),
	)

	// Mascot Frame
	mascotCardStyle = css.Style(
		css.RawDecl("background", "linear-gradient(155deg, rgba(0, 173, 216, 0.14), rgba(59, 130, 246, 0.08) 45%, rgba(17, 24, 39, 0.96))"),
		css.Border("1px solid rgba(56, 189, 248, 0.28)"),
		css.Radius(css.Px(18)),
		css.Padding(css.Rem(1.15)),
		css.Shadow("0 20px 50px rgba(2, 6, 23, 0.55)"),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(1)),
	)

	mascotImgStyle = css.Style(
		css.WidthFull(),
		css.Radius(css.Px(12)),
		css.Border("1px solid rgba(148, 163, 184, 0.18)"),
		css.RawDecl("display", "block"),
		css.RawDecl("aspect-ratio", "16 / 10"),
		css.RawDecl("object-fit", "cover"),
	)

	// Sidebar Items
	sidebarCardStyle = css.Style(
		css.Bg(colSurface),
		css.Border("1px solid "+colBorder),
		css.Radius(css.Px(14)),
		css.Padding(css.Rem(0.75)),
		css.DisplayFlex(),
		css.FlexCol(),
		css.Gap(css.Rem(0.35)),
	)

	sidebarItemStyle = css.Style(
		css.DisplayFlex(),
		css.ItemsCenter(),
		css.Gap(css.Rem(0.65)),
		css.PaddingX(css.Rem(0.7)),
		css.PaddingY(css.Rem(0.55)),
		css.Radius(css.Px(9)),
		css.Color(colTextSoft),
		css.TextDecoration("none"),
		css.FontSizeSM(),
		css.FontMedium(),
		css.Border("1px solid transparent"),
		css.TransitionAll(),
		css.Hover(css.Bg("rgba(148, 163, 184, 0.09)"), css.Color(colText)),
	)
)
