package tw

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func parseWidth(val string) (css.Rule, bool) {
	switch val {
	case "auto":
		return css.Width(css.Auto), true
	case "full":
		return WFull, true
	case "screen":
		return WScreen, true
	case "min":
		return css.Width(css.Length("min-content")), true
	case "max":
		return css.Width(css.Length("max-content")), true
	case "fit":
		return css.Width(css.Length("fit-content")), true
	}
	if frac, ok := parseFraction(val, false); ok {
		return css.Width(frac), true
	}
	if l, ok := parseSpacingLength(val, false); ok {
		return css.Width(l), true
	}
	return nil, false
}

func parseHeight(val string) (css.Rule, bool) {
	switch val {
	case "auto":
		return css.Height(css.Auto), true
	case "full":
		return HFull, true
	case "screen":
		return HScreen, true
	case "min":
		return css.Height(css.Length("min-content")), true
	case "max":
		return css.Height(css.Length("max-content")), true
	case "fit":
		return css.Height(css.Length("fit-content")), true
	}
	if frac, ok := parseFraction(val, false); ok {
		return css.Height(frac), true
	}
	if l, ok := parseSpacingLength(val, false); ok {
		return css.Height(l), true
	}
	return nil, false
}

func parseSize(val string) (css.Rule, bool) {
	w, okW := parseWidth(val)
	hRule, okH := parseHeight(val)
	if !okW || !okH {
		return nil, false
	}
	return css.Style(w, hRule), true
}

func parseMinSize(val string) (css.Rule, bool) {
	if strings.HasPrefix(val, "w-") {
		v := val[2:]
		switch v {
		case "0":
			return css.MinWidth(css.Zero), true
		case "full":
			return css.MinWidth(css.Full), true
		case "min":
			return css.MinWidth(css.Length("min-content")), true
		case "max":
			return css.MinWidth(css.Length("max-content")), true
		case "fit":
			return css.MinWidth(css.Length("fit-content")), true
		}
		if l, ok := parseSpacingLength(v, false); ok {
			return css.MinWidth(l), true
		}
		return nil, false
	}
	if strings.HasPrefix(val, "h-") {
		v := val[2:]
		switch v {
		case "0":
			return css.RawDecl("min-height", "0"), true
		case "full":
			return css.RawDecl("min-height", "100%"), true
		case "screen":
			return MinHScreen, true
		case "min":
			return css.RawDecl("min-height", "min-content"), true
		case "max":
			return css.RawDecl("min-height", "max-content"), true
		case "fit":
			return css.RawDecl("min-height", "fit-content"), true
		}
		if l, ok := parseSpacingLength(v, false); ok {
			return css.RawDecl("min-height", string(l)), true
		}
		return nil, false
	}
	return nil, false
}

func parseMaxSize(val string) (css.Rule, bool) {
	if strings.HasPrefix(val, "w-") {
		v := val[2:]
		if arb, ok := parseArbitraryValue(v); ok {
			return css.MaxWidth(css.Length(arb)), true
		}
		switch v {
		case "none":
			return css.MaxWidth(css.Length("none")), true
		case "0":
			return css.MaxWidth(css.Zero), true
		case "xs":
			return MaxWXS, true
		case "sm":
			return MaxWSM, true
		case "md":
			return MaxWMD, true
		case "lg":
			return MaxWLG, true
		case "xl":
			return MaxWXL, true
		case "2xl":
			return MaxW2XL, true
		case "3xl":
			return css.MaxWidth(css.Rem(48)), true
		case "4xl":
			return MaxW4XL, true
		case "5xl":
			return css.MaxWidth(css.Rem(64)), true
		case "6xl":
			return MaxW6XL, true
		case "7xl":
			return MaxW7XL, true
		case "full":
			return MaxWFull, true
		case "min":
			return css.MaxWidth(css.Length("min-content")), true
		case "max":
			return css.MaxWidth(css.Length("max-content")), true
		case "fit":
			return css.MaxWidth(css.Length("fit-content")), true
		case "prose":
			return css.MaxWidth(css.Length("65ch")), true
		case "screen-sm":
			return css.MaxWidth(css.Px(640)), true
		case "screen-md":
			return css.MaxWidth(css.Px(768)), true
		case "screen-lg":
			return css.MaxWidth(css.Px(1024)), true
		case "screen-xl":
			return css.MaxWidth(css.Px(1280)), true
		case "screen-2xl":
			return css.MaxWidth(css.Px(1536)), true
		default:
			return nil, false
		}
	}
	if strings.HasPrefix(val, "h-") {
		v := val[2:]
		switch v {
		case "none":
			return css.RawDecl("max-height", "none"), true
		case "full":
			return css.RawDecl("max-height", "100%"), true
		case "screen":
			return css.RawDecl("max-height", "100vh"), true
		case "min":
			return css.RawDecl("max-height", "min-content"), true
		case "max":
			return css.RawDecl("max-height", "max-content"), true
		case "fit":
			return css.RawDecl("max-height", "fit-content"), true
		}
		if l, ok := parseSpacingLength(v, false); ok {
			return css.RawDecl("max-height", string(l)), true
		}
		return nil, false
	}
	return nil, false
}
